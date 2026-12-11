package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"edudata/internal/version"
)

func (s *Server) handleRelPdf(w http.ResponseWriter, r *http.Request) {
	var req struct {
		HTML string         `json:"html"`
		Nome string         `json:"nome"`
		Opts map[string]any `json:"opts"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, 400, map[string]any{"erro": "pedido inválido"})
		return
	}
	html := req.HTML
	if strings.TrimSpace(html) == "" {
		writeJSON(w, 400, map[string]any{"erro": "HTML vazio"})
		return
	}
	tmpHTML := filepath.Join(os.TempDir(), fmt.Sprintf("edudata_rel_%d.html", time.Now().UnixNano()))
	tmpPDF := filepath.Join(os.TempDir(), fmt.Sprintf("edudata_rel_%d.pdf", time.Now().UnixNano()))
	if err := os.WriteFile(tmpHTML, []byte(html), 0o644); err != nil {
		writeJSON(w, 500, map[string]any{"erro": err.Error()})
		return
	}
	defer os.Remove(tmpHTML)
	defer os.Remove(tmpPDF)

	edge := findBrowser()
	if edge == "" {
		writeJSON(w, 500, map[string]any{"erro": "Não foi encontrado Microsoft Edge/Chrome para gerar PDF. Instale o Edge ou Chrome."})
		return
	}
	args := []string{"--headless=new", "--disable-gpu", "--no-pdf-header-footer", "--print-to-pdf=" + tmpPDF, "file:///" + filepath.ToSlash(tmpHTML)}
	cmd := exec.Command(edge, args...)
	var errb bytes.Buffer
	cmd.Stdout = &errb
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		writeJSON(w, 500, map[string]any{"erro": "Falha ao gerar PDF: " + strings.TrimSpace(errb.String())})
		return
	}
	b, err := os.ReadFile(tmpPDF)
	if err != nil {
		writeJSON(w, 500, map[string]any{"erro": "PDF não gerado: " + err.Error()})
		return
	}
	name := sanitizeName(req.Nome)
	if name == "" {
		name = "relatorio.pdf"
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", name))
	w.WriteHeader(200)
	_, _ = w.Write(b)
}

func findBrowser() string {
	cands := []string{
		os.ExpandEnv(`$ProgramFiles\Microsoft\Edge\Application\msedge.exe`),
		os.ExpandEnv(`${ProgramFiles(x86)}\Microsoft\Edge\Application\msedge.exe`),
		os.ExpandEnv(`$LocalAppData\Microsoft\Edge\Application\msedge.exe`),
		os.ExpandEnv(`$ProgramFiles\Google\Chrome\Application\chrome.exe`),
		os.ExpandEnv(`${ProgramFiles(x86)}\Google\Chrome\Application\chrome.exe`),
		os.ExpandEnv(`$LocalAppData\Google\Chrome\Application\chrome.exe`),
	}
	for _, c := range cands {
		if c == "" {
			continue
		}
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	for _, name := range []string{"msedge.exe", "msedge", "google-chrome", "chrome"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

// JanelaHook deixa a versão desktop tratar acções da janela (sair, ecrã inteiro).
// Recebe a acção e devolve true quando a tratou. Fica nil no modo navegador.
var JanelaHook func(a string) bool

// JanelaEstadoHook devolve o estado da janela nativa (maximizada/ecrã inteiro).
// Fica nil no modo navegador.
var JanelaEstadoHook func() map[string]any

func (s *Server) handleJanela(w http.ResponseWriter, r *http.Request) {
	var req struct {
		A string `json:"a"`
	}
	_ = readJSON(r, &req)
	switch req.A {
	case "pasta":
		_ = os.MkdirAll(s.Store.Dir, 0o755)
		_ = exec.Command("explorer.exe", s.Store.Dir).Start()
		writeJSON(w, 200, map[string]any{"ok": true})
	case "estadoJanela":
		if JanelaEstadoHook != nil {
			writeJSON(w, 200, JanelaEstadoHook())
			return
		}
		writeJSON(w, 200, map[string]any{"maximizado": false, "ecra": false})
	default:
		if JanelaHook != nil && JanelaHook(req.A) {
			out := map[string]any{"ok": true}
			if JanelaEstadoHook != nil {
				for k, v := range JanelaEstadoHook() {
					out[k] = v
				}
			}
			writeJSON(w, 200, out)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}
}

func (s *Server) handleImpDiario(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Op string `json:"op"`
		A  any    `json:"a"`
	}
	_ = readJSON(r, &req)
	dir := filepath.Join(s.Store.Dir, "importacoes")
	_ = os.MkdirAll(dir, 0o755)
	switch req.Op {
	case "guardar":
		m, ok := req.A.(map[string]any)
		if !ok {
			writeJSON(w, 400, map[string]any{"erro": "diário inválido"})
			return
		}
		id, _ := m["id"].(string)
		if !safeName(id) {
			writeJSON(w, 400, map[string]any{"erro": "id inválido"})
			return
		}
		b, _ := json.Marshal(m)
		_ = os.WriteFile(filepath.Join(dir, id+".json"), b, 0o644)
		entries, _ := os.ReadDir(dir)
		names := []string{}
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".json") {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		if len(names) > 10 {
			for _, n := range names[:len(names)-10] {
				_ = os.Remove(filepath.Join(dir, n))
			}
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	case "ler":
		id, _ := req.A.(string)
		if !safeName(id) {
			writeJSON(w, 200, nil)
			return
		}
		b, err := os.ReadFile(filepath.Join(dir, id+".json"))
		if err != nil {
			writeJSON(w, 200, nil)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		_, _ = w.Write(b)
	case "listar":
		entries, _ := os.ReadDir(dir)
		names := []string{}
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".json") {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		out := []any{}
		for i := len(names) - 1; i >= 0; i-- {
			b, err := os.ReadFile(filepath.Join(dir, names[i]))
			if err != nil {
				continue
			}
			var d map[string]any
			if json.Unmarshal(b, &d) != nil {
				continue
			}
			docs, _ := d["docs"].([]any)
			novos := 0
			for _, x := range docs {
				if xm, ok := x.(map[string]any); ok {
					if xm["antes"] == nil {
						novos++
					}
				}
			}
			out = append(out, map[string]any{"id": d["id"], "em": d["em"], "por": d["por"], "ficheiro": d["ficheiro"], "politica": d["politica"], "n": len(docs), "novos": novos, "desfeito": d["desfeito"]})
		}
		writeJSON(w, 200, out)
	case "marcar":
		m, ok := req.A.(map[string]any)
		if !ok {
			writeJSON(w, 200, nil)
			return
		}
		id, _ := m["id"].(string)
		if !safeName(id) {
			writeJSON(w, 200, nil)
			return
		}
		p := filepath.Join(dir, id+".json")
		b, err := os.ReadFile(p)
		if err != nil {
			writeJSON(w, 200, nil)
			return
		}
		var d map[string]any
		if json.Unmarshal(b, &d) != nil {
			writeJSON(w, 200, nil)
			return
		}
		d["desfeito"] = map[string]any{"em": time.Now().Format(time.RFC3339), "por": m["por"], "repostos": m["repostos"], "mantidos": m["mantidos"]}
		b2, _ := json.Marshal(d)
		_ = os.WriteFile(p, b2, 0o644)
		writeJSON(w, 200, map[string]any{"ok": true})
	default:
		writeJSON(w, 400, map[string]any{"erro": "operação desconhecida"})
	}
}

func safeName(s string) bool {
	return s != "" && !strings.Contains(s, "..") && !strings.ContainsAny(s, `\/:`) && len(s) < 120
}

func (s *Server) handleDadosOp(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Op string `json:"op"`
		A  any    `json:"a"`
	}
	_ = readJSON(r, &req)
	cfg, _ := s.Store.Load("config")
	prefs, _ := cfg["preferenciasDados"].(map[string]any)
	if prefs == nil {
		prefs = map[string]any{}
	}
	if s.handleDadosBaseOp(w, req.Op, req.A) {
		return
	}
	switch req.Op {
	case "estado":
		at := s.baseAtualInfo()
		estado := map[string]any{
			"pronto":      s.dadosBasePronto(),
			"pasta":       s.Store.Dir,
			"ultima":      nil,
			"repo":        "albertoadelia/edu-data-concept",
			"versaoBase":  nil,
			"versaoApp":   version.Number,
			"origem":      nil,
			"instaladaEm": nil,
		}
		if at != nil {
			estado["versaoBase"] = at.Versao
			estado["origem"] = at.Origem
			estado["instaladaEm"] = at.Em
		}
		for k, v := range s.bootstrapEstado() {
			estado[k] = v
		}
		writeJSON(w, 200, estado)
	case "bootstrapEstado":
		writeJSON(w, 200, s.bootstrapEstado())
	case "bootstrapPuxar":
		s.bootstrapPuxar(w, req.A)
	case "preferencias":
		writeJSON(w, 200, prefs)
	case "definir":
		a, _ := req.A.(map[string]any)
		if a != nil {
			for k, v := range a {
				prefs[k] = v
			}
			if cfg == nil {
				cfg = map[string]any{}
			}
			cfg["preferenciasDados"] = prefs
			_ = s.Store.Save("config", cfg)
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	case "ignorar":
		prefs["ignorada"] = req.A
		prefs["lembrarAte"] = nil
		if cfg == nil {
			cfg = map[string]any{}
		}
		cfg["preferenciasDados"] = prefs
		_ = s.Store.Save("config", cfg)
		writeJSON(w, 200, map[string]any{"ok": true})
	case "lembrar":
		days := 1.0
		if v, ok := req.A.(float64); ok && v > 0 {
			days = v
		}
		prefs["lembrarAte"] = time.Now().Add(time.Duration(days*24) * time.Hour).Format(time.RFC3339)
		if cfg == nil {
			cfg = map[string]any{}
		}
		cfg["preferenciasDados"] = prefs
		_ = s.Store.Save("config", cfg)
		writeJSON(w, 200, map[string]any{"ok": true, "ate": prefs["lembrarAte"]})
	case "repor":
		delete(prefs, "ignorada")
		delete(prefs, "lembrarAte")
		if cfg == nil {
			cfg = map[string]any{}
		}
		cfg["preferenciasDados"] = prefs
		_ = s.Store.Save("config", cfg)
		writeJSON(w, 200, map[string]any{"ok": true})
	case "verificar", "verificarAuto":
		writeJSON(w, 200, map[string]any{"ok": true, "estado": "local", "mensagem": "Verifica??o online de actualiza??es n?o est? totalmente integrada no modo Go; use 'Releases'."})
	case "releases":
		writeJSON(w, 200, s.fetchGithubReleases())
	case "changelog":
		writeJSON(w, 200, map[string]any{"texto": ""})
	case "historico":
		h, _ := prefs["historico"].([]any)
		if h == nil {
			h = []any{}
		}
		writeJSON(w, 200, h)
	case "autoAtualizar":
		writeJSON(w, 200, map[string]any{"ok": false})
	case "transferidos", "ficheiros":
		writeJSON(w, 200, map[string]any{"ok": true, "pasta": "", "lista": []any{}, "categorias": []any{}})
	case "abrirPastaT":
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "N?o dispon?vel no modo web."})
	case "naoUsar":
		writeJSON(w, 200, map[string]any{"ok": true})
	case "exportar":
		// export a JSON backup (download handled by separate endpoint? return data)
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "Use Admin > C?pia/Exportar para descarregar os dados."})
	case "importar":
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "Use o selector de ficheiro para importar a c?pia/pacote."})
	case "transferir", "transferirApp", "abrirInstalador", "transferirDrive", "transferirFicheiro", "instalarAgora", "publicarFicheiro", "retirarFicheiro", "usarFicheiro", "mostrarTransferido", "abrirTransferido", "reverter", "exportarLimites", "sugestao":
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "Esta opera??o est? dispon?vel apenas na vers?o desktop completa. No modo Go use exportar/importar pacote/c?pia ou copie a pasta de dados."})
	default:
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "opera??o desconhecida: " + req.Op})
	}
}

func (s *Server) fetchGithubReleases() map[string]any {
	u := "https://api.github.com/repos/albertoadelia/edu-data-concept/releases?per_page=10"
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "EduData-Concept-Go")
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return map[string]any{"ok": false, "releases": []any{}, "erro": err.Error()}
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	var arr []map[string]any
	if json.Unmarshal(b, &arr) != nil {
		return map[string]any{"ok": false, "releases": []any{}}
	}
	out := []map[string]any{}
	for _, it := range arr {
		out = append(out, map[string]any{"tag": it["tag_name"], "nome": it["name"], "data": it["published_at"], "notas": it["body"], "url": it["html_url"]})
	}
	return map[string]any{"ok": true, "releases": out}
}

func asString(v any) string { s, _ := v.(string); return s }

func (s *Server) handleNetModo(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Op   string `json:"op"`
		Modo string `json:"modo"`
		V    string `json:"v"`
	}
	_ = readJSON(r, &req)
	cfg := s.loadNetCfg()
	modoReq := strings.TrimSpace(req.Modo)
	if modoReq == "" {
		modoReq = strings.TrimSpace(req.V)
	}
	if req.Op == "definir" && modoReq != "" {
		cfg["modoSync"] = modoReq
		s.saveNetCfg(cfg)
	} else if req.Op == "" && modoReq != "" {
		cfg["modoSync"] = modoReq
		s.saveNetCfg(cfg)
	}
	modo, _ := cfg["modoSync"].(string)
	if modo == "" {
		modo = "bruto"
	}
	// temChave: local org key presence (best-effort)
	temChave := strings.TrimSpace(s.AppCfg.Server.Chave) != ""
	writeJSON(w, 200, map[string]any{"ok": true, "modo": modo, "temChave": temChave})
}
