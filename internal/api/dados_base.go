package api

// Dados de base 2004–2022 (pacote .edudata / .educdados).
//
// O pacote é um gzip de: "EDUCDADOS1\n" + cabeçalho JSON numa linha + "\n" +
// os bytes de todos os ficheiros seguidos. O cabeçalho indica nome, tamanho,
// SHA-256 e posição de cada ficheiro. A instalação confirma o SHA-256 de cada
// ficheiro antes de o pôr em uso, tal como a versão Electron (atualizacao.js).
//
// Os ficheiros instalados ficam em <Dados>/Base/<versao>/ e são servidos pelo
// servidor em /data/... quando não existem na pasta app/data do programa.

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	dadosMagia        = "EDUCDADOS1\n"
	dadosEsquemaMax   = 2
	dadosLimiteBytes  = int64(400 << 20)
	dadosMaxPacoteRaw = int64(300 << 20)
)

var (
	dadosVersaoRe = regexp.MustCompile(`^[\w.-]{1,40}$`)
	dadosRelRe    = regexp.MustCompile(`^[\w-]+(/[\w-]+)*\.json$`)

	dadosObrigatorios = []string{"codigos.json", "escolas.json", "resumo.json", "centros.json", "populacao.json"}

	// FrontendDir é a pasta do programa servida ao browser (app/). É definida
	// pelos pontos de entrada (cmd/edudata e desktop) para que o servidor possa
	// usar os ficheiros de base embutidos quando não há pacote instalado.
	FrontendDir string

	servidorDados *Server
)

type dadosFicheiro struct {
	F      string `json:"f"`
	Tam    int64  `json:"tam"`
	Sha256 string `json:"sha256"`
	Pos    int64  `json:"pos"`
}

type dadosCabecalho struct {
	Versao    string          `json:"versao"`
	Criado    string          `json:"criado"`
	Esquema   int             `json:"esquema"`
	App       string          `json:"app"`
	Ficheiros []dadosFicheiro `json:"ficheiros"`
	Contagens map[string]any  `json:"contagens"`
	Anos      []int           `json:"anos"`
}

type dadosAtual struct {
	Versao    string `json:"versao"`
	Criado    string `json:"criado"`
	Em        string `json:"em"`
	Origem    string `json:"origem"`
	Ficheiros int    `json:"ficheiros"`
	Anterior  string `json:"anterior,omitempty"`
}

// SetFrontendDir indica onde está a pasta app/ do programa.
func SetFrontendDir(dir string) {
	if strings.TrimSpace(dir) != "" {
		FrontendDir = dir
	}
}

// ServeDadosEstaticos responde a /data/... com o pacote de base instalado (ou
// com os ficheiros embutidos). Devolve false quando o caminho não é servido
// aqui, deixando o pedido seguir para o servidor de ficheiros normal.
func ServeDadosEstaticos(w http.ResponseWriter, r *http.Request) bool {
	if servidorDados == nil || !strings.HasPrefix(r.URL.Path, "/data/") {
		return false
	}
	rel := strings.TrimPrefix(r.URL.Path, "/data/")
	p := servidorDados.resolverDadosBase(rel)
	if p == "" {
		return false
	}
	http.ServeFile(w, r, p)
	return true
}

func (s *Server) baseRaiz() string { return filepath.Join(s.Store.Dir, "Base") }

func (s *Server) baseAtualInfo() *dadosAtual {
	b, err := os.ReadFile(filepath.Join(s.baseRaiz(), "atual.json"))
	if err != nil {
		return nil
	}
	var a dadosAtual
	if json.Unmarshal(b, &a) != nil || !dadosVersaoRe.MatchString(a.Versao) {
		return nil
	}
	return &a
}

