package api

// Leitura da pasta pública de sincronização no Google Drive.
//
// A DPE partilha uma pasta com "Qualquer pessoa com a ligação" (leitor). Os
// computadores dos distritos lêem a lista pela vista pública da pasta e
// transferem os ficheiros sem precisar de conta Google. Espelha as funções
// listarPasta/baixarDrive da versão Electron (atualizacao.js).

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"edudata/internal/version"
)

const (
	driveMaxFicheiros     = 800
	driveMaxProfundidade  = 4
	driveMaxListaBytes    = 8 << 20
	driveMaxDownloadBytes = 400 << 20
	driveMaxLerBytes      = 120 << 20

	driveUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36 EduData-Concept/" + version.Number
)

var (
	driveListClient     = &http.Client{Timeout: 90 * time.Second}
	driveDownloadClient = &http.Client{Timeout: 20 * time.Minute}

	driveEntryRe       = regexp.MustCompile(`(?s)<div class="flip-entry" id="entry-([A-Za-z0-9_-]+)".*?<a href="([^"]+)".*?<div class="flip-entry-title">(.*?)</div>.*?<div class="flip-entry-last-modified"><div>(.*?)</div>`)
	driveFolderLinkRe  = regexp.MustCompile(`folders/([A-Za-z0-9_-]{10,})`)
	driveQueryIDRe     = regexp.MustCompile(`[?&]id=([A-Za-z0-9_-]{10,})`)
	driveRawFolderIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{20,}$`)
	driveFileIDRe      = regexp.MustCompile(`^[A-Za-z0-9_-]{10,}$`)
)

type driveFile struct {
	ID      string `json:"id"`
	Nome    string `json:"nome"`
	Sub     string `json:"sub"`
	Caminho string `json:"caminho"`
	Mod     string `json:"mod"`
	Tipo    string `json:"tipo"`
}

type driveFileArg struct {
	ID   string `json:"id"`
	Nome string `json:"nome"`
	Sub  string `json:"sub"`
	Tipo string `json:"tipo"`
}

// handleDriveOp implementa POST /api/drive/op com o corpo {op, a}.
func (s *Server) handleDriveOp(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Op string          `json:"op"`
		A  json.RawMessage `json:"a"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "erro": "pedido inválido"})
		return
	}

	switch req.Op {
	case "estado":
		link, id := s.drivePastaConfig()
		estado := map[string]any{
			"ok": true, "ligado": id != "", "pasta": link, "pastaId": id,
			"publico": true, "configurado": id != "", "modo": s.Mode,
		}
		for k, v := range s.bootstrapEstado() {
			if _, existe := estado[k]; !existe {
				estado[k] = v
			}
		}
		estado["fila"] = s.filaContagem()
		estado["filaPendente"] = s.filaEstado()["pendentes"]
		writeJSON(w, 200, estado)

	case "fila":
		writeJSON(w, 200, s.filaEstado())

	case "filaProcessar":
		writeJSON(w, 200, s.filaProcessar())

	case "filaLimpar":
		s.filaMu.Lock()
		s.filaGravarSemLock(map[string]*filaItem{})
		s.filaMu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": true, "fila": 0})

	case "definirPasta":
		link := ""
		var obj struct {
			Link string `json:"link"`
			ID   string `json:"id"`
		}
		if err := json.Unmarshal(req.A, &obj); err == nil && (obj.Link != "" || obj.ID != "") {
			link = obj.Link
			if link == "" {
				link = obj.ID
			}
		} else {
			_ = json.Unmarshal(req.A, &link)
		}
		id := driveFolderID(link)
		if id == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": "Ligação da pasta inválida: copie a ligação de partilha da pasta (…/drive/folders/…)."})
			return
		}
		cfg, _ := s.Store.Load("config")
		if cfg == nil {
			cfg = map[string]any{}
		}
		cfg["pastaDrive"] = map[string]any{
			"link": link, "id": id, "em": time.Now().Format(time.RFC3339),
			"por": "configuração local",
		}
		if err := s.Store.Save("config", cfg); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "id": id, "link": link})

	case "manifesto":
		link, id := s.drivePastaConfig()
		_ = link
		if id == "" {
			var pedido string
			_ = json.Unmarshal(req.A, &pedido)
			id = driveFolderID(pedido)
		}
		if id == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": "Não há pasta do Google Drive configurada."})
			return
		}
		ficheiros, err := s.driveListar(id)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
			return
		}
		for _, f := range ficheiros {
			if strings.EqualFold(filepath.Base(f.Caminho), "manifest.json") {
				nome, dados, soma, err := driveObterFicheiro(driveFileArg{ID: f.ID, Nome: f.Nome, Sub: f.Sub, Tipo: f.Tipo})
				if err != nil {
					writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
					return
				}
				var m map[string]any
				if err := json.Unmarshal(dados, &m); err != nil {
					writeJSON(w, 200, map[string]any{"ok": false, "erro": "manifest.json inválido: " + err.Error()})
					return
				}
				writeJSON(w, 200, map[string]any{"ok": true, "nome": nome, "sha256": soma, "manifest": m, "pastaId": id})
				return
			}
		}
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "A pasta não tem manifest.json.", "pastaId": id})

	case "listar":
		var link string
		_ = json.Unmarshal(req.A, &link)
		id := driveFolderID(link)
		if id == "" {
			_, id = s.drivePastaConfig()
		}
		if id == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": "Ligação da pasta inválida: copie a ligação de partilha da pasta (…/drive/folders/…)."})
			return
		}
		ficheiros, err := s.driveListar(id)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "id": id, "ficheiros": ficheiros})

	case "baixar":
		f, ok := driveParseFileArg(w, req.A)
		if !ok {
			return
		}
		nome, dados, soma, err := driveObterFicheiro(f)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
			return
		}
		dest, err := s.driveDestino(f.Sub, nome)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
			return
		}
		if err := driveGravarAtomico(dest, dados); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": "não foi possível gravar: " + err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{
			"ok": true, "caminho": dest, "nome": nome, "tam": len(dados), "sha256": soma,
		})

	case "abrir":
		f, ok := driveParseFileArg(w, req.A)
		if !ok {
			return
		}
		nome, dados, soma, err := driveObterFicheiro(f)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{
			"ok": true, "nome": nome, "tam": len(dados), "sha256": soma, "dados": driveBytesJSON(dados),
		})

	case "ler":
		var caminho string
		if err := json.Unmarshal(req.A, &caminho); err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": "caminho inválido"})
			return
		}
		p, err := s.driveResolverLocal(caminho)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
			return
		}
		dados, err := driveLerLimitado(p, driveMaxLerBytes)
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{
			"ok": true, "nome": filepath.Base(p), "dados": driveBytesJSON(dados),
		})

	case "guardarCopia":
		writeJSON(w, 200, map[string]any{
			"ok":   false,
			"erro": "Guardar uma cópia com diálogo nativo não está disponível no modo navegador. Use \"Transferir\" para gravar em Transferências/Drive e copie o ficheiro a partir daí.",
		})

	default:
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "operação desconhecida: " + req.Op})
	}
}

