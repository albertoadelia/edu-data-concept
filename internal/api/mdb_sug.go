package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type mdbState struct {
	mu   sync.Mutex
	path string
	name string
}

var mdbSt mdbState

func (s *Server) handleMdbOpen(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(320 << 20); err != nil {
		writeJSON(w, 200, map[string]any{"erro": "ficheiro inválido"})
		return
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, 200, map[string]any{"erro": "ficheiro em falta"})
		return
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 300<<20))
	if err != nil {
		writeJSON(w, 200, map[string]any{"erro": "falha ao ler"})
		return
	}
	p := filepath.Join(os.TempDir(), "edudata_mdb_"+sanitizeName(hdr.Filename))
	if err := os.WriteFile(p, b, 0o644); err != nil {
		writeJSON(w, 200, map[string]any{"erro": err.Error()})
		return
	}
	out, err := s.runNode("mdb-list", map[string]any{"input": p})
	if err != nil {
		writeJSON(w, 200, map[string]any{"erro": err.Error()})
		return
	}
	var res map[string]any
	if json.Unmarshal(out, &res) != nil {
		writeJSON(w, 200, map[string]any{"erro": "resposta inválida"})
		return
	}
	mdbSt.mu.Lock()
	mdbSt.path = p
	mdbSt.name = hdr.Filename
	mdbSt.mu.Unlock()
	res["nome"] = hdr.Filename
	writeJSON(w, 200, res)
}

func (s *Server) mdbPath() string { mdbSt.mu.Lock(); defer mdbSt.mu.Unlock(); return mdbSt.path }

