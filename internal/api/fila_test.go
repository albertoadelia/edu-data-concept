package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"edudata/internal/config"
	"edudata/internal/store"
)

func servidorAppsScriptTeste(t *testing.T, falhar bool, recebidos *[]map[string]any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Op      string           `json:"op"`
			Colecao string           `json:"colecao"`
			Arg     []map[string]any `json:"arg"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if falhar {
			_, _ = w.Write([]byte(`{"ok":false,"erro":"servidor em baixo"}`))
			return
		}
		if req.Op == "push" && recebidos != nil {
			*recebidos = append(*recebidos, req.Arg...)
		}
		_, _ = w.Write([]byte(`{"ok":true,"n":` + itoa(len(req.Arg)) + `}`))
	}))
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func configurarAppsScript(t *testing.T, s *Server, url string) {
	t.Helper()
	cfg := s.loadNetCfg()
	cfg["servidor"] = map[string]any{"tipo": "apps_script", "url": url, "chave": "k", "tabela": "docs"}
	s.saveNetCfg(cfg)
}

func TestDesktopNaoEnfileira(t *testing.T) {
	s := New(store.New(t.TempDir()), config.Config{Mode: "desktop"})
	r := s.registarGravacaoWeb("escolas", "", map[string]any{})
	if r["gravado"] != "local" || r["pendente"] == true {
		t.Fatalf("desktop não devia enfileirar: %v", r)
	}
	if n := s.filaContagem(); n != 0 {
		t.Fatalf("fila devia estar vazia, tem %d", n)
	}
}

func TestWebSemServidorFicaPendente(t *testing.T) {
	s := New(store.New(t.TempDir()), config.Config{Mode: "web"})
	_ = s.Store.Save("escolas", map[string]any{"1": map[string]any{"nome": "A"}})
	r := s.registarGravacaoWeb("escolas", "", nil)
	if r["gravado"] != "local" || r["pendente"] != true {
		t.Fatalf("devia ficar pendente: %v", r)
	}
	if s.filaContagem() != 1 {
		t.Fatalf("fila devia ter 1, tem %d", s.filaContagem())
	}
	if aviso := asString(r["aviso"]); aviso == "" {
		t.Fatal("devia explicar o motivo ao utilizador")
	}
}

func TestWebComServidorConfirmaNoDrive(t *testing.T) {
	var recebidos []map[string]any
	srv := servidorAppsScriptTeste(t, false, &recebidos)
	defer srv.Close()
	s := New(store.New(t.TempDir()), config.Config{Mode: "web"})
	configurarAppsScript(t, s, srv.URL)
	_ = s.Store.Save("escolas", map[string]any{"1": map[string]any{"nome": "A"}})
	r := s.registarGravacaoWeb("escolas", "", nil)
	if r["gravado"] != "drive" || r["pendente"] == true {
		t.Fatalf("devia confirmar no Drive: %v", r)
	}
	if len(recebidos) != 1 || asString(recebidos[0]["id"]) != "1" {
		t.Fatalf("linhas enviadas inesperadas: %v", recebidos)
	}
	if s.filaContagem() != 0 {
		t.Fatalf("a fila devia ficar vazia, tem %d", s.filaContagem())
	}
}

func TestFalhaRemotaMantemFilaERetenta(t *testing.T) {
	var recebidos []map[string]any
	srv := servidorAppsScriptTeste(t, true, &recebidos)
	defer srv.Close()
	s := New(store.New(t.TempDir()), config.Config{Mode: "web"})
	configurarAppsScript(t, s, srv.URL)
	_ = s.Store.Save("fichas", map[string]any{"2024_1": map[string]any{"ano": "2024"}})
	r := s.registarGravacaoWeb("fichas", "2024", nil)
	if r["pendente"] != true {
		t.Fatalf("falha remota devia ficar pendente: %v", r)
	}
	if s.filaContagem() != 1 {
		t.Fatalf("fila devia ter 1, tem %d", s.filaContagem())
	}

	srv2 := servidorAppsScriptTeste(t, false, &recebidos)
	defer srv2.Close()
	configurarAppsScript(t, s, srv2.URL)
	out := s.filaProcessar()
	if out["ok"] != true || asFloat(out["restantes"]) != 0 {
		t.Fatalf("reenvio devia limpar a fila: %v", out)
	}
	if len(recebidos) != 1 || asString(recebidos[0]["id"]) != "2024_1" {
		t.Fatalf("reenvio com linhas erradas: %v", recebidos)
	}
}

func TestFilaRemoverColecaoLimpaPartes(t *testing.T) {
	s := New(store.New(t.TempDir()), config.Config{Mode: "web"})
	s.filaMarcar("fichas", "2024", nil)
	s.filaMarcar("fichas", "2025", nil)
	s.filaMarcar("escolas", "", nil)
	s.filaRemoverColecao("fichas")
	if s.filaContagem() != 1 {
		t.Fatalf("devia restar só escolas, tem %d", s.filaContagem())
	}
}

func TestParteDoID(t *testing.T) {
	casos := map[string]string{"2024_1": "2024", "2025-ABC_9": "2025-ABC", "semparte": "semparte", "_x": "outros", "2024": "2024"}
	for id, esperado := range casos {
		if got := parteDoID(id); got != esperado {
			t.Fatalf("parteDoID(%q) = %q, esperava %q", id, got, esperado)
		}
	}
}

func TestDesktopComRemotoEnviaEmSegundoPlano(t *testing.T) {
	var recebidos []map[string]any
	srv := servidorAppsScriptTeste(t, false, &recebidos)
	defer srv.Close()
	s := New(store.New(t.TempDir()), config.Config{Mode: "desktop"})
	configurarAppsScript(t, s, srv.URL)
	_ = s.Store.Save("config", map[string]any{"preferencias_ana": map[string]any{"tema": "escuro"}})
	r := s.registarGravacaoWeb("config", "", nil)
	if r["gravado"] != "local" || r["sincronizacao"] != "em-curso" {
		t.Fatalf("desktop devia gravar local e enviar em segundo plano: %v", r)
	}
	// espera curta pelo envio em segundo plano (sem bloquear a gravação)
	limite := time.Now().Add(3 * time.Second)
	for time.Now().Before(limite) && s.filaContagem() > 0 {
		time.Sleep(50 * time.Millisecond)
	}
	if s.filaContagem() != 0 {
		t.Fatalf("a fila devia ficar vazia, tem %d", s.filaContagem())
	}
	if len(recebidos) != 1 || asString(recebidos[0]["id"]) != "preferencias_ana" {
		t.Fatalf("linhas enviadas inesperadas: %v", recebidos)
	}
}

func TestPreferenciasEConfigIASeguemParaODrive(t *testing.T) {
	var recebidos []map[string]any
	srv := servidorAppsScriptTeste(t, false, &recebidos)
	defer srv.Close()
	s := New(store.New(t.TempDir()), config.Config{Mode: "web"})
	configurarAppsScript(t, s, srv.URL)

	prefs := map[string]any{
		"tema": "escuro", "paleta": "azul", "letra": "g", "zoom": 120,
		"em": "2026-12-11T10:00:00Z", "por": "ana",
	}
	ia := map[string]any{"modelo": "gemini-2.5-flash", "agentes": []any{}}
	corpo, _ := json.Marshal(map[string]any{
		"colecao": "config",
		"dados": map[string]any{
			"preferencias_ana": prefs,
			"ia":               ia,
		},
	})
	rec := httptest.NewRecorder()
	s.handleSave(rec, httptest.NewRequest(http.MethodPost, "/api/db/save", bytes.NewReader(corpo)))
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("resposta inválida: %v (%s)", err, rec.Body.String())
	}
	if out["gravado"] != "drive" || out["pendente"] == true {
		t.Fatalf("as preferências deviam seguir para o Drive: %v", out)
	}
	vistos := map[string]bool{}
	for _, r := range recebidos {
		vistos[asString(r["id"])] = true
	}
	if !vistos["preferencias_ana"] || !vistos["ia"] {
		t.Fatalf("faltam documentos no envio: %v", vistos)
	}
}

func TestHandleSaveWebConfirmaRemoto(t *testing.T) {
	var recebidos []map[string]any
	srv := servidorAppsScriptTeste(t, false, &recebidos)
	defer srv.Close()
	s := New(store.New(t.TempDir()), config.Config{Mode: "web"})
	configurarAppsScript(t, s, srv.URL)

	corpo, _ := json.Marshal(map[string]any{
		"colecao": "escolas",
		"dados":   map[string]any{"1": map[string]any{"nome": "A", "em": "2026-12-11T00:00:00Z"}},
	})
	rec := httptest.NewRecorder()
	s.handleSave(rec, httptest.NewRequest(http.MethodPost, "/api/db/save", bytes.NewReader(corpo)))
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("resposta inválida: %v (%s)", err, rec.Body.String())
	}
	if out["ok"] != true || out["gravado"] != "drive" || out["pendente"] == true {
		t.Fatalf("gravação web devia confirmar no Drive: %v", out)
	}
	if len(recebidos) != 1 {
		t.Fatalf("o servidor devia receber 1 linha, recebeu %d", len(recebidos))
	}
}
