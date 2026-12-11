package api

// Assistente do EduData Concept (Google Gemini).
//
// O assistente vive no servidor Go para guardar a chave fora do HTML e para
// poder juntar um resumo dos dados reais do sistema. A configuração fica no
// documento config/ia (coleção "config"), pelo que acompanha o resto das
// definições e é sincronizada com o Google Drive. A chave nunca volta ao
// frontend em claro: o estado só revela se existe e os últimos quatro
// caracteres.
//
// Vários agentes partilham o mesmo motor Gemini, cada um com instruções
// próprias. Além dos agentes incluídos, o utilizador pode criar os seus.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"edudata/internal/version"
)

const (
	iaModeloPadrao = "gemini-2.5-flash"
	iaMaxMensagens = 30
	iaMaxTexto     = 16000
	iaMaxAgentes   = 24
)

var iaModelos = []string{
	"gemini-2.5-flash",
	"gemini-2.5-flash-lite",
	"gemini-2.5-pro",
	"gemini-2.0-flash",
}

var iaModeloRe = regexp.MustCompile(`^[a-zA-Z0-9._-]{3,80}$`)

type agenteIA struct {
	ID            string `json:"id"`
	Nome          string `json:"nome"`
	Descricao     string `json:"descricao,omitempty"`
	Instrucoes    string `json:"instrucoes"`
	Contexto      bool   `json:"contexto"`
	Personalizado bool   `json:"personalizado,omitempty"`
}

type iaMensagem struct {
	Papel string `json:"papel"`
	Texto string `json:"texto"`
}

type iaArgs struct {
	Chave         string       `json:"chave"`
	LimparChave   bool         `json:"limparChave"`
	Modelo        string       `json:"modelo"`
	Temperatura   *float64     `json:"temperatura"`
	Agentes       []agenteIA   `json:"agentes"`
	Agente        string       `json:"agente"`
	Mensagens     []iaMensagem `json:"mensagens"`
	ContextoExtra string       `json:"contextoExtra"`
}

var iaHTTP = &http.Client{Timeout: 90 * time.Second}

// ---------------------------------------------------------------- agentes --

func agentesIABase() []agenteIA {
	return []agenteIA{
		{
			ID:         "assistente",
			Nome:       "Assistente EduData",
			Descricao:  "Ajuda a usar o programa: entrar, lançar mapas, sincronizar, tirar cópias e encontrar cada ecrã.",
			Instrucoes: "És o assistente principal do EduData Concept, o sistema de estatística da educação da Direcção Provincial da Educação de Tete, em Moçambique. Ajudas técnicos e gestores a usar o programa. Explica em passos curtos e diz sempre onde clicar (por exemplo: Lançar > Mapas, Administração > Dados e cópias, Administração > Sincronização). Nunca inventes nomes de menus que não conheças; se não tiveres a certeza, propõe verificar no ecrã indicado. Não alteras dados: apenas orientas. Se te pedirem para corrigir números, explica que a correcção é feita no mapa da escola e que fica registada no histórico. Responde em português de Portugal/Moçambique, de forma clara e prática.",
			Contexto:   true,
		},
		{
			ID:         "dados",
			Nome:       "Analista de dados",
			Descricao:  "Interpreta indicadores, compara anos e distritos e sugere análises a partir dos dados do sistema.",
			Instrucoes: "És analista de estatísticas da educação. Ajudas a interpretar matrícula, cobertura, aproveitamento escolar e pedagógico, reprovação, desistência, repetência, professores, turmas e infra-estruturas. Distingue sempre aproveitamento escolar (aprovados ÷ matriculados no início) de aproveitamento pedagógico (aprovados ÷ avaliados). Usa apenas os números que estiverem no resumo de dados fornecido; se faltar um valor, diz o que é preciso calcular e em que ecrã. Não estimes números por tua iniciativa. Quando fizer sentido, sugere uma pergunta de análise concreta com o indicador, o ano e o distrito. Responde de forma estruturada, com tópicos curtos.",
			Contexto:   true,
		},
		{
			ID:         "relatorios",
			Nome:       "Redactor de relatórios",
			Descricao:  "Escreve sínteses, notas técnicas e textos de brochura a partir dos dados e do estilo do programa.",
			Instrucoes: "És redactor técnico da DPE Tete. Escreves em português de Portugal/Moçambique, com frases curtas e tom institucional. Ajudas a preparar sínteses executivas, notas metodológicas, legendas e textos de brochura. Usa os números do resumo fornecido; onde faltar um número escreve um marcador como [N.º de alunos] em vez de inventar. Nunca atribuas os dados a outra fonte que não o EduData Concept, o levantamento de 3 de Março e o fim do ano, e as projecções do INE quando for o caso. Mantém a terminologia oficial: Ensino Primário, ESG 1.º Ciclo, ESG 2.º Ciclo, Alfabetização e EPJA. Indica no fim que os valores devem ser confirmados no sistema antes da publicação.",
			Contexto:   true,
		},
		{
			ID:         "qualidade",
			Nome:       "Revisor de qualidade",
			Descricao:  "Detecta incoerências prováveis e propõe uma lista de verificação antes de publicar os dados.",
			Instrucoes: "És revisor de qualidade de dados educacionais. Ajudas a encontrar incoerências prováveis: alunos por classe, professores por turno, turmas sem professor, aproveitamento impossível, desistências maiores do que matrícula, anos sem mapas e distritos com cobertura baixa. Usa o resumo fornecido e faz perguntas de verificação. Não declares que um dado está errado sem explicar o critério; apresenta suspeitas como 'verificar'. Organiza a resposta em: (1) sinais de alerta, (2) o que confirmar no sistema, (3) prioridade. Não alteras dados.",
			Contexto:   true,
		},
		{
			ID:         "formador",
			Nome:       "Formador de indicadores",
			Descricao:  "Explica indicadores e faz perguntas de treino para a equipa aprender a ler os números.",
			Instrucoes: "És formador da equipa de estatística. Explicas cada indicador com a fórmula, um exemplo simples e o cuidado a ter na leitura. No fim de cada explicação podes fazer uma pergunta de escolha múltipla curta para confirmar a compreensão. Não precisas de dados reais para esta função. Sê encorajador e usa linguagem acessível. Responde em português de Portugal/Moçambique.",
			Contexto:   false,
		},
	}
}