func driveParseFileArg(w http.ResponseWriter, raw json.RawMessage) (driveFileArg, bool) {
	var f driveFileArg
	if err := json.Unmarshal(raw, &f); err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "ficheiro inválido"})
		return f, false
	}
	if !driveFileIDRe.MatchString(f.ID) {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "Ficheiro inválido."})
		return f, false
	}
	return f, true
}

// driveFolderID extrai o ID de uma ligação/código de pasta do Google Drive.
func driveFolderID(link string) string {
	t := strings.TrimSpace(link)
	if t == "" {
		return ""
	}
	if m := driveFolderLinkRe.FindStringSubmatch(t); len(m) > 1 {
		return m[1]
	}
	if m := driveQueryIDRe.FindStringSubmatch(t); len(m) > 1 {
		return m[1]
	}
	if driveRawFolderIDRe.MatchString(t) {
		return t
	}
	return ""
}

func driveBaseURL() string {
	return strings.TrimRight(strings.TrimSpace(os.Getenv("EDUDATA_DRIVE")), "/")
}

func driveListURL(id string) string {
	if base := driveBaseURL(); base != "" {
		return base + "/embeddedfolderview?id=" + url.QueryEscape(id)
	}
	return "https://drive.google.com/embeddedfolderview?id=" + url.QueryEscape(id)
}

func driveDownloadURL(f driveFileArg) string {
	if base := driveBaseURL(); base != "" {
		return base + "/download?id=" + url.QueryEscape(f.ID)
	}
	if f.Tipo == "folha" {
		return "https://docs.google.com/spreadsheets/d/" + url.PathEscape(f.ID) + "/export?format=xlsx"
	}
	return "https://drive.usercontent.google.com/download?id=" + url.QueryEscape(f.ID) + "&export=download&confirm=t"
}

