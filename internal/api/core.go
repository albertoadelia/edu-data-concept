package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"edudata/internal/version"
)

func (s *Server) registerExtra(mux *http.ServeMux) {
	mux.HandleFunc("/api/pac/selar", s.handlePacSelar)
	mux.HandleFunc("/api/pac/abrir", s.handlePacAbrir)
	mux.HandleFunc("/api/seg/chave", s.handleSegChave)
	mux.HandleFunc("/api/seg/impressao", s.handleSegImpressao)
	mux.HandleFunc("/api/cfg/computador", s.handleCfgComputador)
	mux.HandleFunc("/api/net/sync", s.handleNetSync)
	mux.HandleFunc("/api/net/servidor", s.handleNetServidor)
	mux.HandleFunc("/api/net/modo", s.handleNetModo)
	mux.HandleFunc("/api/rel/pdf", s.handleRelPdf)
	mux.HandleFunc("/api/rel/docx", s.handleRelDocx)
	mux.HandleFunc("/api/rel/docx-upload", s.handleRelDocxUpload)
	mux.HandleFunc("/api/xlsx/graficos", s.handleXlsxGraficos)
	mux.HandleFunc("/api/geo/shp", s.handleGeoShpUpload)
	mux.HandleFunc("/api/geo/shp-bytes", s.handleGeoShpBytes)
	mux.HandleFunc("/api/mdb/open", s.handleMdbOpen)
	mux.HandleFunc("/api/mdb/rows", s.handleMdbRows)
	mux.HandleFunc("/api/mdb/all", s.handleMdbAll)
	mux.HandleFunc("/api/mdb/convert", s.handleMdbConvert)
	mux.HandleFunc("/api/mdb/convert-upload", s.handleMdbConvertUpload)
	mux.HandleFunc("/api/mdb/import-access", s.handleImportAccess)
	mux.HandleFunc("/api/access/export", s.handleAccessExport)
	mux.HandleFunc("/api/access/export-upload", s.handleAccessExportUpload)
	mux.HandleFunc("/api/access/csv", s.handleAccessCsv)
	mux.HandleFunc("/api/sug/enviar", s.handleSugEnviar)
	mux.HandleFunc("/api/sug/gerir", s.handleSugGerir)
	mux.HandleFunc("/api/imp/diario", s.handleImpDiario)
	mux.HandleFunc("/api/janela", s.handleJanela)
	mux.HandleFunc("/api/dados/op", s.handleDadosOp)
	mux.HandleFunc("/api/dados/importar-upload", s.handleDadosImportarUpload)
	mux.HandleFunc("/api/drive/op", s.handleDriveOp)
	mux.HandleFunc("/api/app/config", s.handleAppConfig)
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	nome, _ := os.Hostname()
	writeJSON(w, 200, map[string]any{
		"nome": nome, "so": runtime.GOOS, "versao": version.Number, "pasta": s.Store.Dir, "go": true,
		"modo": s.Mode,
	})
}

func (s *Server) handleLoad(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Colecao string `json:"colecao"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, 400, map[string]any{"erro": "pedido inválido"})
		return
	}
	m, err := s.Store.Load(req.Colecao)
	if err != nil {
		writeJSON(w, 500, map[string]any{"erro": err.Error()})
		return
	}
	writeJSON(w, 200, m)
}

func (s *Server) handleSave(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Colecao string         `json:"colecao"`
		Dados   map[string]any `json:"dados"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, 400, map[string]any{"erro": "pedido inválido"})
		return
	}
	if req.Dados == nil {
		req.Dados = map[string]any{}
	}
	if err := s.Store.Save(req.Colecao, req.Dados); err != nil {
		writeJSON(w, 500, map[string]any{"ok": false, "erro": err.Error()})
		return
	}
	resp := map[string]any{"ok": true}
	for k, v := range s.registarGravacaoWeb(req.Colecao, "", req.Dados) {
		resp[k] = v
	}
	writeJSON(w, 200, resp)
}

