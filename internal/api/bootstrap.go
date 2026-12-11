package api

// Bootstrap dos dados operacionais a partir do Google Drive.
//
// O programa pode arrancar sem dados (instalação nova, pasta vazia). Nesse
// caso, e se houver uma pasta de sincronização configurada, o utilizador pode
// puxar tudo de uma vez: o Drive guarda um retrato (snapshot) por coleção e por
// parte de ano, em JSON, com a mesma forma que a store local usa.
//
// Layout reconhecido (o manifesto é opcional):
//
//	manifest.json
//	colecoes/escolas.json          -> coleção inteira
//	colecoes/utilizadores.json
//	partes/fichas/2024.json        -> parte de ano
//	partes/alfa/2024.json
//	partes/resumo/2024.json
//	config/metas.json              -> documento da coleção config
//	config/mapas.json
//	escolas.json                   -> compatibilidade: coleção na raiz
//
// A leitura usa a pasta pública (embeddedfolderview + download), sem OAuth.
// Nada é aplicado sem ser JSON válido; cada coleção/parte é gravada de forma
// atómica pela store. No fim fica um marcador local para não repetir o
// bootstrap a cada arranque.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"edudata/internal/store"
	"edudata/internal/version"
)

const bootstrapMarkerName = ".bootstrap_concluido"

// configDeny são documentos locais que o Drive nunca deve sobrepor durante o
// bootstrap: identificam esta instalação, a sessão e o estado de migração.
var configDeny = map[string]bool{
	"instalacao": true, "online": true, "sessao": true,
	"baseRemovida": true, "vazio": true, "rejeitados": true,
	"envioPacote": true, "pacotesImportados": true, "pastaDrive": true,
	"codigosAnterior": true, "populacaoAnterior": true, "ficheirosBase": true,
}

func (s *Server) bootstrapMarcador() string {
	return filepath.Join(s.Store.Dir, bootstrapMarkerName)
}

// drivePastaConfig devolve a ligação e o ID da pasta configurada pela DPE
// (documento config/pastaDrive) ou, como recurso, a pasta do ficheiro de
// configuração do programa (EDUDATA_DRIVE_FOLDER / config.json).
func (s *Server) drivePastaConfig() (link, id string) {
	cfg, _ := s.Store.Load("config")
	if pd, ok := cfg["pastaDrive"].(map[string]any); ok {
		link = strings.TrimSpace(asString(pd["link"]))
		id = driveFolderID(link)
		if id == "" {
			id = driveFolderID(strings.TrimSpace(asString(pd["id"])))
		}
	}
	if id == "" {
		link = strings.TrimSpace(s.AppCfg.DriveFolder)
		id = driveFolderID(link)
	}
	return link, id
}

// dadosLocaisVazios: não há utilizadores nem dados operacionais nesta pasta.
func (s *Server) dadosLocaisVazios() bool {
	for _, c := range []string{"utilizadores", "escolas", "centros", "fichas", "alfa", "resumo"} {
		m, err := s.Store.Load(c)
		if err != nil {
			continue
		}
		for k, v := range m {
			if strings.HasPrefix(k, "__") || v == nil {
				continue
			}
			return false
		}
	}
	return true
}

// bootstrapEstado diz ao frontend se deve mostrar o ecrã de primeira
// utilização e se há uma pasta do Drive pronta a usar.
func (s *Server) bootstrapEstado() map[string]any {
	marcador := false
	if _, err := os.Stat(s.bootstrapMarcador()); err == nil {
		marcador = true
	}
	cfg, _ := s.Store.Load("config")
	boot, _ := cfg["bootstrap"].(map[string]any)
	concluido := marcador
	if b, ok := boot["bootstrapConcluido"].(bool); ok && b {
		concluido = true
	}
	_, id := s.drivePastaConfig()
	return map[string]any{
		"modo":               s.Mode,
		"bootstrapConcluido": concluido,
		"semDadosLocal":      !concluido && s.dadosLocaisVazios(),
		"driveConfigurado":   id != "",
		"pastaId":            id,
		"pasta":              s.Store.Dir,
		"marcador":           s.bootstrapMarcador(),
		"meta":               boot,
		"versaoApp":          version.Number,
	}
}

// segmentosDrive normaliza um caminho vindo da listagem do Drive e devolve os
// segmentos a partir de "colecoes", "partes" ou "config", quando existirem.
func segmentosDrive(caminho string) []string {
	p := strings.ReplaceAll(strings.TrimSpace(caminho), "\\", "/")
	partes := []string{}
	for _, x := range strings.Split(p, "/") {
		x = strings.TrimSpace(x)
		if x != "" && x != "." && x != ".." {
			partes = append(partes, x)
		}
	}
	for i, x := range partes {
		switch strings.ToLower(x) {
		case "colecoes", "partes", "config":
			return partes[i:]
		}
	}
	return partes
}