// resolverDadosBase devolve o caminho real de um ficheiro de dados de base.
// A população vem sempre com o programa (regras novas do INE); os restantes
// vêm do pacote instalado e, na falta dele, da pasta embutida app/data.
func (s *Server) resolverDadosBase(rel string) string {
	rel = strings.TrimSpace(strings.ReplaceAll(rel, "\\", "/"))
	if !dadosRelRe.MatchString(rel) {
		return ""
	}
	embutido := ""
	if FrontendDir != "" {
		embutido = filepath.Join(FrontendDir, "data", filepath.FromSlash(rel))
	}
	if rel == "populacao.json" && embutido != "" {
		if st, err := os.Stat(embutido); err == nil && !st.IsDir() {
			return embutido
		}
	}
	if a := s.baseAtualInfo(); a != nil {
		p := filepath.Join(s.baseRaiz(), a.Versao, filepath.FromSlash(rel))
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if embutido != "" {
		if st, err := os.Stat(embutido); err == nil && !st.IsDir() {
			return embutido
		}
	}
	return ""
}

// dadosBasePronto indica se todos os ficheiros essenciais estão disponíveis
// (pacote instalado ou pasta embutida).
func (s *Server) dadosBasePronto() bool {
	for _, f := range dadosObrigatorios {
		if s.resolverDadosBase(f) == "" {
			return false
		}
	}
	return true
}

func dadosRelOk(f string) bool { return dadosRelRe.MatchString(f) }

// abrirPacoteDados descomprime e verifica um pacote de dados de base.
func abrirPacoteDados(gz []byte) (*dadosCabecalho, map[string][]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, nil, fmt.Errorf("o ficheiro de dados não é válido ou está estragado")
	}
	defer zr.Close()
	bruto, err := io.ReadAll(io.LimitReader(zr, dadosLimiteBytes+1))
	if err != nil {
		return nil, nil, fmt.Errorf("não foi possível abrir o ficheiro de dados: %v", err)
	}
	if int64(len(bruto)) > dadosLimiteBytes {
		return nil, nil, fmt.Errorf("o pacote de dados é demasiado grande")
	}
	if len(bruto) < len(dadosMagia) || string(bruto[:len(dadosMagia)]) != dadosMagia {
		return nil, nil, fmt.Errorf("o ficheiro não é um pacote de dados do EduData Concept")
	}
	resto := bruto[len(dadosMagia):]
	fim := bytes.IndexByte(resto, '\n')
	if fim < 0 {
		return nil, nil, fmt.Errorf("pacote de dados incompleto")
	}
	var cab dadosCabecalho
	if err := json.Unmarshal(resto[:fim], &cab); err != nil {
		return nil, nil, fmt.Errorf("cabeçalho do pacote de dados inválido")
	}
	if !dadosVersaoRe.MatchString(cab.Versao) || len(cab.Ficheiros) == 0 {
		return nil, nil, fmt.Errorf("cabeçalho do pacote de dados inválido")
	}
	if cab.Esquema > dadosEsquemaMax {
		return nil, nil, fmt.Errorf("o pacote de dados foi feito por uma versão mais nova do programa (esquema %d); actualize o EduData Concept", cab.Esquema)
	}
	base := len(dadosMagia) + fim + 1
	mapa := make(map[string][]byte, len(cab.Ficheiros))
	for _, x := range cab.Ficheiros {
		if !dadosRelOk(x.F) || x.Tam < 0 || x.Pos < 0 {
			return nil, nil, fmt.Errorf("entrada inválida no pacote: %s", x.F)
		}
		ini := int64(base) + x.Pos
		fimDados := ini + x.Tam
		if ini < int64(base) || fimDados < ini || fimDados > int64(len(bruto)) {
			return nil, nil, fmt.Errorf("entrada inválida no pacote: %s", x.F)
		}
		b := bruto[ini:fimDados]
		h := sha256.Sum256(b)
		if hex.EncodeToString(h[:]) != strings.ToLower(x.Sha256) {
			return nil, nil, fmt.Errorf("ficheiro danificado no pacote (SHA-256 não confere): %s", x.F)
		}
		mapa[x.F] = b
	}
	for _, f := range dadosObrigatorios {
		if _, ok := mapa[f]; !ok {
			return nil, nil, fmt.Errorf("faltam ficheiros essenciais no pacote: %s", f)
		}
	}
	var v any
	if json.Unmarshal(mapa["codigos.json"], &v) != nil {
		return nil, nil, fmt.Errorf("ficheiros essenciais do pacote não se conseguem ler")
	}
	return &cab, mapa, nil
}

