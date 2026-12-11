# Plano técnico — Bootstrap e armazenamento via Google Drive

> Documento de planeamento (sem alterações de código de produção).  
> Projeto: `D:\Extra\EduStat\EducStat$\Versao_1.35.0_restore` (Go + frontend existente).  
> Objetivo pedido: **o projeto deve iniciar sem dados e puxar tudo do Google Drive na primeira vez (modo offline/desktop), mas se for na Web os dados devem ser guardados sempre no Google Drive.**

## 1. Estado atual (como funciona hoje)

### 1.1 Armazenamento local (Go)

- `goapp/internal/store/store.go`
  - `Store.Dir` = pasta de dados (`config.DataDir`, por omissão `Documents/EduData Concept/Dados` ou `EducStat Tete/Dados` se existir; ver `internal/config/config.go`).
  - Coleções válidas (`Collections`): `fichas`, `resumo`, `escolas`, `alfa`, `centros`, `utilizadores`, `config`, `registo`, `mensagens`, `populacao`, `conflitos`, `seguranca`, `diagnostico`.
  - Particionadas por “parte/ano” (`Partidas`): `fichas`, `alfa`, `resumo`.
  - Formato no disco:
    - coleção normal: `<Dir>/<colecao>.json` (mapa JSON `id -> doc`).
    - coleção particionada: `<Dir>/<colecao>/<parte>.json` (ex.: `fichas/2024.json`), mais `<parte>.json.anterior` e `<parte>.json.tmp`/`.sha256`.
  - `Load(c)` lê `<c>.json` (ou `.anterior` se faltar/corrompido), depois funde todas as partes de `<c>/*.json`; se havia dados antigos não particionados (`!hasAnyKeyPrefixed("__")`), marca `out["__migrar"]=true`.
  - `Save(c,obj)` grava atomicamente `<c>.json` (tmp + rename + `.anterior` + `.sha256`).
  - `SavePart(c,parte,obj)` grava `<c>/<parte>.json`; parte validada por `^[\w-]{1,20}$`; objeto vazio remove a parte.
  - `FimMigracao(c)` renomeia `<c>.json` para `<c>.json.migrado`.
  - Cópias: `<Dir>/Copias/EducStat_copia_YYYY-MM-DD_HHMMSS.json` (`SaveBackup/ListBackups/ReadBackup`, mantém 30).
  - Config operacional do backend local: `<Dir>/config-go.json` (servidor/sessão/presença/google/modoSync) — **não é** a coleção `config` da app.

- `goapp/internal/api/core.go` expõe a store ao frontend:
  - `POST /api/db/load` `{colecao}` -> objeto da coleção.
  - `POST /api/db/save` `{colecao,dados}` -> grava coleção inteira.
  - `POST /api/db/save-part` `{colecao,chave,dados}`.
  - `POST /api/db/fim-migracao` `{colecao}`.
  - `POST /api/copias/listar|restaurar|apagar`, `POST /api/copia-auto`.
  - `GET/POST /api/app/config` lê/define `dataDir` e espelha `server`.

- `goapp/app/local.js` (modo web/Go) implementa `window.__db` em memória + persistência via API:
  - no arranque carrega todas as `COLS` (`config,fichas,resumo,escolas,alfa,centros,utilizadores,registo,mensagens,populacao,conflitos`) com `postJSON('/api/db/load')`.
  - `set/update/delete` marca sujo e agenda `gravar(c)` (debounce 1.5s) para `/api/db/save` (ou `/api/db/save-part` para fichas/alfa/resumo, chave = ano).
  - `flush()` antes de fechar; deteta `__migrar` e regrava por partes.
  - Também expõe `window.educstat.dados/netSync/servidor/drive/...` como shims para `/api/*`.

### 1.2 Deteção de “sem dados / primeira utilização” (frontend)