// iaDoc lê o documento config/ia da store local.
func (s *Server) iaDoc() (map[string]any, bool) {
	cfg, err := s.Store.Load("config")
	if err != nil || cfg == nil {
		return map[string]any{}, false
	}
	m, _ := cfg["ia"].(map[string]any)
	if m == nil {
		return map[string]any{}, false
	}
	return m, true
}

func (s *Server) iaAgentes() []agenteIA {
	lista := agentesIABase()
	vistos := map[string]bool{}
	for _, a := range lista {
		vistos[a.ID] = true
	}
	doc, _ := s.iaDoc()
	arr, _ := doc["agentes"].([]any)
	for _, v := range arr {
		m, _ := v.(map[string]any)
		if m == nil {
			continue
		}
		id := strings.TrimSpace(asString(m["id"]))
		nome := strings.TrimSpace(asString(m["nome"]))
		ins := strings.TrimSpace(asString(m["instrucoes"]))
		if id == "" || nome == "" || ins == "" || vistos[id] || len(lista) >= iaMaxAgentes {
			continue
		}
		vistos[id] = true
		lista = append(lista, agenteIA{
			ID:            id,
			Nome:          nome,
			Descricao:     strings.TrimSpace(asString(m["descricao"])),
			Instrucoes:    ins,
			Contexto:      m["contexto"] != false,
			Personalizado: true,
		})
	}
	return lista
}

func (s *Server) iaAgente(id string) agenteIA {
	lista := s.iaAgentes()
	if id == "" {
		return lista[0]
	}
	for _, a := range lista {
		if a.ID == id {
			return a
		}
	}
	return lista[0]
}

// ------------------------------------------------------------- configuração --

