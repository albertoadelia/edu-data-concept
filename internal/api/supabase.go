package api

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"edudata/internal/edupkg"
	"golang.org/x/crypto/scrypt"
)

// Compatibilidade temporária com o servidor Supabase original enquanto a
// migração para o Google Drive / Apps Script não está concluída.
//
// Contrato equivalente ao antigo main.js (Electron): Auth (email/palavra-passe
// e refresh token) + PostgREST (tabela educstat_docs) + Storage (sugestões).
const (
	defaultSupabaseURL   = "https://dvwttxtugxvvwtmablhc.supabase.co"
	defaultSupabaseKey   = "sb_publishable_J1RkZ-iN1llte8P3z1WlHA_Q4z-yJ6R"
	defaultSupabaseTable = "educstat_docs"
)

var errSupabaseSessao = errors.New("sessão do servidor Supabase em falta")

// serverTipo decide qual backend usar.
//
// Prioridade:
//  1. tipo explícito em config-go.json (supabase|apps_script|drive);
//  2. URL configurado que não seja *.supabase.co -> Apps Script;
//  3. pasta do Google Drive configurada -> drive (local + fila pendente);
//  4. sem nada configurado -> Supabase legado (compatibilidade).
//
// O Drive é o destino normal da versão 1.x; o Supabase só continua a ser
// usado quando pedido explicitamente ou quando ainda não há pasta do Drive.
func (s *Server) serverTipo() string {
	cfg := s.loadNetCfg()
	sc, _ := cfg["servidor"].(map[string]any)
	if t := strings.TrimSpace(asString(sc["tipo"])); t == "supabase" || t == "apps_script" || t == "drive" {
		return t
	}
	u := strings.TrimSpace(asString(sc["url"]))
	if u == "" {
		u = strings.TrimSpace(s.AppCfg.Server.URL)
	}
	if u != "" && !strings.Contains(strings.ToLower(u), ".supabase.co") {
		return "apps_script"
	}
	if _, id := s.drivePastaConfig(); id != "" {
		return "drive"
	}
	return "supabase"
}

// appsScriptURL devolve o URL do Web App apenas quando o backend activo é
// Apps Script. Evita chamar (com timeout) um URL Supabase morto quando o modo
// é Drive/local.
func (s *Server) appsScriptURL() string {
	if s.serverTipo() != "apps_script" {
		return ""
	}
	u, _, _ := s.serverCfg()
	return u
}

// supabaseCfg devolve URL, chave publicável e tabela. Na ausência de
// configuração usa o projecto original da DPE.
func (s *Server) supabaseCfg() (string, string, string) {
	cfg := s.loadNetCfg()
	sc, _ := cfg["servidor"].(map[string]any)
	u := strings.TrimSpace(asString(sc["url"]))
	key := strings.TrimSpace(asString(sc["chave"]))
	tab := strings.TrimSpace(asString(sc["tabela"]))
	if u == "" {
		u = strings.TrimSpace(s.AppCfg.Server.URL)
	}
	if key == "" {
		key = strings.TrimSpace(s.AppCfg.Server.Chave)
	}
	if u == "" || !strings.Contains(strings.ToLower(u), ".supabase.co") {
		u = defaultSupabaseURL
	}
	if key == "" {
		key = defaultSupabaseKey
	}
	if tab == "" {
		tab = defaultSupabaseTable
	}
	return strings.TrimRight(u, "/"), key, tab
}

func (s *Server) supaSess() map[string]any {
	cfg := s.loadNetCfg()
	m, _ := cfg["supabase"].(map[string]any)
	if m == nil {
		return nil
	}
	return m
}

func (s *Server) setSupaSess(m map[string]any) {
	cfg := s.loadNetCfg()
	if m == nil {
		delete(cfg, "supabase")
	} else {
		cfg["supabase"] = m
	}
	s.saveNetCfg(cfg)
}

func (s *Server) supaSessEmail() string {
	m := s.supaSess()
	if m == nil {
		return ""
	}
	return asString(m["email"])
}

// supaHTTP faz um pedido ao Supabase. Devolve status e corpo.
func (s *Server) supaHTTP(method, path, tok string, body any) (int, []byte, error) {
	return s.supaHTTPPrefer(method, path, tok, body, "")
}

