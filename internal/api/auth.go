package api

import (
	"crypto/rand"
		"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/scrypt"
)

var userIDRe = regexp.MustCompile(`^[a-z0-9._-]{2,30}$`)

type sess struct {
	Perfil        int
	Utilizador    string
	Dist          int
	Raiz          bool
	Desde         string
	EmergenciaAte time.Time
}

func (s *Server) getSess(r *http.Request) *sess { return &sess{} } // stateless in this simple port

func (s *Server) loadUsers() map[string]map[string]any {
	m, err := s.Store.Load("utilizadores")
	if err != nil || m == nil {
		return map[string]map[string]any{}
	}
	out := map[string]map[string]any{}
	for k, v := range m {
		if strings.HasPrefix(k, "__") {
			continue
		}
		if mm, ok := v.(map[string]any); ok {
			out[k] = mm
		}
	}
	return out
}
func (s *Server) saveUsers(m map[string]map[string]any) error {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	return s.Store.Save("utilizadores", out)
}

func (s *Server) handleAuthHash(w http.ResponseWriter, r *http.Request) {
	var req struct{ Senha, Sal string }
	_ = readJSON(r, &req)
	sal := req.Sal
	if sal == "" {
		sal = randHex(16)
	}
	dk, err := scrypt.Key([]byte(req.Senha), []byte(sal), 16384, 8, 1, 32)
	if err != nil {
		writeJSON(w, 500, map[string]any{"erro": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"sal": sal, "hash": hex.EncodeToString(dk)})
}

func (s *Server) handleAuthEntrar(w http.ResponseWriter, r *http.Request) {
	var req struct{ Utilizador, Senha string }
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, 400, map[string]any{"erro": "pedido invÃ¡lido"})
		return
	}
	id := strings.ToLower(strings.TrimSpace(req.Utilizador))
	senha := req.Senha
	if !userIDRe.MatchString(id) || len(senha) > 200 {
		writeJSON(w, 200, map[string]any{"erro": "Utilizador ou palavra-passe errados."})
		return
	}
	users := s.loadUsers()
	u, ok := users[id]
	if !ok {
		writeJSON(w, 200, map[string]any{"erro": "Utilizador ou palavra-passe errados, ou utilizador desactivado."})
		return
	}
	if !truthy(u["activo"]) || truthy(u["apagado"]) || truthy(u["pendente"]) {
		writeJSON(w, 200, map[string]any{"erro": "Utilizador ou palavra-passe errados, ou utilizador desactivado."})
		return
	}
	sal, _ := u["sal"].(string)
	hash, _ := u["hash"].(string)
	if sal == "" || hash == "" {
		writeJSON(w, 200, map[string]any{"erro": "Utilizador ou palavra-passe errados, ou utilizador desactivado."})
		return
	}
	dk, err := scrypt.Key([]byte(senha), []byte(sal), 16384, 8, 1, 32)
	if err != nil {
		writeJSON(w, 200, map[string]any{"erro": "Utilizador ou palavra-passe errados."})
		return
	}
	want, _ := hex.DecodeString(pad64(hash))
	if len(want) != 32 || subtle.ConstantTimeCompare(dk, want) != 1 {
		writeJSON(w, 200, map[string]any{"erro": "Utilizador ou palavra-passe errados, ou utilizador desactivado."})
		return
	}
	pub := map[string]any{}
	for k, v := range u {
		if k != "hash" && k != "sal" {
			pub[k] = v
		}
	}
	pub["utilizador"] = id
	writeJSON(w, 200, map[string]any{"ok": true, "utilizador": pub, "perfil": toInt(u["perfil"]), "dist": toInt(u["dist"]), "raiz": truthy(u["raiz"])})
}

