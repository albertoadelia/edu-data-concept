package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"edudata/internal/store"
)

const (
	testePastaRaiz  = "pastaRaiz0123456789abcdef"
	testePastaFilha = "pastaFilha0123456789abcde"
	testeFolhaID    = "folha0123456789abcdef"
	testeFicheiroID = "ficheiro0123456789abcd"
)

func testeNovoServidor(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	return &Server{Store: store.New(dir)}, dir
}

func testePedirDrive(t *testing.T, s *Server, op string, a any) map[string]any {
	t.Helper()
	corpo, err := json.Marshal(map[string]any{"op": op, "a": a})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/drive/op", bytes.NewReader(corpo))
	s.handleDriveOp(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("resposta inválida: %v (%s)", err, rec.Body.String())
	}
	return out
}

func testeBytesDados(t *testing.T, v any) []byte {
	t.Helper()
	arr, ok := v.([]any)
	if !ok {
		t.Fatalf("dados não são um array: %T", v)
	}
	out := make([]byte, len(arr))
	for i, x := range arr {
		n, ok := x.(float64)
		if !ok {
			t.Fatalf("byte %d inválido: %T", i, x)
		}
		out[i] = byte(n)
	}
	return out
}

func testeServidorDrive(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/embeddedfolderview", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Query().Get("id") {
		case testePastaRaiz:
			fmt.Fprint(w, `<html><body><div class="flip-list">`+
				`<div class="flip-entry" id="entry-`+testeFolhaID+`"><a href="https://docs.google.com/spreadsheets/d/`+testeFolhaID+`/edit"><div class="flip-entry-title">Popula&#231;&#227;o &amp; Dados</div><div class="flip-entry-last-modified"><div>12/11/2026</div></div></div>`+
				`<div class="flip-entry" id="entry-`+testePastaFilha+`"><a href="https://drive.google.com/drive/folders/`+testePastaFilha+`"><div class="flip-entry-title">Cartografia</div><div class="flip-entry-last-modified"><div>13/11/2026</div></div></div>`+
				`</div></body></html>`)
		case testePastaFilha:
			fmt.Fprint(w, `<html><body><div class="flip-list">`+
				`<div class="flip-entry" id="entry-`+testeFicheiroID+`"><a href="https://drive.usercontent.google.com/download?id=`+testeFicheiroID+`"><div class="flip-entry-title">mapa.geojson</div><div class="flip-entry-last-modified"><div>14/11/2026</div></div></div>`+
				`</div></body></html>`)
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc("/download", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("id") {
		case testeFolhaID:
			_, _ = io.WriteString(w, "conteudo-da-folha")
		case testeFicheiroID:
			_, _ = io.WriteString(w, "conteudo-do-geojson")
		default:
			http.NotFound(w, r)
		}
	})
	return httptest.NewServer(mux)
}

func TestDriveListarRecursivo(t *testing.T) {
	s, _ := testeNovoServidor(t)
	srv := testeServidorDrive(t)
	defer srv.Close()
	t.Setenv("EDUDATA_DRIVE", srv.URL)

	got := testePedirDrive(t, s, "listar", "https://drive.google.com/drive/folders/"+testePastaRaiz)
	if got["ok"] != true {
		t.Fatalf("listar falhou: %v", got["erro"])
	}
	if got["id"] != testePastaRaiz {
		t.Fatalf("id = %v", got["id"])
	}
	ficheiros, ok := got["ficheiros"].([]any)
	if !ok || len(ficheiros) != 2 {
		t.Fatalf("ficheiros = %#v", got["ficheiros"])
	}

	porID := map[string]map[string]any{}
	for _, f := range ficheiros {
		m := f.(map[string]any)
		porID[m["id"].(string)] = m
	}

	folha := porID[testeFolhaID]
	if folha == nil {
		t.Fatal("folha não listada")
	}
	if folha["nome"] != "População & Dados" {
		t.Fatalf("nome = %v", folha["nome"])
	}
	if folha["tipo"] != "folha" || folha["sub"] != "" || folha["caminho"] != "População & Dados" {
		t.Fatalf("folha = %#v", folha)
	}

	geo := porID[testeFicheiroID]
	if geo == nil {
		t.Fatal("ficheiro da subpasta não listado")
	}
	if geo["sub"] != "Cartografia" || geo["caminho"] != "Cartografia/mapa.geojson" {
		t.Fatalf("caminho = %#v", geo)
	}
	if geo["tipo"] != "ficheiro" || geo["mod"] != "14/11/2026" {
		t.Fatalf("tipo/mod = %#v", geo)
	}
}