// supaHTTPPrefer é igual a supaHTTP mas permite enviar o cabeçalho Prefer
// (por exemplo "resolution=merge-duplicates" para upsert no PostgREST).
func (s *Server) supaHTTPPrefer(method, path, tok string, body any, prefer string) (int, []byte, error) {
	base, key, _ := s.supabaseCfg()
	var rd io.Reader
	if body != nil {
		switch b := body.(type) {
		case []byte:
			rd = bytes.NewReader(b)
		case io.Reader:
			rd = b
		default:
			raw, err := json.Marshal(body)
			if err != nil {
				return 0, nil, err
			}
			rd = bytes.NewReader(raw)
		}
	}
	req, err := http.NewRequest(method, base+path, rd)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("apikey", key)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if prefer != "" {
		req.Header.Set("Prefer", prefer)
	}
	cl := &http.Client{Timeout: 60 * time.Second}
	resp, err := cl.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 60<<20))
	return resp.StatusCode, rb, nil
}

// supaRedeErr traduz erros de rede/DNS para uma mensagem clara em português.
func supaRedeErr(err error) error {
	if err == nil {
		return nil
	}
	m := strings.ToLower(err.Error())
	switch {
	case strings.Contains(m, "no such host"), strings.Contains(m, "could not resolve"), strings.Contains(m, "name or service not known"), strings.Contains(m, "dns"):
		return fmt.Errorf("Não foi possível encontrar o servidor Supabase (o endereço não existe ou está sem rede). Confirme a ligação à internet e o endereço em Administração > Servidor.")
	case strings.Contains(m, "timeout"), strings.Contains(m, "timed out"), strings.Contains(m, "deadline exceeded"):
		return fmt.Errorf("O servidor Supabase não respondeu a tempo. Verifique a ligação à internet e tente de novo.")
	case strings.Contains(m, "connection refused"), strings.Contains(m, "no route to host"), strings.Contains(m, "network is unreachable"):
		return fmt.Errorf("Sem ligação ao servidor Supabase. Verifique a rede e tente de novo.")
	default:
		return err
	}
}

func supaFailMsg(status int, body string) map[string]any {
	t := strings.TrimSpace(body)
	if len(t) > 300 {
		t = t[:300]
	}
	switch {
	case status == 401 || status == 403 || strings.Contains(strings.ToLower(t), "row-level security"):
		return map[string]any{"ok": false, "erro": fmt.Sprintf("O servidor recusou: esta conta não tem permissão para estes dados (%d).", status)}
	case strings.Contains(t, "does not exist") || strings.Contains(t, "42P01"):
		return map[string]any{"ok": false, "erro": "A tabela não existe no servidor: execute o SQL de configuração."}
	default:
		return map[string]any{"ok": false, "erro": fmt.Sprintf("Servidor respondeu %d: %s", status, t)}
	}
}

func (s *Server) supaLogin(email, senha string) (map[string]any, error) {
	st, rb, err := s.supaHTTP("POST", "/auth/v1/token?grant_type=password", "", map[string]any{"email": email, "password": senha})
	if err != nil {
		return nil, supaRedeErr(err)
	}
	if st >= 300 {
		if st == 400 || st == 401 {
			return nil, fmt.Errorf("Email ou palavra-passe da conta do servidor errados.")
		}
		return nil, fmt.Errorf("O servidor respondeu %d.", st)
	}
	var j map[string]any
	if err := json.Unmarshal(rb, &j); err != nil {
		return nil, fmt.Errorf("resposta inválida do servidor de autenticação")
	}
	s.supaGuardarTokens(j, map[string]any{"email": email})
	return j, nil
}

func (s *Server) supaGuardarTokens(j map[string]any, extra map[string]any) {
	user, _ := j["user"].(map[string]any)
	exp := toInt(j["expires_in"])
	if exp <= 0 {
		exp = 3600
	}
	m := s.supaSess()
	if m == nil {
		m = map[string]any{}
	}
	m["access"] = asString(j["access_token"])
	m["refresh"] = asString(j["refresh_token"])
	m["expira"] = time.Now().Unix() + int64(exp)
	if e := asString(user["email"]); e != "" {
		m["email"] = e
	}
	if id := asString(user["id"]); id != "" {
		m["uid"] = id
	}
	for k, v := range extra {
		if v != nil && asString(v) != "" {
			m[k] = v
		}
	}
	s.setSupaSess(m)
}