// mergeConfigDocs aplica só os documentos de configuração permitidos (metas,
// mapas, códigos, publicação…) sem tocar na instalação local.
func (s *Server) mergeConfigDocs(docs map[string]any) int {
	cfg, _ := s.Store.Load("config")
	if cfg == nil {
		cfg = map[string]any{}
	}
	n := 0
	for k, v := range docs {
		if strings.HasPrefix(k, "__") || configDeny[k] || strings.HasPrefix(k, "sessao") {
			continue
		}
		cfg[k] = v
		n++
	}
	if n > 0 {
		_ = s.Store.Save("config", cfg)
	}
	return n
}

// pacoteBasePreferido escolhe, entre os pacotes .edudata/.educdados da pasta,
// o que tem maior probabilidade de ser a base oficial (nome com “Dados_Base”
// ou “Base”), desempatando pelo nome mais recente.
func pacoteBasePreferido(pacotes []driveFile) *driveFile {
	if len(pacotes) == 0 {
		return nil
	}
	peso := func(n string) int {
		n = strings.ToLower(n)
		p := 0
		if strings.Contains(n, "dados_base") || strings.Contains(n, "base") {
			p += 2
		}
		if strings.Contains(n, "educstat") || strings.Contains(n, "edudata") {
			p++
		}
		return p
	}
	ordenado := append([]driveFile(nil), pacotes...)
	sort.SliceStable(ordenado, func(i, j int) bool {
		pi, pj := peso(ordenado[i].Nome), peso(ordenado[j].Nome)
		if pi != pj {
			return pi > pj
		}
		return ordenado[i].Nome > ordenado[j].Nome
	})
	return &ordenado[0]
}

func (s *Server) bootstrapContar(c string) int {
	m, err := s.Store.Load(c)
	if err != nil {
		return 0
	}
	n := 0
	for k := range m {
		if !strings.HasPrefix(k, "__") {
			n++
		}
	}
	return n
}

