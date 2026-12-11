package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"edudata/internal/config"
	"edudata/internal/store"
)

func testMux(t *testing.T) *http.ServeMux {
	t.Helper()
	dir := t.TempDir()
	mux := http.NewServeMux()
	Register(mux, store.New(dir), config.Config{DataDir: dir, Server: config.DefaultServer()})
	return mux
}

func postJSON(t *testing.T, mux *http.ServeMux, path string, body any) (int, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// O ecrã de entrada com um email chama /api/auth/servidor. Antes de a rota
// existir, o mux do Go devolvia "404 page not found" e o login falhava.
func TestAuthServidorRouteExists(t *testing.T) {
	mux := testMux(t)
	code, out := postJSON(t, mux, "/api/auth/servidor", map[string]any{"email": "sem-arroba", "senha": "x"})
	if code == http.StatusNotFound {
		t.Fatalf("rota /api/auth/servidor não registada (404): %v", out)
	}
	if code != http.StatusOK {
		t.Fatalf("esperava 200, obtive %d", code)
	}
	if ok, _ := out["ok"].(bool); ok {
		t.Fatalf("não devia aceitar credenciais inválidas: %v", out)
	}
	if _, has := out["erro"]; !has {
		t.Fatalf("resposta sem campo erro: %v", out)
	}
}

func TestNetServidorDefaultsToSupabase(t *testing.T) {
	mux := testMux(t)
	code, out := postJSON(t, mux, "/api/net/servidor", map[string]any{"op": "estado"})
	if code != http.StatusOK {
		t.Fatalf("esperava 200, obtive %d", code)
	}
	if out["tipo"] != "supabase" {
		t.Fatalf("sem configuração o backend deve ser supabase, obtive %v", out["tipo"])
	}
	if out["url"] != defaultSupabaseURL {
		t.Fatalf("url por omissão inesperada: %v", out["url"])
	}
}

func TestNetSyncSemSessaoNaoDaI404(t *testing.T) {
	mux := testMux(t)
	code, out := postJSON(t, mux, "/api/net/sync", map[string]any{"op": "quem"})
	if code != http.StatusOK {
		t.Fatalf("esperava 200, obtive %d", code)
	}
	if ok, _ := out["ok"].(bool); ok {
		t.Fatalf("sem sessão não devia ter sucesso: %v", out)
	}
	if sessao, _ := out["sessao"].(bool); !sessao {
		t.Fatalf("devia assinalar sessao=true: %v", out)
	}
}