var errSessaoExpirada = fmt.Errorf("A sessão no servidor expirou: entre de novo com a conta (Administração > Sincronização).")

// supaAccess devolve um access token válido, renovando-o se necessário.
func (s *Server) supaAccess() (string, error) {
	m := s.supaSess()
	if m == nil {
		return "", errSupabaseSessao
	}
	tok := asString(m["access"])
	exp := int64(toInt(m["expira"]))
	if tok != "" && time.Now().Unix() < exp-60 {
		return tok, nil
	}
	rt := asString(m["refresh"])
	if rt == "" {
		return "", errSupabaseSessao
	}
	st, rb, err := s.supaHTTP("POST", "/auth/v1/token?grant_type=refresh_token", "", map[string]any{"refresh_token": rt})
	if err != nil {
		return "", supaRedeErr(err)
	}
	if st >= 300 {
		s.setSupaSess(nil)
		return "", errSessaoExpirada
	}
	var j map[string]any
	if err := json.Unmarshal(rb, &j); err != nil {
		return "", errSessaoExpirada
	}
	s.supaGuardarTokens(j, nil)
	return asString(j["access_token"]), nil
}

func (s *Server) supaConta(uid, tok string) map[string]any {
	if uid == "" {
		return nil
	}
	q := url.Values{}
	q.Set("select", "papel,dist,nome")
	q.Set("user_id", "eq."+uid)
	st, rb, err := s.supaHTTP("GET", "/rest/v1/educstat_contas?"+q.Encode(), tok, nil)
	if err != nil || st >= 300 {
		return nil
	}
	var arr []map[string]any
	if json.Unmarshal(rb, &arr) != nil || len(arr) == 0 {
		return nil
	}
	return arr[0]
}

func jwtSub(tok string) string {
	parts := strings.Split(tok, ".")
	if len(parts) < 2 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		raw, err = base64.URLEncoding.DecodeString(parts[1])
		if err != nil {
			return ""
		}
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	return asString(m["sub"])
}

func (s *Server) modoEnvioBruto() bool {
	cfg := s.loadNetCfg()
	return asString(cfg["modoSync"]) != "cifrado"
}

// supaCif codifica uma linha como o original: "raw1:" (gzip+base64) por
// omissão, ou pacote cifrado com a chave da organização.
func (s *Server) supaCif(v any) (string, error) {
	raw := s.modoEnvioBruto()
	key := s.chaveOrgBytes()
	if !raw && key == nil {
		return "", errors.New("Falta a chave de cifra da organização (Administração > Sincronização).")
	}
	return edupkg.EncodeLine(v, key, raw)
}

func supaQuote(v string) string {
	return `"` + strings.ReplaceAll(v, `"`, "") + `"`
}

func asFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case json.Number:
		f, _ := x.Float64()
		return f
	default:
		return 0
	}
}