func (s *Server) handleAuthVisitante(w http.ResponseWriter, r *http.Request) {
	cfg, _ := s.Store.Load("config")
	if ac, ok := cfg["acesso"].(map[string]any); ok {
		if v, exists := ac["visitante"]; exists && v == false {
			writeJSON(w, 200, map[string]any{"erro": "A entrada de visitantes estÃ¡ desligada."})
			return
		}
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleAuthSair(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleAuthMudarSenha(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Nova string `json:"nova"`
	}
	_ = readJSON(r, &req)
	n := req.Nova
	if len(n) < 8 || len(n) > 200 {
		writeJSON(w, 200, map[string]any{"erro": "Palavra-passe invÃ¡lida."})
		return
	}
	sal := randHex(16)
	dk, err := scrypt.Key([]byte(n), []byte(sal), 16384, 8, 1, 32)
	if err != nil {
		writeJSON(w, 200, map[string]any{"erro": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"sal": sal, "hash": hex.EncodeToString(dk)})
}

func (s *Server) handleAuthRecuperacao(w http.ResponseWriter, r *http.Request) {
	// Minimal stub: report not configured / not supported in Go web mode yet.
	var req struct {
		Op string `json:"op"`
	}
	_ = readJSON(r, &req)
	if req.Op == "estado" {
		writeJSON(w, 200, map[string]any{"configurada": false, "usada": false})
		return
	}
	writeJSON(w, 200, map[string]any{"erro": "RecuperaÃ§Ã£o nÃ£o disponÃ­vel nesta versÃ£o Go (use a versÃ£o desktop)."})
}

func (s *Server) handleAuthActivar(w http.ResponseWriter, r *http.Request) {
	var req struct{ Utilizador, Senha string }
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, 400, map[string]any{"erro": "pedido invÃ¡lido"})
		return
	}
	id := strings.ToLower(strings.TrimSpace(req.Utilizador))
	senha := req.Senha
	if !userIDRe.MatchString(id) || len(senha) < 8 {
		writeJSON(w, 200, map[string]any{"erro": "Dados invÃ¡lidos."})
		return
	}
	users := s.loadUsers()
	u, ok := users[id]
	if !ok {
		writeJSON(w, 200, map[string]any{"erro": "Conta nÃ£o encontrada."})
		return
	}
	// allow activation if pending or no hash yet
	sal := randHex(16)
	dk, err := scrypt.Key([]byte(senha), []byte(sal), 16384, 8, 1, 32)
	if err != nil {
		writeJSON(w, 200, map[string]any{"erro": err.Error()})
		return
	}
	u["sal"] = sal
	u["hash"] = hex.EncodeToString(dk)
	u["activo"] = true
	u["pendente"] = false
	u["mudar"] = false
	u["senhaEm"] = time.Now().Format(time.RFC3339)
	users[id] = u
	if err := s.saveUsers(users); err != nil {
		writeJSON(w, 200, map[string]any{"erro": err.Error()})
		return
	}
	pub := map[string]any{}
	for k, v := range u {
		if k != "hash" && k != "sal" {
			pub[k] = v
		}
	}
	pub["utilizador"] = id
	writeJSON(w, 200, map[string]any{"ok": true, "utilizador": pub})
}

func randHex(n int) string { b := make([]byte, n); _, _ = rand.Read(b); return hex.EncodeToString(b) }
func truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x != "" && x != "false" && x != "0"
	default:
		return v != nil
	}
}
func toInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case int64:
		return int(x)
	case json.Number:
		n, _ := x.Int64()
		return int(n)
	default:
		return 0
	}
}
func pad64(s string) string {
	if len(s) >= 64 {
		return s[:64]
	}
	return s + strings.Repeat("0", 64-len(s))
}

func (s *Server) verifyPassword(senha, sal, hash string) bool {
	want, err := hex.DecodeString(strings.TrimSpace(hash))
	if err != nil || len(want) == 0 {
		return false
	}
	if sal == "" {
		return subtle.ConstantTimeCompare([]byte(hash), []byte(senha)) == 1
	}
	dk, err := scrypt.Key([]byte(senha), []byte(sal), 16384, 8, 1, 32)
	if err != nil {
		return false
	}
	if len(want) != 32 || subtle.ConstantTimeCompare(dk, want) != 1 {
		return false
	}
	return true
}

