package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type netSession struct {
	Email string `json:"email"`
	Token string `json:"token"`
	Nome  string `json:"nome,omitempty"`
	Papel string `json:"papel,omitempty"`
}

func (s *Server) netCfgPath() string { return filepath.Join(s.Store.Dir, "config-go.json") }

func (s *Server) loadNetCfg() map[string]any {
	b, err := os.ReadFile(s.netCfgPath())
	if err != nil {
		return map[string]any{}
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return map[string]any{}
	}
	return m
}
func (s *Server) saveNetCfg(m map[string]any) {
	b, _ := json.MarshalIndent(m, "", "  ")
	_ = os.WriteFile(s.netCfgPath(), b, 0o644)
}

func (s *Server) serverCfg() (string, string, string) {
	// Apps Script mode: url = WebApp URL, chave = shared token, tabela = sheet/namespace
	cfg := s.loadNetCfg()
	sc, _ := cfg["servidor"].(map[string]any)
	urlS := strings.TrimSpace(asString(sc["url"]))
	key := strings.TrimSpace(asString(sc["chave"]))
	tab := strings.TrimSpace(asString(sc["tabela"]))
	if urlS == "" { urlS = strings.TrimSpace(s.AppCfg.Server.URL) }
	if key == "" { key = strings.TrimSpace(s.AppCfg.Server.Chave) }
	if tab == "" { tab = strings.TrimSpace(s.AppCfg.Server.Tabela) }
	if tab == "" { tab = "educstat_docs" }
	return strings.TrimRight(urlS, "/"), key, tab
}

func (s *Server) getNetSess() *netSession {
	cfg := s.loadNetCfg()
	m, _ := cfg["sessao"].(map[string]any)
	if m == nil { return nil }
	sess := &netSession{Email: asString(m["email"]), Token: asString(m["token"]), Nome: asString(m["nome"]), Papel: asString(m["papel"])}
	if sess.Email == "" && sess.Token == "" { return nil }
	return sess
}
func (s *Server) setNetSess(sess *netSession) {
	cfg := s.loadNetCfg()
	if sess == nil { delete(cfg, "sessao") } else {
		cfg["sessao"] = map[string]any{"email": sess.Email, "token": sess.Token, "nome": sess.Nome, "papel": sess.Papel}
	}
	s.saveNetCfg(cfg)
}

func (s *Server) appsScriptCall(payload map[string]any) (map[string]any, error) {
	baseURL, key, tabela := s.serverCfg()
	if baseURL == "" {
		return nil, fmt.Errorf("Servidor Apps Script não configurado. Defina o URL do Web App em Administração > Servidor.")
	}
	if payload == nil { payload = map[string]any{} }
	payload["tabela"] = tabela
	if key != "" { payload["chave"] = key }
	sess := s.getNetSess()
	if sess != nil {
		if sess.Token != "" { payload["token"] = sess.Token }
		if sess.Email != "" { payload["email"] = sess.Email }
	}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequest("POST", baseURL, bytes.NewReader(b))
	if err != nil { return nil, err }
	req.Header.Set("Content-Type", "application/json")
	cl := &http.Client{Timeout: 30 * time.Second}
	resp, err := cl.Do(req)
	if err != nil { return nil, err }
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Apps Script HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(rb)))
	}
	var out map[string]any
	if err := json.Unmarshal(rb, &out); err != nil {
		// some Apps Script deployments return plain text
		return map[string]any{"ok": true, "raw": string(rb)}, nil
	}
	return out, nil
}

func (s *Server) ensureSess() (*netSession, error) {
	sess := s.getNetSess()
	if sess == nil { return nil, fmt.Errorf("não autenticado no servidor") }
	return sess, nil
}
func (s *Server) supaToken() string { sess := s.getNetSess(); if sess==nil { return "" }; return sess.Token }