- `goapp/app/app.js`:
  - `boot()`:
    - `DESKTOP = !!window.educstat`. Se desktop e `educstat.dados` existe: `e0 = await window.educstat.dados('estado'); if (!e0.pronto) semBase = e0;`
    - carrega `data/codigos.json` (sempre) e, se `semBase`, **não** carrega `data/escolas.json`/`data/resumo.json` estáticos.
    - inicializa `S.db = await C.use('db')`, `S.user`, downloads, chama `login()`.
    - se `semBase`: mostra `ecraDadosBase(semBase, continuar)` (transferir da internet ou importar `.educdados`), depois recarrega escolas/resumo estáticos, reconstroi estado e continua.
    - carrega config/metas/mapas, chama `instalacao()` (garante `config/instalacao`), inicia sync auto se perfil != 0, etc.
  - `instalacao()`: lê `db.doc('config/instalacao')`; se não existe cria `{papel:'central', dist:0, id:random}` localmente e grava.
  - `login()`:
    - `vazio = (await db.collection('utilizadores').get()).empty` => controla textos/modos (“primeira vez neste computador…” / criar administrador / visitante desativado quando vazio).
    - tenta repor sessão guardada (`config/sessao` local). Importa configuração local `.educcfg` (pode definir instalação, servidor, chave, utilizadores).
  - `iniciarSyncAuto()/syncAgora()/syncOnline()`:
    - só arrancam se houver sessão servidor (`educstat.servidor('estado')` com email) e `config/online.auto !== false`.
    - usa `SYNC_COLS` = escolas,centros,fichas,alfa,populacao,mensagens,utilizadores,config,registo; `CONFIG_LOCAL` exclui `instalacao,online,rejeitados,vazio,pacotesImportados,envioPacote`.
    - pull com cursor (`lastPullR`/`lastPull`, campo `recebido`/`em`), aplica com regras de origem/trancas/conflitos; push de docs alterados desde `lastPush`.
    - **Primeira sincronização real hoje** depende de configuração manual do servidor + login no servidor; não existe bootstrap automático “puxar tudo do Drive” quando a base local está vazia.

### 1.3 “Dados base”/bootstrap atual (desktop/Electron legado)

- `handleDadosOp` em `goapp/internal/api/more.go` (modo Go): `estado` devolve `pronto = (len(escolas)>0 || len(resumo)>0)`, `pasta`, `repo`, `versaoApp`; `transferir/transferirApp/...` devolvem erro “apenas versão desktop completa”.
- `ecraDadosBase()` no `app.js` chama `educstat.dados('verificar'|'transferir'|'importar'|'transferirApp'|'abrirInstalador')` e mostra progresso. No shim web (`local.js`) `dados()` mapeia para `/api/dados/op` e `importar` lê ficheiro e envia `/api/dados/importar-upload`.
- `importar-upload` (`internal/api/importar.go`) aceita backup JSON `{educstat:{...}}`, pacote `EDUCPKG1` gzip JSON, ou pacote selado `edupkg.Open`; grava coleções na store. Não faz merge fino por doc/cursor.
- Conclusão: o “primeiro arranque sem dados” atual é orientado a **dados base estáticos/pacote**, não a “puxar DB do servidor/Drive”.

### 1.4 Sync/servidor atual

- `goapp/internal/api/sync.go`
  - Config local: `config-go.json` (`servidor.url/chave/tabela`, `sessao`, `presenca`, `google`, `modoSync`).
  - `POST /api/net/servidor` op=`estado|ler|repor|definir` (URL/chave/tabela; espelha defaults em `app config`).
  - `POST /api/net/sync` op=`entrar|sair|quem|ping|contas|pull|pullIds|push|publicar|teste`.
  - Se Apps Script configurado (`baseURL`): proxy `appsScriptCall` (POST JSON com `op,colecao,arg,tabela,chave,token,email`).
  - Sem Apps Script: login local por `utilizadores` (scrypt), `pull/pullIds` devolvem vazio, `push` devolve `{ok:true,n,local:true}` (não persiste remotamente), presença local.
  - Presença: guarda em `config-go.json.presenca` e tenta remoto `quem`.

