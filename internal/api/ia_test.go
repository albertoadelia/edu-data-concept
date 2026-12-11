package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"edudata/internal/config"
	"edudata/internal/store"
)

// servidorGeminiTeste imita a API generateContent e guarda o último pedido.
type pedidoGemini struct {
	Caminho string
	Corpo   map[string]any
	Chave   string
}

func servidorGeminiTeste(t *testing.T, resposta string, ultimo *pedidoGemini) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var corpo map[string]any
		_ = json.NewDecoder(r.Body).Decode(&corpo)
		if ultimo != nil {
			ultimo.Caminho = r.URL.Path
			ultimo.Corpo = corpo
			ultimo.Chave = r.URL.Query().Get("key")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(resposta))
	}))
}

func geminiOK(texto string) string {
	b, _ := json.Marshal(map[string]any{
		"candidates": []map[string]any{{
			"content":      map[string]any{"parts": []map[string]any{{"text": texto}}},
			"finishReason": "STOP",
		}},
	})
	return string(b)
}

func servidorIATeste(t *testing.T, falharRemoto bool, recebidos *[]map[string]any) *Server {
	t.Helper()
	st := store.New(t.TempDir())
	s := New(st, config.Config{Mode: "desktop"})
	if falharRemoto {
		cfg := s.loadNetCfg()
		cfg["servidor"] = map[string]any{"tipo": "apps_script", "url": "http://127.0.0.1:1", "chave": "k", "tabela": "docs"}
		s.saveNetCfg(cfg)
	} else if recebidos != nil {
		srv := servidorAppsScriptTeste(t, false, recebidos)
		t.Cleanup(srv.Close)
		configurarAppsScript(t, s, srv.URL)
	}
	return s
}

func TestIASemChaveAvisa(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("EDUDATA_GEMINI_KEY", "")
	t.Setenv("GOOGLE_API_KEY", "")
	s := servidorIATeste(t, false, nil)
	r := s.iaChat(iaArgs{Agente: "assistente", Mensagens: []iaMensagem{{Papel: "user", Texto: "Olá"}}})
	if r["ok"] != false || r["semChave"] != true {
		t.Fatalf("devia pedir a chave: %v", r)
	}
	if !strings.Contains(asString(r["erro"]), "aistudio.google.com/apikey") {
		t.Fatalf("o aviso devia indicar onde obter a chave: %v", r)
	}
}

func TestIAChatUsaGeminiEAgenteComContexto(t *testing.T) {
	var ultimo pedidoGemini
	srv := servidorGeminiTeste(t, geminiOK("A taxa de aprovação foi de 80%."), &ultimo)
	defer srv.Close()
	t.Setenv("EDUDATA_GEMINI_BASE", srv.URL)
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("EDUDATA_GEMINI_KEY", "")
	t.Setenv("GOOGLE_API_KEY", "")

	s := servidorIATeste(t, false, nil)
	// resumo mínimo para o agente de dados
	_ = s.Store.Save("fichas", map[string]any{"2024_1": map[string]any{"ano": "2024"}, "2025_1": map[string]any{"ano": "2025"}})
	_ = s.Store.Save("escolas", map[string]any{"1": map[string]any{"dist": "1"}})
	if r := s.iaConfigurar(iaArgs{Chave: "AIzaSyTESTE1234567890abcdefghij"}); r["ok"] == false {
		t.Fatalf("configuração falhou: %v", r)
	}

	r := s.iaChat(iaArgs{Agente: "dados", Mensagens: []iaMensagem{{Papel: "user", Texto: "Como está a aprovação em 2024?"}}})
	if r["ok"] != true || !strings.Contains(asString(r["resposta"]), "80%") {
		t.Fatalf("resposta inesperada: %v", r)
	}
	if r["agente"] != "dados" || r["modelo"] != iaModeloPadrao {
		t.Fatalf("agente/modelo inesperados: %v", r)
	}
	if !strings.Contains(ultimo.Caminho, "/models/gemini-2.5-flash:generateContent") {
		t.Fatalf("modelo errado no URL: %s", ultimo.Caminho)
	}
	if ultimo.Chave == "" {
		t.Fatal("a chave devia ir no pedido ao Gemini")
	}
	sistema := ""
	if si, ok := ultimo.Corpo["system_instruction"].(map[string]any); ok {
		if partes, ok := si["parts"].([]any); ok && len(partes) > 0 {
			if p, ok := partes[0].(map[string]any); ok {
				sistema = asString(p["text"])
			}
		}
	}
	if !strings.Contains(sistema, "Analista de dados") {
		t.Fatalf("as instruções do agente não seguiram: %s", sistema)
	}
	if !strings.Contains(sistema, "2024=1") || !strings.Contains(sistema, "2025=1") || !strings.Contains(sistema, "Escolas por distrito") || !strings.Contains(sistema, "1=1") {
		t.Fatalf("o resumo de dados não seguiu: %s", sistema)
	}
	if !strings.Contains(sistema, "palavras-passe") {
		t.Fatalf("falta a regra de privacidade: %s", sistema)
	}
}