func (s *Server) handleSavePart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Colecao string         `json:"colecao"`
		Chave   string         `json:"chave"`
		Dados   map[string]any `json:"dados"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "erro": "pedido inválido"})
		return
	}
	if req.Dados == nil {
		req.Dados = map[string]any{}
	}
	if err := s.Store.SavePart(req.Colecao, req.Chave, req.Dados); err != nil {
		writeJSON(w, 500, map[string]any{"ok": false, "erro": err.Error()})
		return
	}
	resp := map[string]any{"ok": true}
	for k, v := range s.registarGravacaoWeb(req.Colecao, req.Chave, req.Dados) {
		resp[k] = v
	}
	writeJSON(w, 200, resp)
}

func (s *Server) handleFimMigracao(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Colecao string `json:"colecao"`
	}
	_ = readJSON(r, &req)
	if err := s.Store.FimMigracao(req.Colecao); err != nil {
		writeJSON(w, 500, map[string]any{"ok": false, "erro": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleFileSave(w http.ResponseWriter, r *http.Request) {
	// browser download is handled on frontend; this endpoint accepts base64 and writes to temp/returns path
	var req struct {
		Nome  string `json:"nome"`
		Dados string `json:"dados"` // base64
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "erro": "pedido inválido"})
		return
	}
	b, err := base64.StdEncoding.DecodeString(req.Dados)
	if err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "erro": "dados inválidos"})
		return
	}
	name := sanitizeName(req.Nome)
	p := filepath.Join(os.TempDir(), name)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		writeJSON(w, 500, map[string]any{"ok": false, "erro": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "caminho": p, "nome": name})
}

func (s *Server) handleFileOpen(w http.ResponseWriter, r *http.Request) {
	// upload-style base64 open used by shim when needed
	var req struct {
		Nome  string `json:"nome"`
		Dados string `json:"dados"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "erro": "pedido inválido"})
		return
	}
	b, err := base64.StdEncoding.DecodeString(req.Dados)
	if err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "erro": "dados inválidos"})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "nome": req.Nome, "dados": base64.StdEncoding.EncodeToString(b), "tamanho": len(b)})
}

func (s *Server) handleCopiasListar(w http.ResponseWriter, r *http.Request) {
	items := s.Store.ListBackups()
	writeJSON(w, 200, map[string]any{"ok": true, "copias": items})
}
func (s *Server) handleCopiasRestaurar(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Nome string `json:"nome"`
	}
	_ = readJSON(r, &req)
	m, err := s.Store.ReadBackup(req.Nome)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
		return
	}
	cols, _ := m["educstat"].(map[string]any)
	if cols == nil {
		cols = m
	}
	for k, v := range cols {
		if vm, ok := v.(map[string]any); ok {
			_ = s.Store.Save(k, vm)
		}
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
func (s *Server) handleCopiasApagar(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Nome string `json:"nome"`
	}
	_ = readJSON(r, &req)
	name := sanitizeName(req.Nome)
	p := filepath.Join(s.Store.Dir, "Copias", name)
	if err := os.Remove(p); err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleCopiasLer devolve o conteúdo bruto de uma cópia automática, para o
// ecrã de restauro o poder analisar/importar como ficheiro.
func (s *Server) handleCopiasLer(w http.ResponseWriter, r *http.Request) {
	nome := r.URL.Query().Get("nome")
	if !regexp.MustCompile(`^EducStat_copia_[\d_-]+\.json$`).MatchString(nome) {
		http.Error(w, "nome inválido", http.StatusBadRequest)
		return
	}
	b, err := os.ReadFile(filepath.Join(s.Store.Dir, "Copias", nome))
	if err != nil {
		http.Error(w, "cópia não encontrada", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(b)
}

// handleDiagRegistar guarda uma linha de diagnóstico (best-effort, limitada).
func (s *Server) handleDiagRegistar(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Ctx string `json:"ctx"`
		Msg string `json:"msg"`
		Sev any    `json:"sev"`
	}
	_ = readJSON(r, &req)
	line, _ := json.Marshal(map[string]any{
		"em": time.Now().Format(time.RFC3339), "ctx": req.Ctx, "msg": req.Msg, "sev": req.Sev,
	})
	_ = os.MkdirAll(s.Store.Dir, 0o755)
	p := filepath.Join(s.Store.Dir, "diagnostico-registo.log")
	if st, err := os.Stat(p); err == nil && st.Size() > 2<<20 {
		_ = os.Remove(p)
	}
	if f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		_, _ = f.Write(append(line, '\n'))
		_ = f.Close()
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
func (s *Server) handleCopiaAuto(w http.ResponseWriter, r *http.Request) {
	cols := map[string]any{}
	for _, c := range []string{"fichas", "resumo", "escolas", "alfa", "centros", "utilizadores", "config", "registo", "mensagens", "populacao", "conflitos"} {
		m, err := s.Store.Load(c)
		if err == nil {
			cols[c] = m
		}
	}
	b, _ := json.MarshalIndent(map[string]any{"educstat": cols, "quando": time.Now().Format(time.RFC3339)}, "", "  ")
	name, err := s.Store.SaveBackup(string(b))
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "nome": name})
}

func (s *Server) handleDiagLer(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"ok": true, "pasta": s.Store.Dir, "existe": true, "hora": time.Now().Format(time.RFC3339)})
}
func (s *Server) handleDiagAbrirPasta(w http.ResponseWriter, r *http.Request) {
	_ = os.MkdirAll(s.Store.Dir, 0o755)
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer.exe", s.Store.Dir)
	case "darwin":
		cmd = exec.Command("open", s.Store.Dir)
	default:
		cmd = exec.Command("xdg-open", s.Store.Dir)
	}
	_ = cmd.Start()
	writeJSON(w, 200, map[string]any{"ok": true, "pasta": s.Store.Dir})
}