- `goapp/apps_script/Code.gs` (backend Apps Script existente)
  - Sheets: `docs` (`id,colecao,doc_id,dist,para,ano,em,origem,autor,apagado,dados`), `utilizadores` (`email,nome,perfil,dist,activo,sal,hash,token,papel`), `presenca`.
  - Ops: `entrar,sair,ping,quem,contas,push,pull,pullIds,publicar,teste`.
  - `push`: upsert por `colecao__docId`.
  - `pull`: filtra por `colecao` e `em > since` (string), devolve `docs/rows,nextSince,campo` (mas não implementa `campo=recebido` real nem semântica completa esperada pelo frontend).
  - Limitações face ao frontend atual: sem RLS/validação de origem/conta, sem cursor `recebido` estável de servidor, sem `falhasCifra`, sem encriptação, sem chunking/limites claros, sem bootstrap “todos os dados” otimizado, sem política de publicação/anos completa, modelo de auth simples por token guardado na sheet.

### 1.5 Drive atual

- `goapp/internal/api/more.go` `handleDriveOp`: apenas `estado/definirPasta/ligar/sair` com placeholders; **não lista nem descarrega ficheiros**.
- `goapp/internal/api/core.go` regista `/api/drive/op`.
- `local.js` tem `drive(op,a)` -> `/api/drive/op`.
- O utilizador indicou que `internal/api/drive.go` pode estar a ser criado em paralelo; este plano assume que a leitura pública de pasta (embeddedfolderview) e download por `drive.usercontent` podem ser disponibilizadas por um adaptador Go.

## 2. Modelo alvo (o que o utilizador pediu)

1. **Iniciar sem dados** (instalação limpa / pasta de dados vazia).
2. **Primeira vez (modo offline/desktop): puxar tudo do Google Drive** para a store local.
3. **Modo Web: dados guardados sempre no Google Drive** (Drive como fonte de verdade; local apenas cache temporária de sessão/processo).
4. Sem chaves secretas no browser. Apps Script como proxy/controlador. Validar/limitar. Suportar offline/conflitos.

## 3. Desenho proposto

### 3.1 Princípios

- **Fonte de verdade por modo**:
  - `desktop/offline` (Wails/exe local): store local é a cache operacional; Drive/Apps Script é origem remota. Primeira execução faz importação total.
  - `web` (servidor Go servido por HTTP, usado no browser): cada gravação confirmada deve ser persistida no Drive via Apps Script antes/de forma durável; store local do servidor é apenas cache/reindexável. Não depender de ficheiros locais da máquina do utilizador.
- **Apps Script como fronteira**: browser nunca recebe credencial OAuth do Google. O Apps Script (Web App) usa a identidade/conta do dono do script para ler/escrever no Drive/Sheets.
- **Formato canónico remoto = documentos por coleção/id** (o mesmo contrato lógico de `docsParaEnviar/aplicarDocs`), serializados em JSON. Drive guarda snapshots/ficheiros; Sheets pode manter índice/manifesto/log (ou ser substituído por ficheiros JSON no Drive). Para bootstrap rápido, preferir **snapshot por coleção/partição**.
- **Idempotência**: aplicar doc é idempotente por `c/id + em/sha256`.

### 3.2 Deteção de “sem dados” (primeira execução)

Deteção deve ser feita no backend (fonte fiável) e exposta ao frontend.

Critério recomendado (`GET/POST /api/dados/op` op=`estado` e novo op=`bootstrap`):
- `semDadosLocal = true` quando TODAS as condições:
  - não existe `config/instalacao` com `bootstrapConcluido==true` (ou `config/bootstrap.json`),
  - e `utilizadores` vazio (ou sem utilizadores ativos) **e** coleções de dados principais vazias (`escolas`, `fichas`, `alfa`, `resumo`, `centros`),
  - e não existe marcador `<Dir>/.bootstrap_concluido`.
- Resposta:
  ```json
  {
    "ok": true,
    "pronto": false,
    "semDadosLocal": true,
    "bootstrapConcluido": false,
    "modo": "desktop|web",
    "origemRemota": {"tipo":"drive","pastaId":"...","configurada":true},
    "pasta": "...",
    "versaoApp": "1.0.0"
  }
  ```
- `modo`: `web` quando o pedido não vem de Wails desktop local (ou flag de arranque `EDUDATA_MODE=web` / `cfg.Mode`); `desktop` no `edudataw.exe`. (Implementar `Server.Mode`/config explícita; não confiar só em heurística frágil.)
- Frontend: em `boot()`, antes do login normal, se `semDadosLocal` e origem remota configurada, entrar no ecrã de bootstrap (não no fluxo antigo de “transferir dados base .educdados” exceto como fallback manual).

