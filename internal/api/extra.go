package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"edudata/internal/edupkg"
)

type extraState struct {
	mu        sync.Mutex
	chaveOrg  string // passphrase
	modoEnvio string // "bruto" or "cifrado"
	servidor  map[string]any
	sessao    map[string]any // supabase session
}

var stExtra = &extraState{modoEnvio: "bruto"}

func (s *Server) cfgFile() string {
	return filepath.Join(filepath.Dir(s.Store.Dir), "config-go.json")
}

func (s *Server) loadExtra() {
	stExtra.mu.Lock()
	defer stExtra.mu.Unlock()
	b, err := os.ReadFile(s.cfgFile())
	if err != nil {
		return
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return
	}
	if v, _ := m["chaveOrg"].(string); v != "" {
		stExtra.chaveOrg = v
	}
	if v, _ := m["modoEnvio"].(string); v != "" {
		stExtra.modoEnvio = v
	}
	if v, ok := m["servidor"].(map[string]any); ok {
		stExtra.servidor = v
	}
	if v, ok := m["sessao"].(map[string]any); ok {
		stExtra.sessao = v
	}
}
func (s *Server) saveExtra() {
	stExtra.mu.Lock()
	m := map[string]any{"chaveOrg": stExtra.chaveOrg, "modoEnvio": stExtra.modoEnvio, "servidor": stExtra.servidor, "sessao": stExtra.sessao}
	stExtra.mu.Unlock()
	b, _ := json.MarshalIndent(m, "", "  ")
	_ = os.MkdirAll(filepath.Dir(s.cfgFile()), 0o755)
	_ = os.WriteFile(s.cfgFile(), b, 0o644)
}

func (s *Server) chaveOrgBytes() []byte {
	s.loadExtra()
	stExtra.mu.Lock()
	p := stExtra.chaveOrg
	stExtra.mu.Unlock()
	if strings.TrimSpace(p) == "" {
		return nil
	}
	return edupkg.KeyFromPassphrase(p)
}
func (s *Server) impressaoChave() string {
	s.loadExtra()
	stExtra.mu.Lock()
	p := stExtra.chaveOrg
	stExtra.mu.Unlock()
	if strings.TrimSpace(p) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(p))
	return hex.EncodeToString(sum[:])[:8]
}

func (s *Server) handlePacSelar(w http.ResponseWriter, r *http.Request) {
	var obj any
	if err := readJSON(r, &obj); err != nil {
		writeJSON(w, 400, map[string]any{"erro": "pedido inválido"})
		return
	}
	key := s.chaveOrgBytes()
	var b []byte
	var err error
	if key != nil {
		b, err = edupkg.Seal(obj, key)
	} else {
		b, err = edupkg.SealLegacy(obj)
	}
	if err != nil {
		writeJSON(w, 500, map[string]any{"erro": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
	_, _ = w.Write(b)
}

func (s *Server) handlePacAbrir(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(io.LimitReader(r.Body, 200<<20))
	if err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "erro": "falha ao ler"})
		return
	}
	key := s.chaveOrgBytes()
	v, err := edupkg.Open(b, key)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "Pacote inválido, alterado ou de outro sistema (" + err.Error() + ")."})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "dados": v})
}

func (s *Server) handleSegChave(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Op    string `json:"op"`
		Valor string `json:"valor"`
	}
	_ = readJSON(r, &req)
	s.loadExtra()
	switch req.Op {
	case "definir":
		if len(strings.TrimSpace(req.Valor)) < 16 {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": "A chave tem de ter pelo menos 16 caracteres."})
			return
		}
		stExtra.mu.Lock()
		stExtra.chaveOrg = req.Valor
		stExtra.mu.Unlock()
		s.saveExtra()
		writeJSON(w, 200, map[string]any{"ok": true})
	case "gerar":
		b := make([]byte, 18)
		_, _ = rand.Read(b)
		code := base64.RawURLEncoding.EncodeToString(b)
		writeJSON(w, 200, map[string]any{"ok": true, "chave": code})
	case "estado":
		writeJSON(w, 200, map[string]any{"ok": true, "tem": s.chaveOrgBytes() != nil, "impressao": s.impressaoChave()})
	case "limpar":
		stExtra.mu.Lock()
		stExtra.chaveOrg = ""
		stExtra.mu.Unlock()
		s.saveExtra()
		writeJSON(w, 200, map[string]any{"ok": true})
	default:
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "operação desconhecida"})
	}
}
func (s *Server) handleSegImpressao(w http.ResponseWriter, r *http.Request) {
	s.loadExtra()
	writeJSON(w, 200, map[string]any{"impressao": s.impressaoChave(), "tem": s.chaveOrgBytes() != nil})
}

func (s *Server) handleCfgComputador(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Op string         `json:"op"`
		A  map[string]any `json:"a"`
	}
	_ = readJSON(r, &req)
	switch req.Op {
	case "ler":
		writeJSON(w, 200, map[string]any{"pastaDados": s.Store.Dir})
	case "definirPasta":
		p, _ := req.A["pasta"].(string)
		if strings.TrimSpace(p) == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": "Pasta inválida."})
			return
		}
		if err := os.MkdirAll(p, 0o755); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
			return
		}
		s.Store.Dir = p
		s.AppCfg.DataDir = p
	_ = s.AppCfg.Save()
		writeJSON(w, 200, map[string]any{"ok": true, "pasta": p})
	default:
		writeJSON(w, 200, map[string]any{"ok": true, "pastaDados": s.Store.Dir})
	}
}