func iaChaveAmbiente() string {
	for _, k := range []string{"GEMINI_API_KEY", "EDUDATA_GEMINI_KEY", "GOOGLE_API_KEY"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

// iaChave devolve a chave efetiva e a origem (ambiente|config).
func (s *Server) iaChave() (string, string) {
	if v := iaChaveAmbiente(); v != "" {
		return v, "ambiente"
	}
	doc, _ := s.iaDoc()
	return strings.TrimSpace(asString(doc["chave"])), "config"
}

func (s *Server) iaModelo() string {
	doc, _ := s.iaDoc()
	m := strings.TrimSpace(asString(doc["modelo"]))
	if m == "" || !iaModeloRe.MatchString(m) {
		m = iaModeloPadrao
	}
	return m
}

func (s *Server) iaTemperatura() float64 {
	doc, _ := s.iaDoc()
	if v, ok := doc["temperatura"]; ok {
		f := asFloat(v)
		if f >= 0 && f <= 1.5 {
			return f
		}
	}
	return 0.4
}

func fimDaChave(k string) string {
	k = strings.TrimSpace(k)
	if len(k) <= 4 {
		return ""
	}
	return k[len(k)-4:]
}

func (s *Server) iaEstado() map[string]any {
	_, temDoc := s.iaDoc()
	modelo := s.iaModelo()
	chave, fonte := s.iaChave()
	agentes := s.iaAgentes()
	lista := make([]map[string]any, 0, len(agentes))
	for _, a := range agentes {
		item := map[string]any{
			"id": a.ID, "nome": a.Nome, "descricao": a.Descricao,
			"contexto": a.Contexto, "personalizado": a.Personalizado,
		}
		// As instruções só são devolvidas para os agentes criados pelo
		// utilizador, porque é ele que as edita. As dos agentes incluídos
		// ficam no servidor.
		if a.Personalizado {
			item["instrucoes"] = a.Instrucoes
		}
		lista = append(lista, item)
	}
	return map[string]any{
		"ok":          true,
		"fornecedor":  "gemini",
		"modelo":      modelo,
		"modelos":     iaModelos,
		"temperatura": s.iaTemperatura(),
		"temChave":    chave != "",
		"chaveFim":    fimDaChave(chave),
		"fonte":       fonte,
		"configurado": temDoc,
		"agentes":     lista,
	}
}

func (s *Server) iaGuardarConfig(doc map[string]any) error {
	cfg, err := s.Store.Load("config")
	if err != nil {
		cfg = map[string]any{}
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	cfg["ia"] = doc
	return s.Store.Save("config", cfg)
}

// iaConfigurar aplica as alterações vindas do painel do assistente.
func (s *Server) iaConfigurar(a iaArgs) map[string]any {
	doc, _ := s.iaDoc()
	novo := map[string]any{}
	for k, v := range doc {
		novo[k] = v
	}
	novo["fornecedor"] = "gemini"
	if a.LimparChave {
		delete(novo, "chave")
	} else if strings.TrimSpace(a.Chave) != "" {
		chave := strings.TrimSpace(a.Chave)
		if len(chave) < 20 || len(chave) > 300 {
			return map[string]any{"ok": false, "erro": "A chave do Gemini parece inválida. Copie-a de novo do Google AI Studio."}
		}
		novo["chave"] = chave
	}
	if m := strings.TrimSpace(a.Modelo); m != "" {
		if !iaModeloRe.MatchString(m) {
			return map[string]any{"ok": false, "erro": "Modelo inválido."}
		}
		novo["modelo"] = m
	}
	if a.Temperatura != nil {
		t := *a.Temperatura
		if t < 0 {
			t = 0
		}
		if t > 1.5 {
			t = 1.5
		}
		novo["temperatura"] = t
	}
	if a.Agentes != nil {
		limpos := make([]any, 0, len(a.Agentes))
		vistos := map[string]bool{}
		for _, ag := range a.Agentes {
			if len(limpos) >= iaMaxAgentes {
				break
			}
			nome := strings.TrimSpace(ag.Nome)
			ins := strings.TrimSpace(ag.Instrucoes)
			if nome == "" || ins == "" {
				continue
			}
			id := strings.TrimSpace(ag.ID)
			if id == "" || !regexp.MustCompile(`^[a-zA-Z0-9_-]{1,48}$`).MatchString(id) {
				id = fmt.Sprintf("custom_%d", time.Now().UnixNano())
			}
			if vistos[id] {
				id = fmt.Sprintf("custom_%d", time.Now().UnixNano())
			}
			vistos[id] = true
			if len([]rune(nome)) > 60 {
				nome = string([]rune(nome)[:60])
			}
			if len([]rune(ins)) > 8000 {
				ins = string([]rune(ins)[:8000])
			}
			desc := strings.TrimSpace(ag.Descricao)
			if len([]rune(desc)) > 240 {
				desc = string([]rune(desc)[:240])
			}
			limpos = append(limpos, map[string]any{
				"id": id, "nome": nome, "descricao": desc,
				"instrucoes": ins, "contexto": ag.Contexto,
			})
		}
		novo["agentes"] = limpos
	}
	novo["em"] = time.Now().Format(time.RFC3339)
	if err := s.iaGuardarConfig(novo); err != nil {
		return map[string]any{"ok": false, "erro": "Não foi possível gravar a configuração: " + err.Error()}
	}
	resp := s.iaEstado()
	// A configuração é uma definição: segue para o Google Drive como as restantes.
	for k, v := range s.registarGravacaoWeb("config", "", nil) {
		if _, existe := resp[k]; !existe {
			resp[k] = v
		}
	}
	return resp
}

// -------------------------------------------------------- resumo dos dados --

func (s *Server) iaContexto() string {
	s.iaCtxMu.Lock()
	defer s.iaCtxMu.Unlock()
	if s.iaCtxCache != "" && time.Since(s.iaCtxEm) < 60*time.Second {
		return s.iaCtxCache
	}

	var b strings.Builder
	linha := func(f string, v ...any) { fmt.Fprintf(&b, f+"\n", v...) }
	linha("Programa: EduData Concept %s (Go), estatística da educação da Província de Tete, Moçambique.", version.Number)
	linha("Modo de execução: %s. Pasta de dados local: %s.", s.Mode, s.Store.Dir)
	_, pastaID := s.drivePastaConfig()
	if pastaID != "" {
		linha("Pasta do Google Drive configurada: sim.")
	} else {
		linha("Pasta do Google Drive configurada: não.")
	}
	linha("Destino de sincronização: %s. Gravações pendentes para o Drive: %d.", s.serverTipo(), s.filaContagem())

	cols := []string{"fichas", "resumo", "escolas", "alfa", "centros", "utilizadores", "config", "registo", "mensagens", "populacao", "conflitos"}
	contagens := map[string]int{}
	for _, c := range cols {
		m, err := s.Store.Load(c)
		if err != nil || m == nil {
			continue
		}
		n := 0
		for k := range m {
			if !strings.HasPrefix(k, "__") {
				n++
			}
		}
		contagens[c] = n
	}
	linha("Registos por colecção: fichas=%d, resumo=%d, escolas=%d, alfa=%d, centros=%d, utilizadores=%d, config=%d, registo=%d, mensagens=%d, populacao=%d, conflitos=%d.",
		contagens["fichas"], contagens["resumo"], contagens["escolas"], contagens["alfa"], contagens["centros"],
		contagens["utilizadores"], contagens["config"], contagens["registo"], contagens["mensagens"],
		contagens["populacao"], contagens["conflitos"])

	// Fichas por ano e cobertura por distrito (só contagens, sem dados pessoais).
	if m, err := s.Store.Load("fichas"); err == nil && len(m) > 0 {
		porAno := map[string]int{}
		for id := range m {
			if strings.HasPrefix(id, "__") {
				continue
			}
			ano := id
			if i := strings.IndexByte(ano, '_'); i > 0 {
				ano = ano[:i]
			}
			if len(ano) == 4 {
				porAno[ano]++
			}
		}
		anos := make([]string, 0, len(porAno))
		for a := range porAno {
			anos = append(anos, a)
		}
		sort.Strings(anos)
		if len(anos) > 24 {
			anos = anos[len(anos)-24:]
		}
		partes := make([]string, 0, len(anos))
		for _, a := range anos {
			partes = append(partes, a+"="+fmt.Sprint(porAno[a]))
		}
		linha("Fichas por ano (ano=n.º de mapas): %s.", strings.Join(partes, ", "))
	}
	if m, err := s.Store.Load("escolas"); err == nil && len(m) > 0 {
		porDist := map[string]int{}
		for id, v := range m {
			if strings.HasPrefix(id, "__") {
				continue
			}
			vm, _ := v.(map[string]any)
			d := asString(vm["dist"])
			if d == "" {
				d = "?"
			}
			porDist[d]++
		}
		ds := make([]string, 0, len(porDist))
		for d := range porDist {
			ds = append(ds, d)
		}
		sort.Strings(ds)
		partes := make([]string, 0, len(ds))
		for _, d := range ds {
			partes = append(partes, d+"="+fmt.Sprint(porDist[d]))
		}
		linha("Escolas por distrito (código=n.º): %s.", strings.Join(partes, ", "))
	}
	if m, err := s.Store.Load("utilizadores"); err == nil && len(m) > 0 {
		activos, admins := 0, 0
		for id, v := range m {
			if strings.HasPrefix(id, "__") {
				continue
			}
			vm, _ := v.(map[string]any)
			if vm["activo"] != false {
				activos++
			}
			if asFloat(vm["perfil"]) >= 3 {
				admins++
			}
		}
		linha("Contas: %d activas, %d administradoras (não são mostrados nomes nem palavras-passe).", activos, admins)
	}
	if m, err := s.Store.Load("config"); err == nil && len(m) > 0 {
		chaves := make([]string, 0, len(m))
		for k := range m {
			if strings.HasPrefix(k, "__") || k == "ia" || k == "acesso" || strings.HasPrefix(k, "recibo_") {
				continue
			}
			chaves = append(chaves, k)
		}
		sort.Strings(chaves)
		if len(chaves) > 40 {
			chaves = chaves[:40]
		}
		linha("Definições existentes (nomes dos documentos config/*): %s.", strings.Join(chaves, ", "))
		if inst, ok := m["instalacao"].(map[string]any); ok {
			linha("Instalação: papel=%s, distrito=%s.", asString(inst["papel"]), asString(inst["dist"]))
		}
	}
	b.WriteString("Os dados pessoais, palavras-passe e chaves não fazem parte deste resumo. Não tens acesso a registos individuais; só a contagens.\n")

	out := b.String()
	if len(out) > 9000 {
		out = out[:9000] + "\n(resumo truncado)\n"
	}
	s.iaCtxCache = out
	s.iaCtxEm = time.Now()
	return out
}

// ------------------------------------------------------------------ Gemini --

func (s *Server) geminiGerar(chave, modelo string, sistema string, msgs []iaMensagem) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("EDUDATA_GEMINI_BASE")), "/")
	if base == "" {
		base = "https://generativelanguage.googleapis.com/v1beta"
	}
	endereco := base + "/models/" + url.PathEscape(modelo) + ":generateContent?key=" + url.QueryEscape(chave)

	contents := make([]map[string]any, 0, len(msgs))
	for _, m := range msgs {
		texto := strings.TrimSpace(m.Texto)
		if texto == "" {
			continue
		}
		papel := "user"
		switch strings.ToLower(strings.TrimSpace(m.Papel)) {
		case "assistant", "model", "assistente", "ia":
			papel = "model"
		}
		if len([]rune(texto)) > iaMaxTexto {
			texto = string([]rune(texto)[:iaMaxTexto])
		}
		contents = append(contents, map[string]any{
			"role":  papel,
			"parts": []map[string]any{{"text": texto}},
		})
	}
	if len(contents) == 0 {
		return "", fmt.Errorf("não há nenhuma mensagem para enviar")
	}
	// O Gemini exige que a conversa comece por um turno do utilizador.
	if contents[0]["role"] != "user" {
		contents = append([]map[string]any{{"role": "user", "parts": []map[string]any{{"text": "Continua a conversa anterior."}}}}, contents...)
	}

	corpo := map[string]any{
		"system_instruction": map[string]any{"parts": []map[string]any{{"text": sistema}}},
		"contents":           contents,
		"generationConfig": map[string]any{
			"temperature":     s.iaTemperatura(),
			"topP":            0.95,
			"maxOutputTokens": 2048,
		},
	}
	b, _ := json.Marshal(corpo)
	req, err := http.NewRequest(http.MethodPost, endereco, bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := iaHTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("sem ligação ao Gemini: %v", err)
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))

	var envelope struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
		PromptFeedback struct {
			BlockReason string `json:"blockReason"`
		} `json:"promptFeedback"`
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Status  string `json:"status"`
		} `json:"error"`
	}
	_ = json.Unmarshal(rb, &envelope)

	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(envelope.Error.Message)
		if msg == "" {
			msg = strings.TrimSpace(string(rb))
			if len(msg) > 400 {
				msg = msg[:400]
			}
		}
		switch resp.StatusCode {
		case http.StatusBadRequest:
			return "", fmt.Errorf("o Gemini recusou o pedido (400). Verifique o modelo e a chave. %s", msg)
		case http.StatusUnauthorized, http.StatusForbidden:
			return "", fmt.Errorf("chave do Gemini inválida ou sem permissão. Crie uma chave gratuita em aistudio.google.com/apikey. %s", msg)
		case http.StatusTooManyRequests:
			return "", fmt.Errorf("limite gratuito do Gemini atingido. Aguarde um pouco e tente outra vez. %s", msg)
		default:
			if resp.StatusCode >= 500 {
				return "", fmt.Errorf("o serviço Gemini está indisponível (HTTP %d). Tente mais tarde. %s", resp.StatusCode, msg)
			}
			return "", fmt.Errorf("o Gemini respondeu HTTP %d: %s", resp.StatusCode, msg)
		}
	}

	var partes []string
	for _, c := range envelope.Candidates {
		for _, p := range c.Content.Parts {
			if t := strings.TrimSpace(p.Text); t != "" {
				partes = append(partes, t)
			}
		}
	}
	texto := strings.TrimSpace(strings.Join(partes, "\n\n"))
	if texto == "" {
		motivo := strings.TrimSpace(envelope.PromptFeedback.BlockReason)
		if motivo == "" && len(envelope.Candidates) > 0 {
			motivo = strings.TrimSpace(envelope.Candidates[0].FinishReason)
		}
		if motivo == "" {
			motivo = "sem conteúdo"
		}
		return "", fmt.Errorf("o Gemini não devolveu texto (motivo: %s). Tente reformular a pergunta.", motivo)
	}
	return texto, nil
}