### 3.3 Layout remoto no Google Drive (proposto)

Pasta raiz (ID configurado, ex.: a pasta “dados sistema” do utilizador): `EduDataConcept/`

```
EduDataConcept/
  manifest.json                  # versão do formato, geradoEm, coleções, partições, contadores
  config/
    instalacao.json              # opcional; NÃO sobrescrever instalação local sem regra
    codigos.json                 # config partilhada (se aplicável)
    metas.json
    mapas.json
    publicacao.json
  colecoes/
    escolas.json                 # { "id": {doc}, ... } ou {docs:[{id,em,dist,ano,dados}]}
    centros.json
    utilizadores.json            # apenas metadados permitidos; hashes/sais com cuidado (ver Segurança)
    populacao.json
    mensagens.json
    registo.json
    conflitos.json
  partes/
    fichas/2024.json
    fichas/2025.json
    alfa/2024.json
    resumo/2024.json
  changelog/
    2026-12-10T06-15-00Z_<inst>.jsonl   # opcional (auditoria/fila)
```

Manifesto (`manifest.json`):
```json
{
  "formato": "educdata.drive.v1",
  "geradoEm": "2026-12-10T06:15:00Z",
  "versaoApp": "1.0.0",
  "cursor": "2026-12-10T06:15:00Z",
  "colecoes": {
    "escolas": {"ficheiro":"colecoes/escolas.json","n":123,"sha256":"...","emMax":"..."},
    "fichas": {"partes":["2023","2024"],"prefixo":"partes/fichas/","sha256Total":"..."}
  }
}
```

Regra de leitura: se houver `manifest.json`, usá-lo; senão listar pasta e inferir por nomes conhecidos (compatibilidade).

### 3.4 Fluxo de arranque — Desktop/offline (primeira vez)

1. Arranque Go (`edudataw.exe` / `edudata.exe` local): store local carrega normal.
2. Frontend `boot()` pede `dados('estado')`.
3. Se `semDadosLocal == true`:
   - mostra ecrã “Primeira utilização — puxar dados do Google Drive”.
   - verifica configuração remota (`/api/drive/op estado` ou `/api/net/servidor estado`): precisa de `pastaId` do Drive (público) ou Apps Script configurado.
   - ação “Puxar agora” chama `POST /api/bootstrap/puxar` (ou `dados('bootstrapPuxar')`).
4. Backend `bootstrapPuxar`:
   - bloqueia com mutex (um bootstrap de cada vez).
   - obtém `manifest.json` da pasta Drive.
   - descarrega por ordem: `config` partilhada -> `escolas/centros/populacao/utilizadores` -> `alfa/resumo/fichas` por partes (anos recentes primeiro ou por manifesto).
   - para cada ficheiro: valida JSON, valida colecção/parte, calcula sha256, aplica atomicamente (`Save`/`SavePart`).
   - não aplica `config/instalacao` remota cegamente; cria/atualiza local `config/bootstrap`:
     ```json
     {"bootstrapConcluido":true,"em":"...","origem":"drive","pastaId":"...","manifestEm":"...","cursor":"...","versao":"..."}
     ```
   - define `config/online` cursor inicial (`lastPull`/`lastPullR` = `manifest.cursor`/`geradoEm`) para evitar re-puxar tudo no sync seguinte.
   - marca `config/instalacao` local apenas se não existir (mantendo regra actual), com `modoSync:'drive'` ou flag.
5. Frontend recebe `{ok:true}` e faz reload completo (`window.educstat.reload()` / `location.reload()`).
6. No boot seguinte, `semDadosLocal` é falso; login usa `utilizadores` locais puxados.

Fallback: se Drive falhar/sem internet, oferecer “Importar pacote .educdados/.json” (caminho existente).

### 3.5 Fluxo de arranque — Web

1. `edudata.exe` em modo web: a store local do servidor pode estar vazia por design (contentor/novo deploy).
2. `boot()` detecta `modo==web && semDadosLocal`.
3. UI pede conta/ligação ao servidor Apps Script (ou usa servidor pré-configurado no deploy) e executa bootstrap:
   - opção A (preferida, consistente com “guardar sempre no Drive”): `POST /api/bootstrap/puxar` lê snapshots do Drive via Apps Script (`op:"bootstrap"` / `op:"pullTudo"`).
   - opção B: download público da pasta Drive (só se a pasta for pública; não recomendado para dados sensíveis).