// driveListar percorre a pasta pública (e subpastas) pela vista
// embeddedfolderview. Não usa OAuth.
func (s *Server) driveListar(id string) ([]driveFile, error) {
	out := make([]driveFile, 0)
	vistas := map[string]bool{}

	var percorrer func(string, string, int) error
	percorrer = func(pastaID, sub string, profundidade int) error {
		if profundidade > driveMaxProfundidade || len(out) >= driveMaxFicheiros {
			return nil
		}
		if vistas[pastaID] {
			return nil
		}
		vistas[pastaID] = true

		corpo, err := driveGet(driveListClient, driveListURL(pastaID), driveMaxListaBytes)
		if err != nil {
			return fmt.Errorf("não foi possível ler a pasta: %w", err)
		}
		pagina := string(corpo)
		min := strings.ToLower(pagina)
		if !strings.Contains(min, "flip-entry") && !strings.Contains(min, "flip-list") && !strings.Contains(min, "folder-view") {
			if strings.Contains(min, "accounts.google.com") || strings.Contains(min, "servicelogin") {
				return fmt.Errorf("a pasta não está partilhada com “Qualquer pessoa com a ligação” (Leitor)")
			}
		}

		subpastas := make([]driveFile, 0)
		for _, m := range driveEntryRe.FindAllStringSubmatch(pagina, -1) {
			if len(m) < 5 {
				continue
			}
			fid := m[1]
			href := m[2]
			nome := html.UnescapeString(strings.TrimSpace(m[3]))
			mod := html.UnescapeString(strings.TrimSpace(m[4]))
			if nome == "" {
				nome = fid
			}

			if strings.Contains(href, "/folders/") {
				subpastas = append(subpastas, driveFile{ID: fid, Nome: nome})
				continue
			}
			if len(out) >= driveMaxFicheiros {
				break
			}
			tipo := "ficheiro"
			switch {
			case strings.Contains(href, "docs.google.com/spreadsheets"):
				tipo = "folha"
			case strings.Contains(href, "docs.google.com/"):
				tipo = "documento"
			}
			caminho := nome
			if sub != "" {
				caminho = sub + "/" + nome
			}
			out = append(out, driveFile{
				ID: fid, Nome: nome, Sub: sub, Caminho: caminho, Mod: mod, Tipo: tipo,
			})
		}

		for _, pasta := range subpastas {
			if len(out) >= driveMaxFicheiros {
				break
			}
			sub2 := pasta.Nome
			if sub != "" {
				sub2 = sub + "/" + pasta.Nome
			}
			if err := percorrer(pasta.ID, sub2, profundidade+1); err != nil {
				return err
			}
		}
		return nil
	}

	if err := percorrer(id, "", 0); err != nil {
		return nil, err
	}
	return out, nil
}

// driveObterFicheiro descarrega o conteúdo e calcula o SHA-256, sem gravar.
func driveObterFicheiro(f driveFileArg) (nome string, dados []byte, soma string, err error) {
	nome = driveSafeName(f.Nome)
	if f.Tipo == "folha" && !strings.HasSuffix(strings.ToLower(nome), ".xlsx") {
		nome += ".xlsx"
	}

	dados, err = driveGet(driveDownloadClient, driveDownloadURL(f), driveMaxDownloadBytes)
	if err != nil {
		return "", nil, "", fmt.Errorf("não foi possível transferir “%s”: %w", f.Nome, err)
	}
	if drivePareceHTML(dados) {
		return "", nil, "", fmt.Errorf("“%s” não se pode transferir: confirme que está partilhado com “Qualquer pessoa com a ligação”.", f.Nome)
	}
	h := sha256.Sum256(dados)
	return nome, dados, hex.EncodeToString(h[:]), nil
}

// driveGet faz um GET com cabeçalhos de browser, limite de tamanho e
// verificação do estado HTTP.
func driveGet(client *http.Client, endereco string, limite int64) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, endereco, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", driveUserAgent)
	req.Header.Set("Accept-Language", "pt-PT,pt;q=0.9")
	req.Header.Set("Cache-Control", "no-cache")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("sem ligação à internet: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("o servidor respondeu %d", resp.StatusCode)
	}
	if resp.ContentLength > limite {
		return nil, fmt.Errorf("ficheiro maior do que o permitido")
	}
	corpo, err := io.ReadAll(io.LimitReader(resp.Body, limite+1))
	if err != nil {
		return nil, err
	}
	if int64(len(corpo)) > limite {
		return nil, fmt.Errorf("ficheiro maior do que o permitido")
	}
	return corpo, nil
}

func drivePareceHTML(dados []byte) bool {
	n := len(dados)
	if n > 300 {
		n = 300
	}
	inicio := strings.ToLower(strings.TrimSpace(string(dados[:n])))
	return strings.HasPrefix(inicio, "<html") || strings.HasPrefix(inicio, "<!doctype")
}

// driveSafeName torna um nome seguro para o sistema de ficheiros.
func driveSafeName(nome string) string {
	nome = strings.TrimSpace(nome)
	if nome == "" {
		nome = "ficheiro"
	}
	nome = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`\/:*?"<>|`, r) {
			return '_'
		}
		return r
	}, nome)
	nome = strings.TrimLeft(nome, ".")
	nome = strings.TrimSpace(nome)
	if nome == "" {
		nome = "ficheiro"
	}
	if r := []rune(nome); len(r) > 120 {
		nome = string(r[:120])
	}
	return nome
}

