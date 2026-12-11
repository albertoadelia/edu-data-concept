package api

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"edudata/internal/config"
	"edudata/internal/store"
)

type Server struct {
	Store  *store.Store
	AppCfg config.Config
	GoDir  string
	// Mode: "desktop" ou "web". No modo web as gravações passam pela fila do
	// Google Drive (write-through) antes de serem confirmadas ao utilizador.
	Mode string

	bootstrapMu sync.Mutex
	driveMu     sync.Mutex
	filaMu      sync.Mutex
	syncMu      sync.Mutex

	// Cache do resumo de dados enviado ao assistente (evita reler a store a
	// cada mensagem). Ver internal/api/ia.go.
	iaCtxMu    sync.Mutex
	iaCtxCache string
	iaCtxEm    time.Time
}

func New(st *store.Store, cfg config.Config) *Server {
	mode := cfg.Mode
	if mode == "" {
		mode = "desktop"
	}
	return &Server{Store: st, AppCfg: cfg, Mode: mode}
}

func Register(mux *http.ServeMux, st *store.Store, cfg config.Config) {
	s := New(st, cfg)
	servidorDados = s
	mux.HandleFunc("/api/info", s.handleInfo)
	mux.HandleFunc("/api/db/load", s.handleLoad)
	mux.HandleFunc("/api/db/save", s.handleSave)
	mux.HandleFunc("/api/db/save-part", s.handleSavePart)
	mux.HandleFunc("/api/db/fim-migracao", s.handleFimMigracao)
	mux.HandleFunc("/api/file/save", s.handleFileSave)
	mux.HandleFunc("/api/file/open", s.handleFileOpen)
	mux.HandleFunc("/api/copias/listar", s.handleCopiasListar)
	mux.HandleFunc("/api/copias/restaurar", s.handleCopiasRestaurar)
	mux.HandleFunc("/api/copias/apagar", s.handleCopiasApagar)
	mux.HandleFunc("/api/copias/ler", s.handleCopiasLer)
	mux.HandleFunc("/api/copia-auto", s.handleCopiaAuto)

	mux.HandleFunc("/api/diag/ler", s.handleDiagLer)
	mux.HandleFunc("/api/diag/registar", s.handleDiagRegistar)
	mux.HandleFunc("/api/diag/abrir-pasta", s.handleDiagAbrirPasta)

	mux.HandleFunc("/api/auth/hash", s.handleAuthHash)
	mux.HandleFunc("/api/auth/entrar", s.handleAuthEntrar)
	mux.HandleFunc("/api/auth/visitante", s.handleAuthVisitante)
	mux.HandleFunc("/api/auth/sair", s.handleAuthSair)
	mux.HandleFunc("/api/auth/activar", s.handleAuthActivar)
	mux.HandleFunc("/api/auth/mudar-senha", s.handleAuthMudarSenha)
	mux.HandleFunc("/api/auth/recuperacao", s.handleAuthRecuperacao)
	mux.HandleFunc("/api/auth/servidor", s.handleAuthServidor)

	mux.HandleFunc("/api/ia/op", s.handleIAOp)

	// More handlers (stubs / partial ports) added incrementally.
	s.registerExtra(mux)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func readJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(r.Body)
	return dec.Decode(dst)
}