func TestIAConfigMascaraChaveEguardaAgentes(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("EDUDATA_GEMINI_KEY", "")
	t.Setenv("GOOGLE_API_KEY", "")
	s := servidorIATeste(t, false, nil)
	chave := "AIzaSyTESTEabcdefghij1234567890"
	r := s.iaConfigurar(iaArgs{
		Chave:       chave,
		Modelo:      "gemini-2.5-flash-lite",
		Temperatura: func() *float64 { v := 0.2; return &v }(),
		Agentes: []agenteIA{{
			ID: "maravia", Nome: "Analista da Marávia", Descricao: "Só Marávia",
			Instrucoes: "Analisas apenas o distrito da Marávia.", Contexto: true,
		}},
	})
	if r["ok"] == false {
		t.Fatalf("configuração falhou: %v", r)
	}
	if r["temChave"] != true || r["chaveFim"] != "7890" {
		t.Fatalf("estado da chave inesperado: %v", r)
	}
	if strings.Contains(fmtAny(r), chave) {
		t.Fatal("a chave completa nunca deve voltar ao frontend")
	}
	if r["modelo"] != "gemini-2.5-flash-lite" {
		t.Fatalf("modelo não guardado: %v", r)
	}
	ags, _ := r["agentes"].([]map[string]any)
	achou := false
	for _, a := range ags {
		if a["id"] == "maravia" {
			achou = true
			if a["instrucoes"] != "Analisas apenas o distrito da Marávia." {
				t.Fatalf("instruções do agente próprio deviam voltar para edição: %v", a)
			}
		}
	}
	if !achou {
		t.Fatalf("agente próprio não apareceu: %v", r["agentes"])
	}
	// o documento config/ia fica guardado na store (segue para o Drive)
	cfg, err := s.Store.Load("config")
	if err != nil || cfg == nil {
		t.Fatalf("config não guardada: %v", err)
	}
	ia, _ := cfg["ia"].(map[string]any)
	if ia == nil || asString(ia["modelo"]) != "gemini-2.5-flash-lite" {
		t.Fatalf("config/ia inesperada: %v", ia)
	}
}

func TestIAConfigRemoverChave(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("EDUDATA_GEMINI_KEY", "")
	t.Setenv("GOOGLE_API_KEY", "")
	s := servidorIATeste(t, false, nil)
	_ = s.iaConfigurar(iaArgs{Chave: "AIzaSyTESTE1234567890abcdefghij"})
	r := s.iaConfigurar(iaArgs{LimparChave: true})
	if r["temChave"] != false {
		t.Fatalf("a chave devia ter sido removida: %v", r)
	}
}

func TestIAModeloInvalidoNaoEntra(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("EDUDATA_GEMINI_KEY", "")
	t.Setenv("GOOGLE_API_KEY", "")
	s := servidorIATeste(t, false, nil)
	r := s.iaConfigurar(iaArgs{Modelo: "modelo com espaços!"})
	if r["ok"] != false {
		t.Fatalf("modelo inválido devia ser recusado: %v", r)
	}
	if got := s.iaModelo(); got != iaModeloPadrao {
		t.Fatalf("o modelo devia continuar o de omissão, ficou %q", got)
	}
}

func TestGeminiErroDeChaveExplica(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":403,"message":"API key not valid","status":"PERMISSION_DENIED"}}`))
	}))
	defer srv.Close()
	t.Setenv("EDUDATA_GEMINI_BASE", srv.URL)
	t.Setenv("GEMINI_API_KEY", "chave-de-teste-que-nao-serve")
	s := servidorIATeste(t, false, nil)
	r := s.iaChat(iaArgs{Mensagens: []iaMensagem{{Papel: "user", Texto: "Olá"}}})
	if r["ok"] != false || !strings.Contains(asString(r["erro"]), "aistudio.google.com/apikey") {
		t.Fatalf("devia explicar como corrigir a chave: %v", r)
	}
}

func TestHandleIAOpEstado(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("EDUDATA_GEMINI_KEY", "")
	t.Setenv("GOOGLE_API_KEY", "")
	s := servidorIATeste(t, false, nil)
	corpo, _ := json.Marshal(map[string]any{"op": "estado", "a": map[string]any{}})
	rec := httptest.NewRecorder()
	s.handleIAOp(rec, httptest.NewRequest(http.MethodPost, "/api/ia/op", bytes.NewReader(corpo)))
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("resposta inválida: %v", err)
	}
	if out["ok"] != true || out["fornecedor"] != "gemini" {
		t.Fatalf("estado inesperado: %v", out)
	}
	ags, _ := out["agentes"].([]any)
	if len(ags) < 5 {
		t.Fatalf("deviam existir pelo menos 5 agentes incluídos: %v", ags)
	}
}

func fmtAny(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