func TestDriveBaixarAbrirLer(t *testing.T) {
	s, dir := testeNovoServidor(t)
	srv := testeServidorDrive(t)
	defer srv.Close()
	t.Setenv("EDUDATA_DRIVE", srv.URL)

	got := testePedirDrive(t, s, "baixar", map[string]any{
		"id": testeFolhaID, "nome": "População", "sub": "Codigos/2026", "tipo": "folha",
	})
	if got["ok"] != true {
		t.Fatalf("baixar falhou: %v", got["erro"])
	}
	if got["nome"] != "População.xlsx" {
		t.Fatalf("nome = %v", got["nome"])
	}
	caminho, _ := got["caminho"].(string)
	esperado := filepath.Join(dir, "Transferencias", "Drive", "Codigos", "2026", "População.xlsx")
	if filepath.Clean(caminho) != filepath.Clean(esperado) {
		t.Fatalf("caminho = %q, esperado %q", caminho, esperado)
	}
	conteudo := []byte("conteudo-da-folha")
	if got["tam"] != float64(len(conteudo)) {
		t.Fatalf("tam = %v", got["tam"])
	}
	soma := sha256.Sum256(conteudo)
	if got["sha256"] != hex.EncodeToString(soma[:]) {
		t.Fatalf("sha256 = %v", got["sha256"])
	}
	lido, err := os.ReadFile(caminho)
	if err != nil || !bytes.Equal(lido, conteudo) {
		t.Fatalf("conteúdo gravado = %q, err = %v", lido, err)
	}
	if _, err := os.Stat(caminho + ".parcial"); !os.IsNotExist(err) {
		t.Fatalf("ficheiro .parcial ficou para trás: %v", err)
	}

	ler := testePedirDrive(t, s, "ler", caminho)
	if ler["ok"] != true {
		t.Fatalf("ler falhou: %v", ler["erro"])
	}
	if ler["nome"] != "População.xlsx" {
		t.Fatalf("nome em ler = %v", ler["nome"])
	}
	if dados := testeBytesDados(t, ler["dados"]); !bytes.Equal(dados, conteudo) {
		t.Fatalf("dados de ler = %q", dados)
	}

	abrir := testePedirDrive(t, s, "abrir", map[string]any{
		"id": testeFicheiroID, "nome": "mapa.geojson", "sub": "Cartografia", "tipo": "ficheiro",
	})
	if abrir["ok"] != true {
		t.Fatalf("abrir falhou: %v", abrir["erro"])
	}
	if dados := testeBytesDados(t, abrir["dados"]); string(dados) != "conteudo-do-geojson" {
		t.Fatalf("dados de abrir = %q", dados)
	}
	if _, err := os.Stat(filepath.Join(dir, "Transferencias", "Drive", "Cartografia", "mapa.geojson")); !os.IsNotExist(err) {
		t.Fatal("abrir não devia gravar o ficheiro")
	}
}

func TestDriveLerPathTraversal(t *testing.T) {
	s, dir := testeNovoServidor(t)
	segredo := filepath.Join(dir, "segredo.txt")
	if err := os.WriteFile(segredo, []byte("não deve sair"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, caminho := range []string{
		segredo,
		filepath.Join(dir, "Transferencias", "Drive", "..", "..", "segredo.txt"),
	} {
		got := testePedirDrive(t, s, "ler", caminho)
		if got["ok"] == true {
			t.Fatalf("ler aceitou caminho fora da pasta: %q", caminho)
		}
		if erro := strings.ToLower(fmt.Sprint(got["erro"])); !strings.Contains(erro, "fora da pasta") {
			t.Fatalf("erro inesperado para %q: %v", caminho, got["erro"])
		}
	}
}

func TestDriveListarPastaNaoPartilhada(t *testing.T) {
	s, _ := testeNovoServidor(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><body><a href="https://accounts.google.com/ServiceLogin">Entrar</a></body></html>`)
	}))
	defer srv.Close()
	t.Setenv("EDUDATA_DRIVE", srv.URL)

	got := testePedirDrive(t, s, "listar", "https://drive.google.com/drive/folders/"+testePastaRaiz)
	if got["ok"] == true {
		t.Fatal("listar devia falhar numa pasta não partilhada")
	}
	erro := strings.ToLower(fmt.Sprint(got["erro"]))
	if !strings.Contains(erro, "partilhada") {
		t.Fatalf("erro inesperado: %v", got["erro"])
	}
}

func TestDriveFolderID(t *testing.T) {
	casos := map[string]string{
		"https://drive.google.com/drive/folders/" + testePastaRaiz + "?usp=sharing": testePastaRaiz,
		"https://drive.google.com/open?id=" + testePastaRaiz:                        testePastaRaiz,
		"  " + testePastaRaiz + "  ":                                                testePastaRaiz,
		"https://drive.google.com/drive/folders/curto":                              "",
		"": "",
	}
	for entrada, esperado := range casos {
		if got := driveFolderID(entrada); got != esperado {
			t.Errorf("driveFolderID(%q) = %q, esperado %q", entrada, got, esperado)
		}
	}
}