func driveSubSegmentos(sub string) []string {
	partes := strings.FieldsFunc(sub, func(r rune) bool { return r == '/' || r == '\\' })
	out := make([]string, 0, len(partes))
	for _, p := range partes {
		p = strings.TrimSpace(p)
		if p == "" || p == "." || p == ".." {
			continue
		}
		out = append(out, driveSafeName(p))
	}
	return out
}

func (s *Server) driveRaizTransferencias() string {
	return filepath.Join(s.Store.Dir, "Transferencias", "Drive")
}

func (s *Server) driveDestino(sub, nome string) (string, error) {
	raiz := s.driveRaizTransferencias()
	dir := raiz
	for _, seg := range driveSubSegmentos(sub) {
		dir = filepath.Join(dir, seg)
	}
	dest := filepath.Join(dir, driveSafeName(nome))
	if !driveDentroDe(raiz, dest) {
		return "", fmt.Errorf("ficheiro fora da pasta de transferências")
	}
	return dest, nil
}

// driveResolverLocal garante que 'ler' só aceita caminhos dentro de
// Transferências/Drive (protecção contra path traversal).
func (s *Server) driveResolverLocal(caminho string) (string, error) {
	caminho = strings.TrimSpace(caminho)
	if caminho == "" {
		return "", fmt.Errorf("caminho vazio")
	}
	raiz, err := filepath.Abs(s.driveRaizTransferencias())
	if err != nil {
		return "", err
	}
	p := caminho
	if !filepath.IsAbs(p) {
		p = filepath.Join(raiz, p)
	}
	p, err = filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if !driveDentroDe(raiz, p) {
		return "", fmt.Errorf("ficheiro fora da pasta de transferências")
	}

	// Segue ligações simbólicas, quando existem, para impedir que uma ligação
	// dentro da pasta aponte para fora dela.
	if raizReal, err := filepath.EvalSymlinks(raiz); err == nil {
		if pReal, err := filepath.EvalSymlinks(p); err == nil {
			if !driveDentroDe(raizReal, pReal) {
				return "", fmt.Errorf("ficheiro fora da pasta de transferências")
			}
			p = pReal
		}
	}
	return p, nil
}

func driveDentroDe(raiz, caminho string) bool {
	comprar := func(a, b string) bool {
		if runtime.GOOS == "windows" {
			return strings.EqualFold(a, b)
		}
		return a == b
	}
	if comprar(filepath.Clean(raiz), filepath.Clean(caminho)) {
		return true
	}
	rel, err := filepath.Rel(raiz, caminho)
	if err != nil || rel == "." || filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

func driveGravarAtomico(destino string, dados []byte) error {
	if err := os.MkdirAll(filepath.Dir(destino), 0o755); err != nil {
		return err
	}
	parcial := destino + ".parcial"
	if err := os.WriteFile(parcial, dados, 0o644); err != nil {
		return err
	}
	if err := os.Rename(parcial, destino); err != nil {
		// No Windows o rename não substitui um ficheiro existente.
		if runtime.GOOS == "windows" {
			if remErr := os.Remove(destino); remErr == nil {
				if err2 := os.Rename(parcial, destino); err2 == nil {
					return nil
				}
			}
		}
		_ = os.Remove(parcial)
		return err
	}
	return nil
}

func driveLerLimitado(caminho string, limite int64) ([]byte, error) {
	f, err := os.Open(caminho)
	if err != nil {
		return nil, fmt.Errorf("não foi possível ler o ficheiro: %w", err)
	}
	defer f.Close()

	if st, err := f.Stat(); err == nil {
		if st.IsDir() {
			return nil, fmt.Errorf("o caminho é uma pasta, não um ficheiro")
		}
		if st.Size() > limite {
			return nil, fmt.Errorf("ficheiro grande demais")
		}
	}
	dados, err := io.ReadAll(io.LimitReader(f, limite+1))
	if err != nil {
		return nil, fmt.Errorf("não foi possível ler o ficheiro: %w", err)
	}
	if int64(len(dados)) > limite {
		return nil, fmt.Errorf("ficheiro grande demais")
	}
	return dados, nil
}

// driveBytesJSON serializa bytes como array JSON de números. O shim do
// navegador (app/local.js) faz new Uint8Array(r.dados), pelo que uma string
// base64 não serviria.
func driveBytesJSON(dados []byte) json.RawMessage {
	var buf bytes.Buffer
	buf.Grow(len(dados)*3 + 2)
	buf.WriteByte('[')
	for i, b := range dados {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.WriteString(strconv.Itoa(int(b)))
	}
	buf.WriteByte(']')
	return buf.Bytes()
}