4. Após bootstrap, cache local no servidor fica preenchida; `config/bootstrap` marcado.
5. **A partir daqui, toda a gravação web é write-through para Drive** (ver 3.6).

### 3.6 Modo Web: guardar sempre no Google Drive

Objetivo: nenhum dado “confirmado” existe apenas no processo/browser.

Alterações de comportamento:

- `local.js` / camada de persistência:
  - detectar `modoApi === 'web-remoto'` (novo flag de `/api/info` ou `/api/dados/estado`).
  - em modo web, `gravar(c)` não deve apenas chamar `/api/db/save`; deve chamar endpoint que persiste no Drive e só depois confirma cache local.
  - UI mostra estados: `pendente`, `a enviar`, `gravado no Drive`, `erro/offline`.
- Backend:
  - novo `POST /api/db/save` comportamento em modo web: `write-through` = validar -> enviar para Apps Script/Drive -> atualizar cache local -> responder ok. Se remoto falhar, responder erro (ou `ok:false,pendente:true` conforme política; para “guardar sempre no Drive”, falha deve ser visível e item fica na fila).
  - novo `POST /api/sync/fila` / usar `config-go.json.filaPendentes` para retry.
  - manter cache local em disco/memória apenas para leitura rápida; reconstruível pelo bootstrap.

Contrato de gravação (Apps Script):
```json
{
  "op": "pushDocs",
  "colecao": "fichas",
  "docs": [
    {"id":"2024_123", "em":"2026-12-10T06:00:00Z", "dist":5, "ano":2024, "apagado":false, "dados":{...}, "sha256":"..."}
  ],
  "origem": {"inst":"<id>", "papel":"central|distrito", "dist":5, "modo":"web"},
  "cursorCliente": "..."
}
```
Resposta:
```json
{"ok":true,"aceites":["2024_123"],"recusados":[],"cursor":"2026-12-10T06:00:01Z"}
```

Para coleções particionadas, o Apps Script atualiza `partes/fichas/2024.json` (snapshot da parte) **ou** regista doc no log e recompõe snapshot. Recomendação: snapshot por parte/coleção (simples, alinhado com store atual) + lock lógico (`LockService`).

### 3.7 Conflitos e offline

- Manter o modelo existente do frontend (`aplicarDocs` já compara `em`, guarda conflitos, respeita trancas/publicação). Backend/Apps Script deve fornecer metadados suficientes.
- Regras:
  - cada doc tem `em` (ISO UTC), `por`, `origem.inst`.
  - comparação: `em` mais recente vence; empate => comparar sha256; se diferente, conflito.
  - `apagado:true` é tombstone (não remover silenciosamente).
  - cursor de pull:
    - preferir `recebido` (timestamp do servidor/Script) para monotonicidade; manter margem de sobreposição (já existe no frontend: 120s).
    - Apps Script deve preencher `recebido` ao gravar.
  - offline desktop/web:
    - gravação local entra em fila `pendentes` (`config-go.json` ou coleção local `sync_pendentes`, não sincronizada).
    - worker de retry com backoff (5s,15s,30s,2m,5m,max 10m).
    - ao voltar online, `push` pendentes depois `pull` incremental.
  - conflitos devolvidos pelo Apps Script (`conflitos[]`) ou detetados no cliente (como hoje) gravados em coleção `conflitos`.

Formato pendente local:
```json
{"id":"<uuid>","op":"push","colecao":"fichas","docId":"2024_1_2","em":"...","payload":{...},"tentativas":0,"ultimoErro":null}
```

### 3.8 Segurança

- **Sem chaves secretas no browser**: remover/evitar exposição de `chave` sensível via respostas públicas; `GET /api/app/config` e `net/servidor estado` só devem devolver o necessário (URL, tabela, estado ligado). A chave partilhada Apps Script, se usada, fica só no backend/config local do servidor.
- **Apps Script como proxy**:
  - validar `chave`/token de sessão; validar `op`, `colecao` permitida, tamanho máximo (ex.: 2–5 MB por pedido), nº docs.
  - validar schema mínimo: `id` string segura, `em` ISO, `colecao` na lista branca, `dist/ano` tipos esperados.
  - sanitizar IDs (`[a-zA-Z0-9._-]`, máx 120) como já faz o Go.
  - registar `autor`, `origem`, `recebido` no servidor.