// bootstrapPuxar descarrega e aplica o retrato do Drive. É chamado por
// POST /api/dados/op {op:"bootstrapPuxar"}.
func (s *Server) bootstrapPuxar(w http.ResponseWriter, a any) {
	var arg struct {
		Forcar bool   `json:"forcar"`
		Fonte  string `json:"fonte"`
	}
	if m, ok := a.(map[string]any); ok {
		arg.Forcar, _ = m["forcar"].(bool)
		arg.Fonte = strings.TrimSpace(asString(m["fonte"]))
	}
	_ = arg.Fonte

	s.bootstrapMu.Lock()
	defer s.bootstrapMu.Unlock()

	inicio := time.Now()
	link, id := s.drivePastaConfig()
	if id == "" {
		writeJSON(w, 200, map[string]any{
			"ok":   false,
			"erro": "Não há pasta do Google Drive configurada. Em Administração > Sincronização, indique a ligação da pasta (partilhada com “Qualquer pessoa com a ligação”).",
		})
		return
	}
	_ = link

	ficheiros, err := s.driveListar(id)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error(), "pastaId": id})
		return
	}

	contagem := map[string]int{}
	var manifest map[string]any
	cursor := ""
	aplicados := 0
	ignorados := []string{}
	erros := []string{}
	pacotesBase := []driveFile{}

	for _, f := range ficheiros {
		seg := segmentosDrive(f.Caminho)
		if len(seg) == 0 {
			continue
		}
		base := strings.ToLower(seg[len(seg)-1])
		if strings.HasSuffix(base, ".edudata") || strings.HasSuffix(base, ".educdados") {
			pacotesBase = append(pacotesBase, f)
			continue
		}
		if !strings.HasSuffix(base, ".json") || f.Tipo == "folha" {
			ignorados = append(ignorados, f.Caminho)
			continue
		}
		nome, dados, soma, err := driveObterFicheiro(driveFileArg{ID: f.ID, Nome: f.Nome, Sub: f.Sub, Tipo: f.Tipo})
		if err != nil {
			erros = append(erros, fmt.Sprintf("%s: %v", f.Caminho, err))
			continue
		}
		_ = soma
		nome = driveSafeName(nome)

		if base == "manifest.json" {
			var mm map[string]any
			if json.Unmarshal(dados, &mm) == nil {
				manifest = mm
				cursor = strings.TrimSpace(asString(mm["cursor"]))
				if cursor == "" {
					cursor = strings.TrimSpace(asString(mm["geradoEm"]))
				}
			}
			continue
		}

		var m map[string]any
		if err := json.Unmarshal(dados, &m); err != nil {
			erros = append(erros, fmt.Sprintf("%s: JSON inválido", f.Caminho))
			continue
		}

		// colecoes/<c>.json
		if len(seg) >= 2 && strings.EqualFold(seg[0], "colecoes") {
			c := strings.TrimSuffix(strings.ToLower(seg[len(seg)-1]), ".json")
			if !store.Collections[c] {
				erros = append(erros, fmt.Sprintf("%s: coleção desconhecida", f.Caminho))
				continue
			}
			if c == "config" {
				if n := s.mergeConfigDocs(m); n > 0 {
					contagem["config"] += n
					aplicados += n
				}
				continue
			}
			if err := s.Store.Save(c, m); err != nil {
				erros = append(erros, fmt.Sprintf("%s: %v", f.Caminho, err))
				continue
			}
			contagem[c] += len(m)
			aplicados++
			continue
		}

		// partes/<c>/<parte>.json
		if len(seg) >= 3 && strings.EqualFold(seg[0], "partes") {
			c := strings.ToLower(seg[1])
			parte := strings.TrimSuffix(strings.ToLower(seg[2]), ".json")
			if !store.Partidas[c] {
				erros = append(erros, fmt.Sprintf("%s: coleção sem partes", f.Caminho))
				continue
			}
			if err := s.Store.SavePart(c, parte, m); err != nil {
				erros = append(erros, fmt.Sprintf("%s: %v", f.Caminho, err))
				continue
			}
			contagem[c+" "+parte] += len(m)
			aplicados++
			continue
		}

		// config/<documento>.json
		if len(seg) >= 2 && strings.EqualFold(seg[0], "config") {
			doc := strings.TrimSuffix(seg[len(seg)-1], ".json")
			if configDeny[doc] || strings.HasPrefix(doc, "sessao") {
				ignorados = append(ignorados, f.Caminho)
				continue
			}
			if n := s.mergeConfigDocs(map[string]any{doc: m}); n > 0 {
				contagem["config"] += n
				aplicados++
			}
			continue
		}

		// compatibilidade: <c>.json na raiz da pasta
		if len(seg) == 1 {
			c := strings.TrimSuffix(base, ".json")
			if !store.Collections[c] {
				ignorados = append(ignorados, f.Caminho)
				continue
			}
			if c == "config" {
				if n := s.mergeConfigDocs(m); n > 0 {
					contagem["config"] += n
					aplicados += n
				}
				continue
			}
			if err := s.Store.Save(c, m); err != nil {
				erros = append(erros, fmt.Sprintf("%s: %v", f.Caminho, err))
				continue
			}
			contagem[c] += len(m)
			aplicados++
			continue
		}

		ignorados = append(ignorados, nome)
	}

	// Sem dados de base instalados, aproveita o primeiro arranque para instalar
	// o pacote .edudata que estiver na pasta (a base histórica também vem do
	// Drive, como o resto).
	if !s.dadosBasePronto() {
		if pac := pacoteBasePreferido(pacotesBase); pac != nil {
			nm, dados, _, err := driveObterFicheiro(driveFileArg{ID: pac.ID, Nome: pac.Nome, Sub: pac.Sub, Tipo: pac.Tipo})
			if err != nil {
				erros = append(erros, fmt.Sprintf("%s: %v", pac.Caminho, err))
			} else {
				r, err := s.instalarPacoteDados(dados, "Google Drive")
				if err != nil {
					erros = append(erros, fmt.Sprintf("%s: %v", nm, err))
				} else {
					contagem["base"] = int(asFloat(r["ficheiros"]))
					aplicados++
				}
			}
		}
	}

	if aplicados == 0 {
		writeJSON(w, 200, map[string]any{
			"ok":         false,
			"erro":       "A pasta não tem dados reconhecidos (manifest.json, colecoes/…, partes/… ou um pacote .edudata). Confirme que a pasta é a dos dados do sistema e está partilhada com “Qualquer pessoa com a ligação”.",
			"pastaId":    id,
			"ficheiros":  len(ficheiros),
			"erros":      erros,
			"ignorados":  ignorados,
			"duracaoMs":  time.Since(inicio).Milliseconds(),
		})
		return
	}

	now := time.Now().Format(time.RFC3339)
	if cursor == "" {
		cursor = now
	}
	meta := map[string]any{
		"bootstrapConcluido": true,
		"em":                 now,
		"origem":             "drive",
		"pastaId":            id,
		"cursor":             cursor,
		"versaoApp":          version.Number,
		"colecoes":           contagem,
		"ficheiros":          aplicados,
	}
	if manifest != nil {
		meta["manifestEm"] = manifest["geradoEm"]
		meta["manifestVersao"] = manifest["versaoApp"]
	}

	cfg, _ := s.Store.Load("config")
	if cfg == nil {
		cfg = map[string]any{}
	}
	cfg["bootstrap"] = meta
	// o cursor inicial evita que a primeira sincronização volte a pedir tudo
	if on, ok := cfg["online"].(map[string]any); ok && on != nil {
		if strings.TrimSpace(asString(on["lastPull"])) == "" && !arg.Forcar {
			on["lastPull"] = cursor
			on["campoPull"] = "em"
		}
	}
	_ = s.Store.Save("config", cfg)
	if b, err := json.MarshalIndent(meta, "", "  "); err == nil {
		_ = os.WriteFile(s.bootstrapMarcador(), b, 0o644)
	}

	writeJSON(w, 200, map[string]any{
		"ok":         true,
		"versao":     version.Number,
		"ficheiros":  aplicados,
		"colecoes":   contagem,
		"cursor":     cursor,
		"pastaId":    id,
		"ignorados":  ignorados,
		"erros":      erros,
		"duracaoMs":  time.Since(inicio).Milliseconds(),
	})
}