func sanitizeID(v string) string {
	re := regexp.MustCompile(`[^a-zA-Z0-9._-]+`)
	v = re.ReplaceAllString(v, "_")
	v = strings.Trim(v, "_")
	if v == "" { v = "doc" }
	if len(v) > 120 { v = v[:120] }
	return v
}
func colKey(colecao, id string) string { return colecao + "__" + sanitizeID(id) }

func (s *Server) handleNetServidor(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Op string         `json:"op"`
		S  map[string]any `json:"s"`
	}
	_ = readJSON(r, &req)
	cfg := s.loadNetCfg()
	tipo := s.serverTipo()
	switch req.Op {
	case "ler", "estado":
		if tipo == "supabase" {
			u, k, tab := s.supabaseCfg()
			sess := s.supaSess()
			resp := map[string]any{"ok": true, "url": u, "chave": k, "tabela": tab, "tipo": "supabase"}
			if sess != nil {
				resp["email"] = asString(sess["email"])
				resp["nome"] = asString(sess["nome"])
				if conta, ok := sess["conta"].(map[string]any); ok {
					resp["conta"] = conta
				}
			}
			writeJSON(w, 200, resp)
			return
		}
		urlS, key, tab := s.serverCfg()
		sess := s.getNetSess()
		resp := map[string]any{"ok": true, "url": urlS, "chave": key, "tabela": tab, "tipo": "apps_script"}
		if sess != nil { resp["email"] = sess.Email; resp["nome"] = sess.Nome }
		writeJSON(w, 200, resp)
	case "repor":
		cur, _ := cfg["servidor"].(map[string]any); if cur==nil { cur=map[string]any{} }
		cur["url"] = ""; cur["chave"] = ""; delete(cur, "tipo"); cfg["servidor"]=cur; delete(cfg,"sessao"); delete(cfg, "supabase"); s.saveNetCfg(cfg)
		u, k, tab := s.supabaseCfg(); writeJSON(w,200,map[string]any{"ok":true,"url":u,"chave":k,"tabela":tab,"tipo":"supabase"})
	case "definir":
		if req.S == nil { req.S = map[string]any{} }
		u := strings.TrimSpace(asString(req.S["url"]))
		key := strings.TrimSpace(asString(req.S["chave"]))
		tab := strings.TrimSpace(asString(req.S["tabela"]))
		tipoPedido := strings.TrimSpace(asString(req.S["tipo"]))
		if u != "" {
			pu, err := url.Parse(u)
			if err != nil || (pu.Scheme != "https" && pu.Scheme != "http") {
				writeJSON(w, 200, map[string]any{"ok": false, "erro": "URL inválido."})
				return
			}
			u = strings.TrimRight(pu.String(), "/")
		}
		if tab != "" && !regexp.MustCompile(`^[a-zA-Z0-9_]+$`).MatchString(tab) {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": "Nome de tabela inválido"})
			return
		}
		cur, _ := cfg["servidor"].(map[string]any)
		if cur == nil { cur = map[string]any{} }
		if u != "" { cur["url"] = u }
		cur["chave"] = key
		if tab != "" { cur["tabela"] = tab }
		if tipoPedido == "supabase" || tipoPedido == "apps_script" {
			cur["tipo"] = tipoPedido
		} else if u != "" {
			if strings.Contains(strings.ToLower(u), ".supabase.co") { cur["tipo"] = "supabase" } else { cur["tipo"] = "apps_script" }
		}
		cfg["servidor"] = cur
		s.saveNetCfg(cfg)
		// mirror to app config
		if u != "" { s.AppCfg.Server.URL = u }
		s.AppCfg.Server.Chave = key
		if tab != "" { s.AppCfg.Server.Tabela = tab }
		_ = s.AppCfg.Save()
		if s.serverTipo() == "supabase" {
			u2, k2, t2 := s.supabaseCfg()
			writeJSON(w, 200, map[string]any{"ok": true, "url": u2, "chave": k2, "tabela": t2, "tipo": "supabase"})
			return
		}
		urlS, key2, tab2 := s.serverCfg()
		writeJSON(w, 200, map[string]any{"ok": true, "url": urlS, "chave": key2, "tabela": tab2, "tipo": "apps_script"})
	default:
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "operação desconhecida"})
	}
}
func (s *Server) colecaoPermitida(col string) bool {
	switch col {
	case "fichas", "resumo", "escolas", "alfa", "centros", "utilizadores", "config", "registo", "mensagens", "populacao", "conflitos":
		return true
	default:
		return false
	}
}