- **Drive**:
  - pasta privada da DPE; Apps Script executa como dono autorizado.
  - para leitura pública (bootstrap público sem auth), só se os dados forem não sensíveis; no caso real de utilizadores/presenças/dados escolares, preferir acesso via Apps Script autenticado.
  - nunca publicar hashes/sais de utilizadores em pasta pública. Se bootstrap público for usado, excluir `utilizadores`/`seguranca`/`registo`/`mensagens` ou fornecer pacote separado autenticado.
- **Permissões por nível** (distrito/provincial): replicar regras que já existem no `aplicarDocs`/Supabase RLS no Apps Script (não confiar no browser).
- **Auditoria**: manter `registo` e `conflitos`; log de operações no Apps Script.

## 4. Contratos de API (propostos)

### 4.1 Backend Go (local/web server)

- `POST /api/dados/op` (existente) — estender:
  - `estado`: inclui `modo, semDadosLocal, bootstrapConcluido, driveConfigurado, servidorConfigurado`.
  - `bootstrapEstado`: progresso/último erro.
  - `bootstrapPuxar`: `{ "fonte":"drive|apps_script", "forcar":false }` -> `{ok, importados:{colecao:n}, cursor, duracaoMs}`.
  - `bootstrapMarcar`: interno/admin.
- `POST /api/drive/op` (existente) — completar (ou `drive.go`):
  - `estado`: `{ok, ligado, pasta, pastaId, publico, ultimoManifesto}`.
  - `definirPasta`: já existe.
  - `listar`: lista ficheiros JSON da pasta (via embeddedfolderview público ou Apps Script).
  - `lerManifesto`.
  - `puxarColecao` / `puxarParte`.
  - `publicarSnapshot` (admin/DPE, modo web/central).
- `POST /api/net/sync` (existente) — manter contrato; acrescentar:
  - `op:"bootstrap"`/`pullTudo` para carga inicial paginada.
  - `op:"push"` em modo web com confirmação remota obrigatória.
- `GET /api/info` — acrescentar `modo:"desktop"|"web"`, `driveBootstrap:true/false`.

### 4.2 Apps Script (`Code.gs`)

Manter compatibilidade com os ops atuais e adicionar:

- `bootstrap`:
  - req: `{op:"bootstrap", colecao:"fichas|...", parte:"2024"|null, cursor:null, token,...}`
  - resp: `{ok:true, docs:[{id,em,k,origem,autor,apagado,dados}], nextCursor, concluido, manifest}`
- `pullTudo` (ou `pull` com `desde==""` e paginação): devolver por páginas (`limit`, `cursor`) para evitar timeout 6 min / payload grande.
- `push`: aceitar também `rows`/`docs` normalizados; devolver `aceites`, `recusados`, `nextSince/recebido`, `conflitos`.
- `pull`: suportar `campo:"recebido"|"em"`, `desde`, `colecao`, `ano`, `dist` filtro por conta.
- `manifesto`: devolver sha256/contagens para bootstrap incremental.
- `publicarSnapshot`: (admin) escrever JSON no Drive (ficheiro por coleção/parte) e atualizar `manifest.json`.
- `contas`: manter.

Formato de doc remoto (normalizado):
```json
{
  "id": "2024_0501_001",
  "colecao": "fichas",
  "dist": 501,
  "para": null,
  "ano": 2024,
  "em": "2026-12-10T06:00:00Z",
  "recebido": "2026-12-10T06:00:02Z",
  "origem": "distrito:501:instabc",
  "autor": "user@dominio",
  "apagado": false,
  "sha256": "...",
  "dados": { "...": "..." }
}
```

## 5. Alterações por ficheiro (ordem sugerida)