func (s *Server) iaChat(a iaArgs) map[string]any {
	chave, _ := s.iaChave()
	if chave == "" {
		return map[string]any{
			"ok":       false,
			"erro":     "Falta a chave do Gemini. Abra o assistente, clique em Configurar e cole a chave gratuita de aistudio.google.com/apikey. Também pode definir GEMINI_API_KEY no ambiente do servidor.",
			"semChave": true,
		}
	}

	ag := s.iaAgente(a.Agente)
	modelo := s.iaModelo()

	sistema := "És um assistente integrado no EduData Concept, o sistema de estatística da educação da DPE Tete, Moçambique. " +
		"Respondes sempre em português de Portugal/Moçambique. Não inventas dados, números, nomes de escolas ou utilizadores. " +
		"Quando não souberes, dizes o que é preciso verificar. Não pedes nem revelas palavras-passe, chaves ou dados pessoais. " +
		"Hoje é " + time.Now().Format("2 de Janeiro de 2006") + ".\n\n"
	sistema += "Agente ativo: " + ag.Nome + ".\n" + ag.Instrucoes + "\n"
	if ag.Contexto {
		ctx := s.iaContexto()
		if extra := strings.TrimSpace(a.ContextoExtra); extra != "" {
			if len([]rune(extra)) > 4000 {
				extra = string([]rune(extra)[:4000])
			}
			ctx += "\nContexto adicional indicado pelo utilizador:\n" + extra + "\n"
		}
		sistema += "\nResumo real do sistema (apenas contagens):\n" + ctx
	}
	sistema += "\nFormata a resposta em texto simples, com parágrafos curtos e listas quando ajudar. Não uses HTML."

	msgs := a.Mensagens
	if len(msgs) > iaMaxMensagens {
		msgs = msgs[len(msgs)-iaMaxMensagens:]
	}
	if len(msgs) == 0 {
		return map[string]any{"ok": false, "erro": "Escreva uma pergunta para o assistente."}
	}

	inicio := time.Now()
	texto, err := s.geminiGerar(chave, modelo, sistema, msgs)
	if err != nil {
		return map[string]any{"ok": false, "erro": err.Error(), "agente": ag.ID, "modelo": modelo}
	}
	return map[string]any{
		"ok":       true,
		"resposta": texto,
		"agente":   ag.ID,
		"nome":     ag.Nome,
		"modelo":   modelo,
		"ms":       time.Since(inicio).Milliseconds(),
	}
}

// handleIAOp implementa POST /api/ia/op com o corpo {op, a}.
func (s *Server) handleIAOp(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Op string          `json:"op"`
		A  json.RawMessage `json:"a"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "erro": "pedido inválido"})
		return
	}
	var a iaArgs
	if len(req.A) > 0 {
		_ = json.Unmarshal(req.A, &a)
	}
	switch req.Op {
	case "estado":
		writeJSON(w, 200, s.iaEstado())
	case "config":
		writeJSON(w, 200, s.iaConfigurar(a))
	case "chat":
		writeJSON(w, 200, s.iaChat(a))
	case "teste":
		chave, _ := s.iaChave()
		if chave == "" {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": "Falta a chave do Gemini."})
			return
		}
		texto, err := s.geminiGerar(chave, s.iaModelo(), "Responde apenas com a palavra OK.", []iaMensagem{{Papel: "user", Texto: "Teste de ligação. Responde apenas OK."}})
		if err != nil {
			writeJSON(w, 200, map[string]any{"ok": false, "erro": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "resposta": texto, "modelo": s.iaModelo()})
	default:
		writeJSON(w, 200, map[string]any{"ok": false, "erro": "operação desconhecida: " + req.Op})
	}
}
