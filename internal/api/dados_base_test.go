package api

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"edudata/internal/config"
	"edudata/internal/store"
)

// criarPacoteTeste monta um pacote EDUCDADOS1 válido com os ficheiros dados.
func criarPacoteTeste(t *testing.T, versao string, ficheiros map[string][]byte) []byte {
	t.Helper()
	nomes := make([]string, 0, len(ficheiros))
	for f := range ficheiros {
		nomes = append(nomes, f)
	}
	// ordem estável
	for i := 1; i < len(nomes); i++ {
		for j := i; j > 0 && nomes[j] < nomes[j-1]; j-- {
			nomes[j], nomes[j-1] = nomes[j-1], nomes[j]
		}
	}
	var lista []dadosFicheiro
	var corpo []byte
	for _, f := range nomes {
		b := ficheiros[f]
		h := sha256.Sum256(b)
		lista = append(lista, dadosFicheiro{F: f, Tam: int64(len(b)), Sha256: hex.EncodeToString(h[:]), Pos: int64(len(corpo))})
		corpo = append(corpo, b...)
	}
	cab := dadosCabecalho{Versao: versao, Criado: "2026-01-01T00:00:00Z", Esquema: 2, App: "EduData Concept", Ficheiros: lista}
	cabJSON, _ := json.Marshal(cab)
	var bruto bytes.Buffer
	bruto.WriteString(dadosMagia)
	bruto.Write(cabJSON)
	bruto.WriteByte('\n')
	bruto.Write(corpo)

	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	if _, err := zw.Write(bruto.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return gz.Bytes()
}

func pacoteObrigatorio() map[string][]byte {
	return map[string][]byte{
		"codigos.json":   []byte(`{"distritos":[[901,"Angónia"]]}`),
		"escolas.json":   []byte(`[]`),
		"resumo.json":    []byte(`{}`),
		"centros.json":   []byte(`[]`),
		"populacao.json": []byte(`{}`),
		"2004/901.json":  []byte(`[{"id":"x"}]`),
	}
}

func novoServidorTeste(t *testing.T) *Server {
	t.Helper()
	return New(store.New(t.TempDir()), config.Config{})
}

func TestInstalarPacoteDadosEResolver(t *testing.T) {
	s := novoServidorTeste(t)
	gz := criarPacoteTeste(t, "2026.11.14", pacoteObrigatorio())

	if s.dadosBasePronto() {
		t.Fatal("sem pacote nem dados embutidos não devia estar pronto")
	}
	r, err := s.instalarPacoteDados(gz, "ficheiro")
	if err != nil {
		t.Fatal(err)
	}
	if r["versao"] != "2026.11.14" {
		t.Fatalf("versão inesperada: %v", r["versao"])
	}
	if !s.dadosBasePronto() {
		t.Fatal("devia estar pronto depois de instalar")
	}
	if p := s.resolverDadosBase("2004/901.json"); p == "" {
		t.Fatal("esperava o ficheiro do ano 2004 no pacote")
	}
	if p := s.resolverDadosBase("../config.json"); p != "" {
		t.Fatalf("não devia resolver caminhos fora da base: %s", p)
	}
	at := s.baseAtualInfo()
	if at == nil || at.Versao != "2026.11.14" {
		t.Fatalf("atual.json inesperado: %+v", at)
	}
	if _, err := os.Stat(filepath.Join(s.baseRaiz(), "2026.11.14", "escolas.json")); err != nil {
		t.Fatalf("esperava escolas.json instalado: %v", err)
	}
}

func TestPacoteDanificadoERecusado(t *testing.T) {
	s := novoServidorTeste(t)
	gz := criarPacoteTeste(t, "2026.11.14", pacoteObrigatorio())
	// altera um byte do conteúdo comprimido sem mexer no cabeçalho gzip
	if len(gz) < 30 {
		t.Fatal("pacote pequeno demais")
	}
	gz[len(gz)-10] ^= 0xff
	if _, err := s.instalarPacoteDados(gz, "ficheiro"); err == nil {
		t.Fatal("um pacote alterado devia ser recusado")
	}
	if s.dadosBasePronto() {
		t.Fatal("nada devia ter sido instalado")
	}
}

func TestPacoteSemFicheirosEssenciaisERecusado(t *testing.T) {
	s := novoServidorTeste(t)
	faltam := pacoteObrigatorio()
	delete(faltam, "resumo.json")
	gz := criarPacoteTeste(t, "2026.11.14", faltam)
	if _, err := s.instalarPacoteDados(gz, "ficheiro"); err == nil {
		t.Fatal("um pacote sem ficheiros essenciais devia ser recusado")
	}
}

func TestPopulacaoVemSempreDoPrograma(t *testing.T) {
	dir := t.TempDir()
	antigo := FrontendDir
	FrontendDir = dir
	t.Cleanup(func() { FrontendDir = antigo })
	if err := os.MkdirAll(filepath.Join(dir, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "data", "populacao.json"), []byte(`{"a":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s := novoServidorTeste(t)
	if err := os.MkdirAll(filepath.Join(s.baseRaiz(), "v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.baseRaiz(), "v1", "populacao.json"), []byte(`{"b":2}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.baseRaiz(), "atual.json"), []byte(`{"versao":"v1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	p := s.resolverDadosBase("populacao.json")
	if p != filepath.Join(dir, "data", "populacao.json") {
		t.Fatalf("a população devia vir do programa, obtive %s", p)
	}
}