func (s *Server) handleRelDocxUpload(w http.ResponseWriter, r *http.Request) {
	// simple bridge: accept modelo bytes + data json, call node helper docx
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "erro": "ficheiro inválido"})
		return
	}
	f, hdr, err := r.FormFile("modelo")
	if err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "erro": "modelo em falta"})
		return
	}
	defer f.Close()
	mb, _ := ioReadAllLimit(f, 40<<20)
	var data any
	_ = json.Unmarshal([]byte(r.FormValue("data")), &data)
	out, err := s.runNode("docx", map[string]any{"modeloNome": hdr.Filename, "modeloB64": base64.StdEncoding.EncodeToString(mb), "data": data})
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
		return
	}
	var res map[string]any
	_ = json.Unmarshal(out, &res)
	writeJSON(w, 200, res)
}

func (s *Server) handleImportAccess(w http.ResponseWriter, r *http.Request) {
	// used by frontend for access import in some paths; accept payload and return unsupported guidance for now.
	writeJSON(w, 200, map[string]any{"ok": false, "erro": "Importação Access directa por este endpoint não está disponível; use o importador Access (upload .mdb/.accdb -> JSON) no ecrã de importação."})
}

func ioReadAllLimit(r interface{ Read([]byte) (int, error) }, n int64) ([]byte, error) {
	buf := make([]byte, 0, 1024*64)
	tmp := make([]byte, 32*1024)
	var total int64
	for {
		nr, err := r.Read(tmp)
		if nr > 0 {
			total += int64(nr)
			if total > n {
				return nil, fmt.Errorf("ficheiro demasiado grande")
			}
			buf = append(buf, tmp[:nr]...)
		}
		if err != nil {
			if err.Error() == "EOF" {
				break
			}
			// io.EOF check without importing io in this snippet style
			break
		}
	}
	return buf, nil
}

func sanitizeName(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune("<>:\"/\\|?*", r) {
			return '_'
		}
		return r
	}, name)
	name = strings.Trim(name, ". ")
	if name == "" {
		name = "ficheiro"
	}
	return name
}
func (s *Server) handleAppConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		urlS, key, tab := s.serverCfg()
		writeJSON(w, 200, map[string]any{
			"ok":      true,
			"dataDir": s.Store.Dir,
			"window":  s.AppCfg.Window,
			"server":  map[string]any{"url": urlS, "chave": key, "tabela": tab},
			"modo":    "go",
		})
		return
	}
	var req struct {
		DataDir string         `json:"dataDir"`
		Server  map[string]any `json:"server"`
	}
	_ = readJSON(r, &req)
	if strings.TrimSpace(req.DataDir) != "" {
		s.AppCfg.DataDir = strings.TrimSpace(req.DataDir)
		_ = os.MkdirAll(s.AppCfg.DataDir, 0o755)
		s.Store.Dir = s.AppCfg.DataDir
	}
	if req.Server != nil {
		cfg := s.loadNetCfg()
		if cfg == nil {
			cfg = map[string]any{}
		}
		cur, _ := cfg["servidor"].(map[string]any)
		if cur == nil {
			cur = map[string]any{}
		}
		for k, v := range req.Server {
			cur[k] = v
		}
		cfg["servidor"] = cur
		s.saveNetCfg(cfg)
		// also mirror into app config defaults for convenience
		if v, ok := req.Server["url"].(string); ok && strings.TrimSpace(v) != "" {
			s.AppCfg.Server.URL = strings.TrimSpace(v)
		}
		if v, ok := req.Server["chave"].(string); ok && strings.TrimSpace(v) != "" {
			s.AppCfg.Server.Chave = strings.TrimSpace(v)
		}
		if v, ok := req.Server["tabela"].(string); ok && strings.TrimSpace(v) != "" {
			s.AppCfg.Server.Tabela = strings.TrimSpace(v)
		}
	}
	_ = s.AppCfg.Save()
	urlS, key, tab := s.serverCfg()
	writeJSON(w, 200, map[string]any{"ok": true, "dataDir": s.Store.Dir, "window": s.AppCfg.Window, "server": map[string]any{"url": urlS, "chave": key, "tabela": tab}})
}