// handleSupabaseSync implementa net:sync sobre Supabase/PostgREST.
func (s *Server) handleSupabaseSync(w http.ResponseWriter, req struct {
	Op      string `json:"op"`
	Colecao string `json:"colecao"`
	Arg     any    `json:"arg"`
}) {
	_, _, tabela := s.supabaseCfg()
	base := "/rest/v1/" + tabela

	contaComAviso := func(uid, tok string) (map[string]any, string) {
		conta := s.supaConta(uid, tok)
		if conta != nil {
			return conta, ""
		}
		return nil, "A conta entrou, mas ainda não tem nível atribuído na tabela educstat_contas (a DPE tem de a registar)."
	}

	switch req.Op {
	case "entrar":
		a, _ := req.Arg.(map[string]any)
		email := strings.ToLower(strings.TrimSpace(asString(a["email"])))
		senha := asString(a["senha"])
		if email == "" || senha == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": "email e palavra-passe obrigatórios"})
			return
		}
		j, err := s.supaLogin(email, senha)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
			return
		}
		tok := asString(j["access_token"])
		uid := asString(func() any { u, _ := j["user"].(map[string]any); return u["id"] }())
		conta, aviso := contaComAviso(uid, tok)
		if conta != nil {
			m := s.supaSess()
			if m != nil {
				m["conta"] = conta
				m["nome"] = asString(conta["nome"])
				m["papel"] = asString(conta["papel"])
				s.setSupaSess(m)
			}
		}
		out := map[string]any{"ok": true, "email": email, "tipo": "supabase"}
		if conta != nil {
			out["conta"] = conta
		}
		if aviso != "" {
			out["aviso"] = aviso
		}
		writeJSON(w, 200, out)
		return
	case "sair":
		s.setSupaSess(nil)
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}

	tok, err := s.supaAccess()
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error(), "sessao": errors.Is(err, errSupabaseSessao) || errors.Is(err, errSessaoExpirada)})
		return
	}
	uid := jwtSub(tok)

	switch req.Op {
	case "contas":
		st, rb, err := s.supaHTTP("GET", "/rest/v1/educstat_contas?select=user_id,papel,dist,nome", tok, nil)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
			return
		}
		if st >= 300 {
			writeJSON(w, 200, supaFailMsg(st, string(rb)))
			return
		}
		var arr []any
		_ = json.Unmarshal(rb, &arr)
		writeJSON(w, 200, map[string]any{"ok": true, "contas": arr, "fonte": "supabase"})
		return
	case "teste":
		st, rb, err := s.supaHTTP("GET", base+"?select=id&limit=1", tok, nil)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
			return
		}
		if st >= 300 {
			writeJSON(w, 200, supaFailMsg(st, string(rb)))
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	case "push":
		rows, _ := req.Arg.([]any)
		fp := s.impressaoChave()
		linhas := make([]map[string]any, 0, len(rows))
		for _, r := range rows {
			d, _ := r.(map[string]any)
			if d == nil {
				continue
			}
			dados, err := s.supaCif(d["dados"])
			if err != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
				return
			}
			orig := asString(d["origem"])
			if fp != "" {
				orig = orig + ":k" + fp
			}
			linha := map[string]any{
				"id":      asString(d["id"]),
				"colecao": asString(d["colecao"]),
				"dist":    d["dist"],
				"para":    d["para"],
				"ano":     d["ano"],
				"em":      asString(d["em"]),
				"origem":  orig,
				"dados":   dados,
			}
			if uid != "" {
				linha["autor"] = uid
			}
			linhas = append(linhas, linha)
		}
		for i := 0; i < len(linhas); i += 200 {
			end := i + 200
			if end > len(linhas) {
				end = len(linhas)
			}
			st, rb, err := s.supaHTTPPrefer("POST", base+"?on_conflict=id", tok, linhas[i:end], "resolution=merge-duplicates,return=minimal")
			if err != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
				return
			}
			if st >= 300 {
				writeJSON(w, 200, supaFailMsg(st, string(rb)))
				return
			}
		}
		writeJSON(w, 200, map[string]any{"ok": true, "n": len(linhas)})
		return
	case "publicar":
		a, _ := req.Arg.(map[string]any)
		ano := toInt(a["ano"])
		u := "/rest/v1/educstat_publicados"
		var st int
		var rb []byte
		var err error
		if truthy(a["retirar"]) {
			st, rb, err = s.supaHTTP("DELETE", u+"?ano=eq."+fmt.Sprint(ano), tok, nil)
		} else {
			st, rb, err = s.supaHTTPPrefer("POST", u+"?on_conflict=ano", tok, []map[string]any{{"ano": ano}}, "resolution=merge-duplicates,return=minimal")
		}
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
			return
		}
		if st >= 300 {
			writeJSON(w, 200, supaFailMsg(st, string(rb)))
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	case "ping":
		a, _ := req.Arg.(map[string]any)
		if a == nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": "pedido inválido"})
			return
		}
		em := time.Now().UTC().Format(time.RFC3339)
		dados, err := s.supaCif(a["dados"])
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
			return
		}
		linhas := []map[string]any{{
			"id": asString(a["id"]), "colecao": "presenca", "dist": a["dist"], "ano": nil,
			"em": em, "origem": a["origem"], "dados": dados,
		}}
		if tec, ok := a["tec"].(map[string]any); ok && len(tec) > 0 {
			td, err := s.supaCif(tec)
			if err == nil {
				id := strings.Replace(asString(a["id"]), "presenca/", "presenca_tec/", 1)
				linhas = append(linhas, map[string]any{
					"id": id, "colecao": "presenca_tec", "dist": a["dist"], "ano": nil,
					"em": em, "origem": a["origem"], "dados": td,
				})
			}
		}
		st, rb, err := s.supaHTTPPrefer("POST", base+"?on_conflict=id", tok, linhas, "resolution=merge-duplicates,return=minimal")
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
			return
		}
		if st >= 300 {
			writeJSON(w, 200, supaFailMsg(st, string(rb)))
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	case "quem":
		seg := toInt(req.Arg)
		if seg <= 0 {
			if m, ok := req.Arg.(map[string]any); ok {
				seg = toInt(m["seg"])
			}
		}
		if seg <= 0 {
			seg = 180
		}
		desde := time.Now().Add(-time.Duration(seg) * time.Second).UTC().Format(time.RFC3339)
		q := url.Values{}
		q.Set("select", "id,em,dados,colecao")
		q.Set("colecao", "in.(presenca,presenca_tec)")
		q.Set("em", "gt."+desde)
		q.Set("limit", "1000")
		st, rb, err := s.supaHTTP("GET", base+"?"+q.Encode(), tok, nil)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
			return
		}
		if st >= 300 {
			writeJSON(w, 200, supaFailMsg(st, string(rb)))
			return
		}
		var rows []map[string]any
		_ = json.Unmarshal(rb, &rows)
		key := s.chaveOrgBytes()
		out := []map[string]any{}
		tec := map[string]map[string]any{}
		for _, x := range rows {
			dec, err := edupkg.DecodeLine(asString(x["dados"]), key)
			if err != nil {
				continue
			}
			dm, _ := dec.(map[string]any)
			if asString(x["colecao"]) == "presenca_tec" {
				id := strings.Replace(asString(x["id"]), "presenca_tec/", "presenca/", 1)
				tec[id] = dm
			} else {
				out = append(out, map[string]any{"id": asString(x["id"]), "em": asString(x["em"]), "dados": dm})
			}
		}
		for _, o := range out {
			if t, ok := tec[asString(o["id"])]; ok {
				base, _ := o["dados"].(map[string]any)
				merged := map[string]any{}
				for k, v := range base {
					merged[k] = v
				}
				for k, v := range t {
					merged[k] = v
				}
				o["dados"] = merged
			}
		}
		// IPs (só a conta da DPE consegue ler; falha em silêncio)
		if st2, rb2, err2 := s.supaHTTP("GET", "/rest/v1/educstat_ips?select=id,ip&em=gt."+url.QueryEscape(desde), tok, nil); err2 == nil && st2 < 300 {
			var ips []map[string]any
			if json.Unmarshal(rb2, &ips) == nil {
				m := map[string]string{}
				for _, x := range ips {
					m[asString(x["id"])] = asString(x["ip"])
				}
				for _, o := range out {
					if ip, ok := m[asString(o["id"])]; ok {
						o["ip"] = ip
					}
				}
			}
		}
		writeJSON(w, 200, map[string]any{"ok": true, "docs": out})
		return
	case "pull":
		s.supaPull(w, req.Arg, tok, base)
		return
	case "pullIds":
		ids := []string{}
		if arr, ok := req.Arg.([]any); ok {
			for _, v := range arr {
				id := strings.TrimSpace(asString(v))
				if id != "" && len(id) <= 200 && len(ids) < 5000 {
					ids = append(ids, id)
				}
			}
		}
		key := s.chaveOrgBytes()
		out := []any{}
		falhas := []any{}
		for i := 0; i < len(ids); i += 40 {
			end := i + 40
			if end > len(ids) {
				end = len(ids)
			}
			lista := make([]string, 0, end-i)
			for _, id := range ids[i:end] {
				lista = append(lista, supaQuote(id))
			}
			q := url.Values{}
			q.Set("select", "id,colecao,em,dados,autor,origem,recebido")
			q.Set("id", "in.("+strings.Join(lista, ",")+")")
			st, rb, err := s.supaHTTP("GET", base+"?"+q.Encode(), tok, nil)
			if err != nil {
				writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
				return
			}
			if st >= 300 {
				writeJSON(w, 200, supaFailMsg(st, string(rb)))
				return
			}
			var rows []map[string]any
			_ = json.Unmarshal(rb, &rows)
			for _, x := range rows {
				k := asString(x["recebido"])
				if k == "" {
					k = asString(x["em"])
				}
				dec, err := edupkg.DecodeLine(asString(x["dados"]), key)
				if err != nil {
					falhas = append(falhas, map[string]any{"id": x["id"], "colecao": x["colecao"], "em": x["em"], "k": k, "origem": x["origem"], "autor": x["autor"], "bruto": strings.HasPrefix(asString(x["dados"]), "raw1:")})
					continue
				}
				out = append(out, map[string]any{"id": x["id"], "colecao": x["colecao"], "em": x["em"], "k": k, "autor": x["autor"], "dados": dec})
			}
		}
		writeJSON(w, 200, map[string]any{"ok": true, "docs": out, "falhasCifra": falhas})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": false, "erro": "operação desconhecida: " + req.Op})
}

