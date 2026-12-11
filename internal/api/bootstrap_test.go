package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"edudata/internal/config"
	"edudata/internal/store"
)

const (
	testeBootstrapRaiz   = "bootRaiz0123456789abcdef"
	testeBootstrapCols   = "bootCols0123456789abcdef"
	testeBootstrapBases  = "bootBases0123456789abcde"
	testeBootstrapUsers  = "bootUsers0123456789abcde"
	testeBootstrapPacote = "bootPacote0123456789abcd"
)

// servidorDriveBootstrap simula uma pasta com um manifesto, uma coleção e um
// pacote .edudata (a base histórica) na subpasta Bases/.
func servidorDriveBootstrap(t *testing.T, pacote []byte) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/embeddedfolderview", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Query().Get("id") {
		case testeBootstrapRaiz:
			fmt.Fprint(w, `<html><body><div class="flip-list">`+
				`<div class="flip-entry" id="entry-manifest"><a href="https://drive.usercontent.google.com/download?id=manifest"><div class="flip-entry-title">manifest.json</div><div class="flip-entry-last-modified"><div>12/11/2026</div></div></div>`+
				`<div class="flip-entry" id="entry-`+testeBootstrapCols+`"><a href="https://drive.google.com/drive/folders/`+testeBootstrapCols+`"><div class="flip-entry-title">colecoes</div><div class="flip-entry-last-modified"><div>12/11/2026</div></div></div>`+
				`<div class="flip-entry" id="entry-`+testeBootstrapBases+`"><a href="https://drive.google.com/drive/folders/`+testeBootstrapBases+`"><div class="flip-entry-title">Bases</div><div class="flip-entry-last-modified"><div>13/11/2026</div></div></div>`+
				`</div></body></html>`)
		case testeBootstrapCols:
			fmt.Fprint(w, `<html><body><div class="flip-list">`+
				`<div class="flip-entry" id="entry-`+testeBootstrapUsers+`"><a href="https://drive.usercontent.google.com/download?id=`+testeBootstrapUsers+`"><div class="flip-entry-title">utilizadores.json</div><div class="flip-entry-last-modified"><div>14/11/2026</div></div></div>`+
				`</div></body></html>`)
		case testeBootstrapBases:
			fmt.Fprint(w, `<html><body><div class="flip-list">`+
				`<div class="flip-entry" id="entry-`+testeBootstrapPacote+`"><a href="https://drive.usercontent.google.com/download?id=`+testeBootstrapPacote+`"><div class="flip-entry-title">EduData_Dados_Base_2026.11.14.edudata</div><div class="flip-entry-last-modified"><div>13/11/2026</div></div></div>`+
				`</div></body></html>`)
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc("/download", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("id") {
		case "manifest":
			_, _ = io.WriteString(w, `{"formato":"educdata.drive.v1","geradoEm":"2026-12-10T06:15:00Z","cursor":"2026-12-10T06:15:00Z","versaoApp":"1.0.0"}`)
		case testeBootstrapUsers:
			_, _ = io.WriteString(w, `{"u1":{"nome":"Teste","papel":"central"}}`)
		case testeBootstrapPacote:
			_, _ = w.Write(pacote)
		default:
			http.NotFound(w, r)
		}
	})
	return httptest.NewServer(mux)
}

func TestBootstrapPuxaBaseEColecoes(t *testing.T) {
	s := New(store.New(t.TempDir()), config.Config{})
	pacote := criarPacoteTeste(t, "2026.11.14", pacoteObrigatorio())
	srv := servidorDriveBootstrap(t, pacote)
	defer srv.Close()
	t.Setenv("EDUDATA_DRIVE", srv.URL)

	// configura a pasta como a interface faria
	got := testePedirDrive(t, s, "definirPasta", "https://drive.google.com/drive/folders/"+testeBootstrapRaiz)
	if got["ok"] != true {
		t.Fatalf("definirPasta falhou: %v", got["erro"])
	}

	corpo, _ := json.Marshal(map[string]any{"op": "bootstrapPuxar", "a": map[string]any{}})
	rec := httptest.NewRecorder()
	s.handleDadosOp(rec, httptest.NewRequest(http.MethodPost, "/api/dados/op", bytes.NewReader(corpo)))
	if rec.Code != http.StatusOK {
		t.Fatalf("HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("resposta inválida: %v (%s)", err, rec.Body.String())
	}
	if out["ok"] != true {
		t.Fatalf("bootstrap falhou: %v (erros: %v)", out["erro"], out["erros"])
	}
	if !s.dadosBasePronto() {
		t.Fatal("a base devia ficar instalada a partir do pacote do Drive")
	}
	users, err := s.Store.Load("utilizadores")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := users["u1"]; !ok {
		t.Fatalf("utilizadores não foram aplicados: %v", users)
	}
	if _, err := os.Stat(s.bootstrapMarcador()); err != nil {
		t.Fatalf("marcador de bootstrap em falta: %v", err)
	}
	cfg, _ := s.Store.Load("config")
	boot, _ := cfg["bootstrap"].(map[string]any)
	if asString(boot["cursor"]) != "2026-12-10T06:15:00Z" {
		t.Fatalf("cursor inesperado: %v", boot["cursor"])
	}
}

func TestBootstrapSemPastaConfigurada(t *testing.T) {
	s := New(store.New(t.TempDir()), config.Config{})
	rec := httptest.NewRecorder()
	s.bootstrapPuxar(rec, nil)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out["ok"] != false {
		t.Fatalf("sem pasta devia falhar: %v", out)
	}
}