func localUserToConta(id string, v map[string]any) map[string]any {
	return map[string]any{
		"user_id": id,
		"email":   id,
		"nome":    asString(v["nome"]),
		"perfil":  v["perfil"],
		"dist":    v["dist"],
		"activo":  v["activo"] != false,
	}
}

func (s *Server) handleNetSync(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Op      string `json:"op"`
		Colecao string `json:"colecao"`
		Arg     any    `json:"arg"`
	}
	_ = readJSON(r, &req)

	// Enquanto a migração para o Google Drive não está concluída, o backend
	// Supabase original (contas existentes) continua a ser usado quando
	// configurado — ou por omissão, sem configuração.
	if s.serverTipo() == "supabase" {
		s.handleSupabaseSync(w, req)
		return
	}

	colecao := strings.TrimSpace(req.Colecao)

	switch req.Op {
	case "entrar":
		a, _ := req.Arg.(map[string]any)
		email := strings.TrimSpace(asString(a["email"]))
		senha := asString(a["senha"])
		if email == "" || senha == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": "email e palavra-passe obrigatórios"})
			return
		}
		// Try Apps Script first if configured
		baseURL := s.appsScriptURL()
		if baseURL != "" {
			res, err := s.appsScriptCall(map[string]any{"op": "entrar", "email": email, "senha": senha})
			if err == nil && res != nil {
				if ok, _ := res["ok"].(bool); ok {
					tok := asString(res["token"])
					if tok == "" { tok = asString(res["accessToken"]) }
					s.setNetSess(&netSession{Email: email, Token: tok, Nome: asString(res["nome"]), Papel: asString(res["papel"]) })
					res["email"] = email
					res["tipo"] = "apps_script"
					writeJSON(w, 200, res)
					return
				}
				// if explicit error from server, return it
				if msg := asString(res["erro"]); msg != "" {
					writeJSON(w, 200, map[string]any{"ok": false, "erro": msg})
					return
				}
			}
			// fall back to local users if Apps Script unavailable
		}
		// Local fallback login (migrated users)
		users := s.loadUsers()
		u := users[email]
		if u == nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": "Utilizador não encontrado. Configure o Apps Script ou importe/migre utilizadores."})
			return
		}
		if u["activo"] == false {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": "Conta desactivada."})
			return
		}
		sal, _ := u["sal"].(string)
		hash, _ := u["hash"].(string)
		if !s.verifyPassword(senha, sal, hash) {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": "Palavra-passe incorrecta."})
			return
		}
		s.setNetSess(&netSession{Email: email, Token: "local:" + email, Nome: asString(u["nome"]), Papel: fmt.Sprint(u["perfil"])})
		writeJSON(w, 200, map[string]any{"ok": true, "email": email, "nome": u["nome"], "perfil": u["perfil"], "dist": u["dist"], "tipo": "local"})
		return
	case "sair":
		s.setNetSess(nil)
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	case "quem":
		sess := s.getNetSess()
		if sess == nil { writeJSON(w, 200, map[string]any{"ok": false}); return }
		docs := s.presenceList(req.Arg)
		writeJSON(w, 200, map[string]any{"ok": true, "email": sess.Email, "nome": sess.Nome, "docs": docs})
		return
	case "ping":
		sess := s.getNetSess()
		if sess == nil { writeJSON(w, 200, map[string]any{"ok": false, "erro": "n?o autenticado"}); return }
		s.presencePing(req.Arg, sess)
		writeJSON(w, 200, map[string]any{"ok": true, "email": sess.Email})
		return
	case "contas":
		// try Apps Script, fallback to local users
		baseURL := s.appsScriptURL()
		if baseURL != "" {
			res, err := s.appsScriptCall(map[string]any{"op": "contas"})
			if err == nil && res != nil {
				if _, ok := res["contas"]; ok { writeJSON(w, 200, res); return }
				if ok, _ := res["ok"].(bool); ok { writeJSON(w, 200, res); return }
			}
		}
		us := s.loadUsers()
		arr := []any{}
		for k, v := range us { arr = append(arr, localUserToConta(k, v)) }
		writeJSON(w, 200, map[string]any{"ok": true, "contas": arr, "fonte": "local"})
		return
	}

	if !s.colecaoPermitida(colecao) && req.Op != "publicar" {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "coleção inválida"})
		return
	}

	// For data ops: use Apps Script when configured; otherwise local-only no-op sync
	baseURL := s.appsScriptURL()
	if baseURL == "" {
		// local mode: behave gracefully (shape compatible with frontend)
		switch req.Op {
		case "pull":
			since := asStringArg(req.Arg, "desde"); if since == "" { since = asStringArg(req.Arg, "since") }
			writeJSON(w, 200, map[string]any{"ok": true, "docs": []any{}, "rows": []any{}, "nextSince": since, "campo": asStringArg(req.Arg, "campo")})
		case "pullIds":
			writeJSON(w, 200, map[string]any{"ok": true, "docs": []any{}, "rows": []any{}, "falhasCifra": []any{}})
		case "push":
			rows, _ := req.Arg.([]any); writeJSON(w, 200, map[string]any{"ok": true, "n": len(rows), "local": true})
		case "publicar", "teste":
			writeJSON(w, 200, map[string]any{"ok": false, "erro": "Servidor Apps Script n?o configurado."})
		default:
			writeJSON(w, 200, map[string]any{"ok": false, "erro": "opera??o desconhecida: " + req.Op})
		}
		return
	}

	// Apps Script-backed ops
	payload := map[string]any{"op": req.Op, "colecao": colecao, "arg": req.Arg}
	res, err := s.appsScriptCall(payload)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
		return
	}
	if res == nil { res = map[string]any{"ok": false, "erro": "Resposta vazia do servidor"} }
	// normalize common shapes
	if _, ok := res["ok"]; !ok { res["ok"] = true }
	writeJSON(w, 200, res)
}