// instalarPacoteDados instala um pacote de dados de base e devolve o resultado
// no formato que o frontend espera ({ok, versao, ficheiros}).
func (s *Server) instalarPacoteDados(gz []byte, origem string) (map[string]any, error) {
	if int64(len(gz)) > dadosMaxPacoteRaw {
		return nil, fmt.Errorf("ficheiro demasiado grande")
	}
	cab, mapa, err := abrirPacoteDados(gz)
	if err != nil {
		return nil, err
	}
	raiz := s.baseRaiz()
	if err := os.MkdirAll(raiz, 0o755); err != nil {
		return nil, fmt.Errorf("não foi possível preparar a pasta de dados: %v", err)
	}
	tmp := filepath.Join(raiz, cab.Versao+".tmp")
	_ = os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return nil, fmt.Errorf("não foi possível preparar a pasta de dados: %v", err)
	}
	limpar := func() { _ = os.RemoveAll(tmp) }

	// escreve por ordem estável para a mensagem de erro ser previsível
	nomes := make([]string, 0, len(mapa))
	for f := range mapa {
		nomes = append(nomes, f)
	}
	sort.Strings(nomes)
	for _, f := range nomes {
		dest := filepath.Join(tmp, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			limpar()
			return nil, fmt.Errorf("não foi possível gravar o ficheiro %s: %v", f, err)
		}
		if err := os.WriteFile(dest, mapa[f], 0o644); err != nil {
			limpar()
			return nil, fmt.Errorf("não foi possível gravar o ficheiro %s: %v", f, err)
		}
	}

	fin := filepath.Join(raiz, cab.Versao)
	velha := ""
	if _, err := os.Stat(fin); err == nil {
		velha = fin + ".velha"
		_ = os.RemoveAll(velha)
		if err := os.Rename(fin, velha); err != nil {
			limpar()
			return nil, fmt.Errorf("não foi possível substituir a versão anterior: %v", err)
		}
	}
	if err := os.Rename(tmp, fin); err != nil {
		if velha != "" {
			_ = os.Rename(velha, fin)
		}
		limpar()
		return nil, fmt.Errorf("não foi possível activar a versão nova: %v", err)
	}
	if velha != "" {
		_ = os.RemoveAll(velha)
	}
	_ = os.WriteFile(filepath.Join(raiz, cab.Versao+".educdados"), gz, 0o644)

	anterior := ""
	if a := s.baseAtualInfo(); a != nil && a.Versao != cab.Versao {
		anterior = a.Versao
	}
	novo := dadosAtual{
		Versao: cab.Versao, Criado: cab.Criado, Em: time.Now().Format(time.RFC3339),
		Origem: origem, Ficheiros: len(mapa), Anterior: anterior,
	}
	b, _ := json.MarshalIndent(novo, "", "  ")
	if err := os.WriteFile(filepath.Join(raiz, "atual.json"), b, 0o644); err != nil {
		return nil, fmt.Errorf("não foi possível registar a versão instalada: %v", err)
	}

	// guarda só a versão actual e a anterior
	if entradas, err := os.ReadDir(raiz); err == nil {
		for _, e := range entradas {
			nome := e.Name()
			if nome == "atual.json" {
				continue
			}
			v := strings.TrimSuffix(nome, ".educdados")
			if v == novo.Versao || v == novo.Anterior {
				continue
			}
			_ = os.RemoveAll(filepath.Join(raiz, nome))
		}
	}
	return map[string]any{"ok": true, "versao": cab.Versao, "ficheiros": len(mapa)}, nil
}

// handleDadosBaseOp trata das operações de dados de base que antes respondiam
// "não disponível". Devolve true quando tratou o pedido.
func (s *Server) handleDadosBaseOp(w http.ResponseWriter, op string, a any) bool {
	switch op {
	case "versaoInstalada":
		if at := s.baseAtualInfo(); at != nil {
			writeJSON(w, 200, map[string]any{"ok": true, "versao": at.Versao})
		} else {
			writeJSON(w, 200, map[string]any{"ok": true, "versao": nil})
		}
		return true
	case "transferirDrive":
		m, _ := a.(map[string]any)
		id, nome := asString(m["id"]), asString(m["nome"])
		if !driveFileIDRe.MatchString(id) {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": "Ficheiro inválido."})
			return true
		}
		if nome == "" {
			nome = "dados.edudata"
		}
		_, dados, soma, err := driveObterFicheiro(driveFileArg{ID: id, Nome: nome})
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
			return true
		}
		r, err := s.instalarPacoteDados(dados, "Google Drive")
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
			return true
		}
		r["sha256"] = soma
		writeJSON(w, 200, r)
		return true
	case "importar":
		// o shim do navegador envia o ficheiro para /api/dados/importar-upload
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "Escolha o ficheiro .edudata no selector."})
		return true
	}
	return false
}

// tryInstalarPacote tenta tratar um upload como pacote de dados de base.
// Devolve true quando o conteúdo era um pacote (mesmo que inválido).
func (s *Server) tryInstalarPacote(w http.ResponseWriter, b []byte) bool {
	if len(b) < 2 || b[0] != 0x1f || b[1] != 0x8b {
		return false
	}
	r, err := s.instalarPacoteDados(b, "ficheiro")
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
		return true
	}
	writeJSON(w, 200, r)
	return true
}
