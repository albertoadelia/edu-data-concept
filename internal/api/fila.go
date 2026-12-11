package api

// Fila de escrita para o Google Drive/Apps Script.
//
// No modo web o disco local é apenas uma cópia de trabalho: cada gravação tem
// de ficar confirmada no destino remoto antes de ser dada como garantida. Se o
// destino estiver indisponível (rede em baixo, Apps Script ainda não publicado,
// sem chave), a gravação fica marcada como pendente nesta fila e nunca se
// responde ao utilizador como "gravado no Drive" sem confirmação do servidor.
//
// A fila guarda apenas a chave (coleção + parte), não os dados: na nova
// tentativa relê-se o estado atual da store local, que é sempre a versão mais
// recente. Assim a fila não cresce com o tamanho dos dados e reenviar é
// idempotente (o Apps Script faz upsert por id).

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const filaFicheiro = "fila-drive.json"

type filaItem struct {
	Colecao    string `json:"colecao"`
	Parte      string `json:"parte,omitempty"`
	Em         string `json:"em"`
	Tentativas int    `json:"tentativas,omitempty"`
	Erro       string `json:"erro,omitempty"`
}

type filaDoc struct {
	Pendentes map[string]*filaItem `json:"pendentes"`
}

func (s *Server) filaPath() string { return filepath.Join(s.Store.Dir, filaFicheiro) }

func filaChave(colecao, parte string) string { return colecao + "|" + parte }

func (s *Server) filaLerSemLock() map[string]*filaItem {
	b, err := os.ReadFile(s.filaPath())
	if err != nil {
		return map[string]*filaItem{}
	}
	var doc filaDoc
	if json.Unmarshal(b, &doc) != nil || doc.Pendentes == nil {
		return map[string]*filaItem{}
	}
	return doc.Pendentes
}

func (s *Server) filaGravarSemLock(m map[string]*filaItem) {
	doc := filaDoc{Pendentes: m}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(s.Store.Dir, 0o755)
	_ = os.WriteFile(s.filaPath(), b, 0o644)
}

// filaMarcar regista (ou actualiza) uma chave pendente de envio.
func (s *Server) filaMarcar(colecao, parte string, causa error) {
	s.filaMu.Lock()
	defer s.filaMu.Unlock()
	m := s.filaLerSemLock()
	k := filaChave(colecao, parte)
	it := m[k]
	if it == nil {
		it = &filaItem{Colecao: colecao, Parte: parte}
	}
	if causa != nil {
		it.Erro = causa.Error()
		it.Tentativas++
	}
	it.Em = time.Now().Format(time.RFC3339)
	m[k] = it
	s.filaGravarSemLock(m)
}

// filaRemover retira uma chave já confirmada no destino remoto.
func (s *Server) filaRemover(colecao, parte string) {
	s.filaMu.Lock()
	defer s.filaMu.Unlock()
	m := s.filaLerSemLock()
	k := filaChave(colecao, parte)
	if _, ok := m[k]; !ok {
		return
	}
	delete(m, k)
	s.filaGravarSemLock(m)
}

// filaRemoverColecao limpa todas as partes de uma coleção (usado quando o
// envio confirmado cobre o mapa inteiro).
func (s *Server) filaRemoverColecao(colecao string) {
	s.filaMu.Lock()
	defer s.filaMu.Unlock()
	m := s.filaLerSemLock()
	mudou := false
	for k, it := range m {
		if it.Colecao == colecao {
			delete(m, k)
			mudou = true
		}
	}
	if mudou {
		s.filaGravarSemLock(m)
	}
}

func (s *Server) filaContagem() int {
	s.filaMu.Lock()
	defer s.filaMu.Unlock()
	return len(s.filaLerSemLock())
}

// filaEstado devolve a fila ordenada, pronta para o frontend mostrar.
func (s *Server) filaEstado() map[string]any {
	s.filaMu.Lock()
	m := s.filaLerSemLock()
	s.filaMu.Unlock()
	lista := make([]map[string]any, 0, len(m))
	for _, it := range m {
		item := map[string]any{
			"colecao": it.Colecao, "parte": it.Parte,
			"em": it.Em, "tentativas": it.Tentativas, "erro": it.Erro,
		}
		lista = append(lista, item)
	}
	sort.SliceStable(lista, func(i, j int) bool {
		return asString(lista[i]["em"]) < asString(lista[j]["em"])
	})
	return map[string]any{"ok": true, "n": len(lista), "pendentes": lista}
}

// parteDoID reproduz a divisão por ano usada pela store/frontend.
func parteDoID(id string) string {
	p := id
	if i := strings.IndexByte(p, '_'); i >= 0 {
		p = p[:i]
	}
	var b strings.Builder
	for _, r := range p {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		}
	}
	p = b.String()
	if p == "" {
		p = "outros"
	}
	if len(p) > 20 {
		p = p[:20]
	}
	return p
}