func (s *Server) supaPull(w http.ResponseWriter, arg any, tok, base string) {
	campo := "recebido"
	desde := "1970-01-01T00:00:00Z"
	ano := 0
	if m, ok := arg.(map[string]any); ok {
		if v := asString(m["desde"]); v != "" {
			desde = v
		}
		if asString(m["campo"]) == "em" {
			campo = "em"
		}
		ano = toInt(m["ano"])
	} else if v := strings.TrimSpace(asString(arg)); v != "" {
		desde = v
	}

	key := s.chaveOrgBytes()
	ler := func(campoAtual string) ([]any, []any, string) {
		out := []any{}
		falhas := []any{}
		curK, curID := "", ""
		for page := 0; page < 400; page++ {
			q := url.Values{}
			if campoAtual == "recebido" {
				q.Set("select", "id,colecao,em,dados,autor,origem,recebido")
			} else {
				q.Set("select", "id,colecao,em,dados,autor,origem")
			}
			if ano > 0 {
				q.Set("ano", "eq."+fmt.Sprint(ano))
				q.Set("colecao", "in.(fichas,alfa)")
			} else {
				q.Set("colecao", "not.in.(presenca,presenca_tec)")
			}
			if curK != "" {
				q.Set("or", fmt.Sprintf("(%s.gt.%s,and(%s.eq.%s,id.gt.%s))", campoAtual, supaQuote(curK), campoAtual, supaQuote(curK), supaQuote(curID)))
			} else if ano > 0 {
				// sem filtro de cursor: ano já limita
			} else {
				q.Set(campoAtual, "gt."+desde)
			}
			q.Set("order", campoAtual+".asc,id.asc")
			q.Set("limit", "500")
			st, rb, err := s.supaHTTP("GET", base+"?"+q.Encode(), tok, nil)
			if err != nil {
				return nil, nil, err.Error()
			}
			if st >= 300 {
				txt := string(rb)
				if campoAtual == "recebido" && page == 0 && (strings.Contains(txt, "recebido") || strings.Contains(txt, "42703") || strings.Contains(strings.ToLower(txt), "column")) {
					return nil, nil, "semColuna"
				}
				m := supaFailMsg(st, txt)
				return nil, nil, asString(m["erro"])
			}
			var rows []map[string]any
			if err := json.Unmarshal(rb, &rows); err != nil {
				return nil, nil, "resposta inválida do servidor"
			}
			if len(rows) == 0 {
				break
			}
			for _, x := range rows {
				k := asString(x[campoAtual])
				if k == "" {
					k = asString(x["em"])
				}
				dec, err := edupkg.DecodeLine(asString(x["dados"]), key)
				if err != nil {
					falhas = append(falhas, map[string]any{"id": x["id"], "colecao": x["colecao"], "em": x["em"], "k": k, "origem": x["origem"], "autor": x["autor"]})
					continue
				}
				out = append(out, map[string]any{"id": x["id"], "colecao": x["colecao"], "em": x["em"], "k": k, "autor": x["autor"], "dados": dec})
			}
			last := rows[len(rows)-1]
			curK = asString(last[campoAtual])
			if curK == "" {
				curK = asString(last["em"])
			}
			curID = asString(last["id"])
			if len(rows) < 500 {
				break
			}
		}
		return out, falhas, ""
	}

	docs, falhas, msg := ler(campo)
	if msg == "semColuna" {
		campo = "em"
		docs, falhas, msg = ler(campo)
	}
	if msg != "" {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": msg})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "docs": docs, "falhasCifra": falhas, "campo": campo})
}

// handleAuthServidor implementa auth:servidor do Electron: entrar com a conta
// do Supabase (email/palavra-passe), registar o nível e criar o utilizador
// local que permite entradas seguintes sem internet.
func (s *Server) handleAuthServidor(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
		Senha string `json:"senha"`
	}
	_ = readJSON(r, &req)
	email := strings.ToLower(strings.TrimSpace(req.Email))
	senha := req.Senha
	if !strings.Contains(email, "@") || len(email) > 200 || senha == "" || len(senha) > 200 {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "Email ou palavra-passe da conta do servidor errados."})
		return
	}
	j, err := s.supaLogin(email, senha)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
		return
	}
	user, _ := j["user"].(map[string]any)
	uid := asString(user["id"])
	tok := asString(j["access_token"])
	conta := s.supaConta(uid, tok)
	if conta == nil || (asString(conta["papel"]) != "provincial" && asString(conta["papel"]) != "distrital") {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "Esta conta do servidor ainda não tem nível (DPE ou SDEJT). Peça à DPE para a registar."})
		return
	}
	papel := "distrito"
	dist := 0
	if asString(conta["papel"]) == "provincial" {
		papel = "central"
	} else {
		dist = toInt(conta["dist"])
	}

	users := s.loadUsers()
	cfg, _ := s.Store.Load("config")
	inst, _ := cfg["instalacao"].(map[string]any)
	novo := len(users) == 0 || inst == nil
	if !novo {
		instPapel := asString(inst["papel"])
		instDist := toInt(inst["dist"])
		if papel == "distrito" && instPapel == "distrito" && instDist != dist {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": fmt.Sprintf("Este computador é do SDEJT %d: a conta %s é de outro distrito.", instDist, asString(conta["nome"]))})
			return
		}
		if papel == "distrito" && instPapel == "central" {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": "Este é um computador da DPE: entre com uma conta da DPE."})
			return
		}
	}

	// grava a sessão (access + refresh) para a sincronização
	m := s.supaSess()
	if m == nil {
		m = map[string]any{}
	}
	m["conta"] = conta
	m["nome"] = asString(conta["nome"])
	m["papel"] = asString(conta["papel"])
	s.setSupaSess(m)

	// utilizador local (entradas seguintes sem internet)
	id := strings.ToLower(strings.SplitN(email, "@", 2)[0])
	id = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			return r
		default:
			return '.'
		}
	}, id)
	id = strings.TrimLeft(id, "._-")
	if len(id) > 30 {
		id = id[:30]
	}
	if len(id) < 2 {
		id = "conta." + id
	}
	if u, ok := users[id]; ok && !truthy(u["servidor"]) {
		id = ("srv." + id)
		if len(id) > 30 {
			id = id[:30]
		}
	}
	sal := randHex(16)
	dk, err := scrypt.Key([]byte(senha), []byte(sal), 16384, 8, 1, 32)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
		return
	}
	agora := time.Now().UTC().Format(time.RFC3339)
	criado := agora
	if old, ok := users[id]; ok {
		if v := asString(old["criado"]); v != "" {
			criado = v
		}
	}
	u := map[string]any{}
	if old, ok := users[id]; ok {
		for k, v := range old {
			u[k] = v
		}
	}
	u["utilizador"] = id
	u["nome"] = func() string {
		if n := asString(conta["nome"]); n != "" {
			return n
		}
		return email
	}()
	u["email"] = email
	u["perfil"] = 3
	u["dist"] = dist
	u["activo"] = true
	u["apagado"] = false
	u["pendente"] = false
	u["mudar"] = false
	u["servidor"] = true
	u["central"] = true
	u["sal"] = sal
	u["hash"] = hex.EncodeToString(dk)
	u["em"] = agora
	u["senhaEm"] = agora
	u["criado"] = criado
	users[id] = u
	if err := s.saveUsers(users); err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
		return
	}

	pub := map[string]any{}
	for k, v := range u {
		if k != "hash" && k != "sal" {
			pub[k] = v
		}
	}
	resp := map[string]any{"ok": true, "utilizador": pub, "registo": u, "conta": conta}
	if novo {
		resp["inst"] = map[string]any{"papel": papel, "dist": dist, "id": randHex(6)}
		resp["novo"] = true
	} else {
		resp["novo"] = false
	}
	writeJSON(w, 200, resp)
}