func (s *Server) handleMdbRows(w http.ResponseWriter, r *http.Request) {
	var req struct {
		T string         `json:"t"`
		O map[string]any `json:"o"`
	}
	_ = readJSON(r, &req)
	p := s.mdbPath()
	if p == "" {
		writeJSON(w, 200, map[string]any{"erro": "Nenhuma base aberta."})
		return
	}
	out, err := s.runNode("mdb-rows", map[string]any{"input": p, "tabela": req.T, "opts": req.O})
	if err != nil {
		writeJSON(w, 200, map[string]any{"erro": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	_, _ = w.Write(out)
}

func (s *Server) handleMdbAll(w http.ResponseWriter, r *http.Request) {
	var req struct {
		T string         `json:"t"`
		O map[string]any `json:"o"`
	}
	_ = readJSON(r, &req)
	p := s.mdbPath()
	if p == "" {
		writeJSON(w, 200, nil)
		return
	}
	out, err := s.runNode("mdb-all", map[string]any{"input": p, "tabela": req.T, "opts": req.O})
	if err != nil {
		writeJSON(w, 200, nil)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	_, _ = w.Write(out)
}

func (s *Server) handleMdbConvert(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Opts map[string]any `json:"opts"`
	}
	_ = readJSON(r, &req)
	p := s.mdbPath()
	if p == "" {
		writeJSON(w, 200, nil)
		return
	}
	out, err := s.runNode("mdb-convert", map[string]any{"input": p, "opts": req.Opts})
	if err != nil {
		writeJSON(w, 200, map[string]any{"erro": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	_, _ = w.Write(out)
}

func (s *Server) handleAccessExport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Fichas []any  `json:"fichas"`
		Alfa   []any  `json:"alfa"`
		Mdb    string `json:"mdb"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, 400, map[string]any{"erro": "pedido inv?lido"})
		return
	}
	outDir := filepath.Join(os.TempDir(), fmt.Sprintf("edudata_export_%d", time.Now().UnixNano()))
	out, err := s.runNode("access-export-data", map[string]any{"fichas": req.Fichas, "alfa": req.Alfa, "outDir": outDir})
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
		return
	}
	var res map[string]any
	_ = json.Unmarshal(out, &res)
	if res == nil {
		res = map[string]any{}
	}

	mdb := strings.TrimSpace(req.Mdb)
	if mdb == "" {
		zipPath := outDir + ".zip"
		_ = zipDir(outDir, zipPath)
		if b, err := os.ReadFile(zipPath); err == nil {
			res["zipB64"] = base64.StdEncoding.EncodeToString(b)
			res["zipNome"] = "educstat_access_csv.zip"
		}
		res["ok"] = true
		res["nota"] = "No modo web/Go foi gerado um pacote CSV para importar no Access. Para escrita directa, seleccione a base .mdb/.accdb."
		writeJSON(w, 200, res)
		return
	}
	s.writeAccessMDB(w, mdb, res, outDir, false)
}

func (s *Server) handleAccessExportUpload(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(320 << 20); err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "erro": "ficheiro inv?lido"})
		return
	}
	f, hdr, err := r.FormFile("mdb")
	if err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "erro": "base Access em falta"})
		return
	}
	defer f.Close()
	mdbBytes, err := io.ReadAll(io.LimitReader(f, 300<<20))
	if err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "erro": "falha ao ler base"})
		return
	}
	var fichas, alfa []any
	_ = json.Unmarshal([]byte(r.FormValue("fichas")), &fichas)
	_ = json.Unmarshal([]byte(r.FormValue("alfa")), &alfa)
	outDir := filepath.Join(os.TempDir(), fmt.Sprintf("edudata_export_%d", time.Now().UnixNano()))
	out, err := s.runNode("access-export-data", map[string]any{"fichas": fichas, "alfa": alfa, "outDir": outDir})
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
		return
	}
	var res map[string]any
	_ = json.Unmarshal(out, &res)
	if res == nil {
		res = map[string]any{}
	}
	mdbPath := filepath.Join(outDir, "base_"+sanitizeName(hdr.Filename))
	if err := os.WriteFile(mdbPath, mdbBytes, 0o644); err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
		return
	}
	s.writeAccessMDB(w, mdbPath, res, outDir, true)
}

func (s *Server) writeAccessMDB(w http.ResponseWriter, mdb string, res map[string]any, outDir string, returnFile bool) {
	ps1Path := filepath.Join(s.goappDir(), "tools", "access-export.ps1")
	if _, err := os.Stat(ps1Path); err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "Script PowerShell n?o encontrado: " + ps1Path})
		return
	}
	payloadPath := filepath.Join(outDir, "payload.json")
	payload := map[string]any{"mdb": mdb, "tabelas": res["tabelasData"]}
	pb, _ := json.Marshal(payload)
	if err := os.WriteFile(payloadPath, pb, 0o644); err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
		return
	}
	copia := ""
	if !returnFile {
		copia = mdb + ".copia_" + time.Now().Format("2006-01-02_150405")
		if b, err := os.ReadFile(mdb); err == nil {
			_ = os.WriteFile(copia, b, 0o644)
		}
	}
	psExe := "powershell.exe"
	if p := `C:\Windows\SysWOW64\WindowsPowerShell\v1.0\powershell.exe`; fileExists(p) {
		psExe = p
	}
	cmd := exec.Command(psExe, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", ps1Path, "-json", payloadPath)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	log := strings.TrimSpace(outBuf.String() + "\n" + errBuf.String())
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "Falha ao escrever na base Access: " + err.Error(), "log": log, "copia": copia})
		return
	}
	ok := !strings.Contains(strings.ToUpper(log), "ERRO")
	resp := map[string]any{"ok": ok, "log": log, "copia": copia}
	if returnFile && ok {
		if b, err := os.ReadFile(mdb); err == nil {
			resp["mdbB64"] = base64.StdEncoding.EncodeToString(b)
			resp["mdbNome"] = filepath.Base(mdb)
		}
	}
	writeJSON(w, 200, resp)
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// sugestoesSessao devolve a base PostgREST, a chave, o token e o email conforme o
// backend activo (Supabase enquanto a migração para o Drive não termina, ou Apps Script).
func (s *Server) sugestoesSessao() (base, key, tok, email string) {
	if s.serverTipo() == "supabase" {
		u, k, _ := s.supabaseCfg()
		t, err := s.supaAccess()
		if err != nil {
			return u, k, "", ""
		}
		return u, k, t, s.supaSessEmail()
	}
	u, k, _ := s.serverCfg()
	sess := s.getNetSess()
	if sess == nil {
		return u, k, "", ""
	}
	return u, k, sess.Token, sess.Email
}

func (s *Server) handleSugEnviar(w http.ResponseWriter, r *http.Request) {
	var o map[string]any
	_ = readJSON(r, &o)
	baseURL, key, tok, email := s.sugestoesSessao()
	if tok == "" {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "Sessão do servidor em falta. Entre no servidor.", "sessao": true})
		return
	}
	client := &http.Client{Timeout: 30 * time.Second}
	id := fmt.Sprintf("%d", time.Now().UnixNano())
	// Os anexos vão para o Storage no Electron; aqui guarda-se só a referência
	// (nome e tamanho) para a lista não ficar com base64 dentro da base de dados.
	var anexos []map[string]any
	if arr, ok := o["anexos"].([]any); ok {
		for _, x := range arr {
			m, _ := x.(map[string]any)
			if m == nil {
				continue
			}
			tam := 0
			if d, ok := m["dados"].(string); ok {
				tam = len(d) * 3 / 4
			}
			anexos = append(anexos, map[string]any{"nome": m["nome"], "tam": tam})
		}
	}
	linha := map[string]any{"id": id, "categoria": o["categoria"], "texto": fmt.Sprint(o["texto"]), "nome": o["nome"], "email": o["email"], "versao": o["versao"], "so": o["so"], "ecra": o["ecra"], "dist": o["dist"], "autor": email, "em": time.Now().Format(time.RFC3339)}
	if len(anexos) > 0 {
		linha["anexos"] = anexos
	}
	body, _ := json.Marshal(linha)
	hr, _ := http.NewRequest("POST", baseURL+"/rest/v1/educstat_sugestoes", bytes.NewReader(body))
	hr.Header.Set("apikey", key)
	hr.Header.Set("Authorization", "Bearer "+tok)
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Prefer", "return=minimal")
	resp, err := client.Do(hr)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": supaRedeErr(err).Error()})
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		rb, _ := io.ReadAll(resp.Body)
		writeJSON(w, 200, map[string]any{"ok": false, "erro": string(rb)})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleSugGerir(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Op string         `json:"op"`
		A  map[string]any `json:"a"`
	}
	_ = readJSON(r, &req)
	baseURL, key, tok, _ := s.sugestoesSessao()
	if tok == "" {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "Sessão do servidor em falta."})
		return
	}
	client := &http.Client{Timeout: 30 * time.Second}
	id := ""
	if req.A != nil {
		id = asString(req.A["id"])
	}
	do := func(method, path string, body any) {
		var rd io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rd = bytes.NewReader(raw)
		}
		hr, _ := http.NewRequest(method, baseURL+path, rd)
		hr.Header.Set("apikey", key)
		hr.Header.Set("Authorization", "Bearer "+tok)
		if body != nil {
			hr.Header.Set("Content-Type", "application/json")
		}
		hr.Header.Set("Prefer", "return=minimal")
		resp, err := client.Do(hr)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": supaRedeErr(err).Error()})
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			rb, _ := io.ReadAll(resp.Body)
			writeJSON(w, 200, map[string]any{"ok": false, "erro": string(rb)})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
	}
	switch req.Op {
	case "listar":
		hr, _ := http.NewRequest("GET", baseURL+"/rest/v1/educstat_sugestoes?select=*&order=em.desc&limit=200", nil)
		hr.Header.Set("apikey", key)
		hr.Header.Set("Authorization", "Bearer "+tok)
		resp, err := client.Do(hr)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": supaRedeErr(err).Error()})
			return
		}
		defer resp.Body.Close()
		rb, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 300 {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": string(rb)})
			return
		}
		var arr []any
		_ = json.Unmarshal(rb, &arr)
		writeJSON(w, 200, map[string]any{"ok": true, "lista": arr})
	case "responder":
		body := map[string]any{}
		if req.A != nil {
			body["estado"] = req.A["estado"]
			body["resposta"] = req.A["resposta"]
		}
		do("PATCH", "/rest/v1/educstat_sugestoes?id=eq."+url.QueryEscape(id), body)
	case "apagar":
		do("DELETE", "/rest/v1/educstat_sugestoes?id=eq."+url.QueryEscape(id), nil)
	case "anexo":
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "Os anexos só podem ser abertos na versão desktop."})
	default:
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "operação desconhecida"})
	}
}