// docsRemotos prepara as linhas que o Apps Script entende a partir do mapa de
// documentos (ou da store, quando dados == nil).
func (s *Server) docsRemotos(colecao, parte string, dados map[string]any) ([]any, error) {
	if dados == nil {
		m, err := s.Store.Load(colecao)
		if err != nil {
			return nil, err
		}
		dados = map[string]any{}
		for id, v := range m {
			if strings.HasPrefix(id, "__") {
				continue
			}
			if parte != "" && parteDoID(id) != parte {
				continue
			}
			dados[id] = v
		}
	}
	rows := make([]any, 0, len(dados))
	ids := make([]string, 0, len(dados))
	for id := range dados {
		if !strings.HasPrefix(id, "__") {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		v := dados[id]
		row := map[string]any{"id": id, "dados": v}
		if m, ok := v.(map[string]any); ok {
			for _, k := range []string{"em", "criado", "dist", "para", "ano", "origem", "autor", "apagado"} {
				if x, ok := m[k]; ok {
					row[k] = x
				}
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// pushRemoto envia uma coleção/parte para o backend de escrita (Apps Script).
// Sem Apps Script configurado devolve erro: nesse caso não há como confirmar
// que os dados chegaram ao Drive.
func (s *Server) pushRemoto(colecao, parte string, dados map[string]any) (int, error) {
	if s.serverTipo() != "apps_script" || s.appsScriptURL() == "" {
		return 0, fmt.Errorf("servidor de escrita (Apps Script) não configurado")
	}
	rows, err := s.docsRemotos(colecao, parte, dados)
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, nil
	}
	res, err := s.appsScriptCall(map[string]any{"op": "push", "colecao": colecao, "arg": rows})
	if err != nil {
		return 0, err
	}
	if ok, _ := res["ok"].(bool); !ok {
		msg := asString(res["erro"])
		if msg == "" {
			msg = "o servidor recusou a gravação"
		}
		return 0, fmt.Errorf("%s", msg)
	}
	return len(rows), nil
}

// registarGravacaoWeb é chamado depois de gravar no disco. A store local é
// sempre a fonte de verdade imediata: nunca se bloqueia a gravação (nem se
// arrisca perder trabalho) por causa da rede.
//
//   - modo web: tenta confirmar já no remoto e, se falhar, deixa a chave na
//     fila e diz ao utilizador que ficou pendente;
//   - modo desktop: a gravação é local e imediata; quando há Apps Script
//     configurado, a chave entra na fila e é enviada em segundo plano.
func (s *Server) registarGravacaoWeb(colecao, parte string, dados map[string]any) map[string]any {
	temRemoto := s.serverTipo() == "apps_script" && s.appsScriptURL() != ""
	if s.Mode != "web" {
		if !temRemoto {
			return map[string]any{"gravado": "local"}
		}
		s.filaMarcar(colecao, parte, nil)
		go s.filaSincronizarFundo()
		return map[string]any{"gravado": "local", "sincronizacao": "em-curso", "fila": s.filaContagem()}
	}
	if !temRemoto {
		s.filaMarcar(colecao, parte, fmt.Errorf("Apps Script ainda não configurado"))
		return map[string]any{
			"gravado":  "local",
			"pendente": true,
			"fila":     s.filaContagem(),
			"aviso":    "Gravado neste computador. O envio para o Google Drive fica pendente até o servidor (Apps Script) estar configurado.",
		}
	}
	n, err := s.pushRemoto(colecao, parte, dados)
	if err != nil {
		s.filaMarcar(colecao, parte, err)
		return map[string]any{
			"gravado":  "local",
			"pendente": true,
			"fila":     s.filaContagem(),
			"aviso":    "Gravado neste computador. O envio para o Google Drive ficou pendente: " + err.Error(),
		}
	}
	if parte == "" {
		s.filaRemoverColecao(colecao)
	} else {
		s.filaRemover(colecao, parte)
	}
	return map[string]any{"gravado": "drive", "enviados": n, "pendente": false, "fila": s.filaContagem()}
}

// filaProcessar tenta reenviar tudo o que está pendente. É chamado pelo
// endpoint /api/drive/op {op:"filaProcessar"} e pode ser repetido sem risco.
func (s *Server) filaProcessar() map[string]any {
	s.filaMu.Lock()
	defer s.filaMu.Unlock()
	m := s.filaLerSemLock()
	if len(m) == 0 {
		return map[string]any{"ok": true, "enviados": 0, "restantes": 0, "erros": []string{}}
	}
	enviados := 0
	erros := []string{}
	for k, it := range m {
		n, err := s.pushRemoto(it.Colecao, it.Parte, nil)
		if err != nil {
			it.Tentativas++
			it.Erro = err.Error()
			it.Em = time.Now().Format(time.RFC3339)
			m[k] = it
			erros = append(erros, k+": "+err.Error())
			continue
		}
		delete(m, k)
		enviados += n
	}
	s.filaGravarSemLock(m)
	return map[string]any{
		"ok": len(erros) == 0, "enviados": enviados,
		"restantes": len(m), "erros": erros,
	}
}

// filaSincronizarFundo corre os envios pendentes sem bloquear o utilizador.
// Várias gravações seguidas não lançam vários envios simultâneos: quem chega
// depois espera e volta a tentar o que tiver ficado para trás.
func (s *Server) filaSincronizarFundo() {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	for i := 0; i < 3; i++ {
		resp := s.filaProcessar()
		if asFloat(resp["restantes"]) == 0 {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}