### Fase A — Modelo e configuração (sem mudar comportamento visível)
1. `goapp/internal/config/config.go`
   - adicionar `Mode string` (`desktop|web`), `DriveFolderID/DriveFolderURL`, `BootstrapRequired bool` (ou derivado).
   - defaults por binário/variável ambiente (`EDUDATA_MODE`, `EDUDATA_DRIVE_FOLDER`).
2. `goapp/internal/api/api.go` / `core.go`
   - incluir `Mode` no `Server`; expor em `/api/info`.
3. `goapp/internal/store/store.go`
   - adicionar helpers `HasData()`, `HasCollectionData(c)`, `GetMeta/SetMeta` (ou usar coleção `config`).
4. `goapp/internal/api/more.go`
   - estender `dados('estado')` com `semDadosLocal/bootstrapConcluido/modo/driveConfigurado`.

### Fase B — Leitura do Drive (bootstrap)
5. `goapp/internal/api/drive.go` (novo, ou integrar o que estiver a ser criado)
   - funções: `parseDriveFolderID`, `listPublicFolder(folderID)`, `downloadDriveFile(fileID)`, `fetchManifest`.
   - suporte embeddedfolderview (`https://drive.google.com/embeddedfolderview?id=...#list`) e download `https://drive.usercontent.google.com/download?id=...&export=download&confirm=t`.
   - limitar tamanho, timeout, content-type JSON.
6. `goapp/internal/api/bootstrap.go` (novo)
   - `handleBootstrap`/`handleDadosOp` cases: `bootstrapEstado/bootstrapPuxar`.
   - importar manifesto + coleções/partes para store.
   - marcar `config/bootstrap` e cursores.
7. `goapp/internal/api/extra.go` / `core.go`
   - registar rotas `/api/bootstrap/*` (ou via dados op).

### Fase C — Frontend: primeiro arranque
8. `goapp/app/app.js`
   - em `boot()`: quando `semBase/semDadosLocal` vier do backend novo, distinguir “sem dados base estáticos” de “sem DB local, puxar do Drive”.
   - novo ecrã `ecraBootstrapDrive(estado, continuar)` com: estado da pasta/servidor, botão “Puxar do Google Drive”, progresso, fallback importar ficheiro.
   - após bootstrap bem-sucedido: reload e seguir login normal.
9. `goapp/app/local.js`
   - expor `dados('bootstrapPuxar')`/`drive` novos ops; progresso via eventos (`educstat.aoProgressoDados` já existe).

### Fase D — Apps Script como armazenamento remoto
10. `goapp/apps_script/Code.gs`
    - adicionar `bootstrap`, `pullTudo` paginado, `recebido` real, validação de coleções/campos/tamanho.
    - `push` com upsert por `id` e `recebido=now`.
    - funções de snapshot para Drive: `publicarSnapshot_()`, `lerManifesto_()`, `escreverJsonDrive_()`.
    - políticas por papel/dist (mínimo: distrito só lê/escreve o seu dist; provincial lê tudo).
11. `goapp/internal/api/sync.go`
    - suportar `op=bootstrap/pullTudo`.
    - em modo web, após `push` remoto bem-sucedido atualizar cache; se falhar devolver erro claro.
    - fila pendente local (`config-go.json.pendentes`) + retry.

### Fase E — Web write-through
12. `goapp/internal/api/core.go`
    - `handleSave/handleSavePart`: se `Mode==web`, encaminhar para fila/sync remoto (ou endpoint dedicado) antes de confirmar.
13. `goapp/app/local.js`
    - em web: `gravar()` chama `/api/sync/enfileirar` ou `/api/db/save` write-through; tratar `pendente/offline`.
    - `flush()` devolve estado detalhado.
14. `goapp/app/app.js`
    - indicador de estado: “gravado no Drive / pendente / offline”.
    - desativar mensagem “só na versão desktop” onde já houver suporte.

### Fase F — Migração/publicação inicial
15. Script/admin UI (DPE): botão “Publicar snapshot para Drive” (usa dados locais completos -> Apps Script `publicarSnapshot`).
16. Documentação operacional: como obter ID da pasta, publicar Web App, configurar URL/chave.

## 6. Ordem de implementação (fases testáveis)

1. **Fase 0 — Diagnóstico**
   - Confirmar estrutura real da pasta Drive “dados sistema” e naming dos ficheiros.
   - Teste: listar manifesto/ficheiros com um script Go independente.