func asStringArg(arg any, key string) string {
	m, _ := arg.(map[string]any)
	if m == nil { return "" }
	return asString(m[key])
}


func (s *Server) presencePing(arg any, sess *netSession) {
	m, _ := arg.(map[string]any)
	if m == nil { return }
	id := asString(m["id"])
	if id == "" { id = "presenca/" + sanitizeID(sess.Email) }
	st := s.loadNetCfg()
	pres, _ := st["presenca"].(map[string]any)
	if pres == nil { pres = map[string]any{} }
	pres[id] = map[string]any{"dados": m["dados"], "em": time.Now().Format(time.RFC3339), "ip": ""}
	st["presenca"] = pres
	s.saveNetCfg(st)
}

func (s *Server) presenceList(arg any) []any {
	st := s.loadNetCfg()
	pres, _ := st["presenca"].(map[string]any)
	out := []any{}
	cut := time.Now().Add(-10 * time.Minute)
	for _, v := range pres {
		vm, _ := v.(map[string]any)
		if vm == nil { continue }
		emStr := asString(vm["em"])
		if t, err := time.Parse(time.RFC3339, emStr); err == nil {
			if t.Before(cut) { continue }
		}
		out = append(out, map[string]any{"dados": vm["dados"], "em": emStr, "ip": vm["ip"]})
	}
	// if Apps Script configured, try remote quem
	baseURL := s.appsScriptURL()
	if baseURL != "" {
		if res, err := s.appsScriptCall(map[string]any{"op": "quem", "arg": arg}); err == nil && res != nil {
			if docs, ok := res["docs"].([]any); ok && len(docs) > 0 { return docs }
		}
	}
	return out
}