2. **Fase 1 — Estado de bootstrap**
   - Implementar `dados.estado` enriquecido + `bootstrapEstado`.
   - Teste: pasta vazia => `semDadosLocal=true`; pasta com dados => `false`.
3. **Fase 2 — Pull público do Drive (desktop)**
   - `drive.go` + `bootstrapPuxar` leitura pública.
   - Teste: numa pasta de dados vazia, puxar manifesto + 1 coleção pequena (`escolas`) e confirmar ficheiros locais criados.
4. **Fase 3 — Bootstrap completo**
   - importar todas as coleções/partes, cursores, marcador concluído.
   - Teste: apagar pasta de dados, arrancar app, bootstrap, login, abrir mapas/alfabetização/resumo.
5. **Fase 4 — Apps Script bootstrap/pull/push robusto**
   - alinhar Code.gs com contrato (recebido, paginação, validação).
   - Teste: push de um doc, pull incremental, reinício, sem duplicados.
6. **Fase 5 — Web write-through + fila offline**
   - save remoto obrigatório em modo web, fila/retry.
   - Teste: gravar ficha online => aparece no Drive; cortar rede => fica pendente; voltar rede => sincroniza.
7. **Fase 6 — Segurança/permissões**
   - regras por distrito/papel no Apps Script; esconder segredos; limites.
   - Teste: conta distrito não lê/escreve outro distrito; payload grande é recusado.

## 7. Riscos e limitações

- **OAuth do Google**: escrever no Drive “em nome da DPE” exige OAuth/service account/configuração no Google Cloud. Sem isso, o browser não pode escrever no Drive privado. Mitigação: Apps Script Web App executado como dono, com acesso à pasta.
- **Pasta pública vs dados sensíveis**: `embeddedfolderview`/download público só funciona para pasta pública/partilhada adequadamente; dados com utilizadores/hashes/mensagens não devem ser públicos. Pode ser preciso separar “dados base públicos” de “dados operacionais privados”.
- **Apps Script quotas/limites**: tempo de execução (~6 min), tamanho de payload, quotas UrlFetch/Drive/Sheets. Bootstrap deve ser paginado e por ficheiros snapshot, não um mega JSON único.
- **Consistência**: snapshot por coleção pode conflituar com pushes concorrentes. Mitigação: `LockService`, versão/etag no manifesto, escrita por doc + recomposição controlada.
- **Modelo atual de sync do frontend**: `syncOnline` assume semântica próxima de Supabase (cursor `recebido`, `falhasCifra`, `contas` com `user_id/papel`, regras de origem). O `Code.gs` atual é mais simples; é preciso alinhá-lo ou adaptar o frontend.
- **Modo Web “guardar sempre no Drive”**: se a rede falhar, não é possível garantir gravação remota imediata. Política clara: bloquear confirmação final e manter pendente local cifrado/visível; nunca dizer “gravado no Drive” sem confirmação.
- **Conflitos**: last-write-wins por `em` pode perder edições concorrentes; já existe registo de conflitos para fichas/alfa/escolas — manter e expandir.
- **Volume**: `fichas` pode crescer muito; não carregar tudo numa única resposta. Usar partição por ano/distrito e bootstrap incremental.
- **Utilizadores/segredos locais**: `config-go.json` e `utilizadores` contêm hashes/sais/tokens; definir o que pode ir para Drive.
- **Ambiente sem git/build**: mudanças devem ser testadas manualmente (`go build ./...`, correr `edudata.exe`/`edudataw.exe`, teste browser). 

## 8. Decisões em aberto (precisam de confirmação)

1. A pasta Drive “dados sistema” é pública (só leitura) ou privada?
2. O formato remoto pretendido é JSON por coleção/parte (recomendado) ou Sheets como fonte primária?
3. Em modo Web, se o Drive estiver indisponível: bloquear gravação, ou aceitar “pendente local” com aviso explícito?
4. Os `utilizadores` devem ser puxados do Drive/Apps Script ou geridos separadamente?
5. O Web App Apps Script já está publicado? Qual URL/tabela/chave de ambiente?
6. O modo web será um servidor central único (Go) ou várias instâncias? (impacta cache local e fila).
