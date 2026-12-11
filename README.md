# EduData Concept (Go)

Versão em Go do EduData Concept (porta da aplicação desktop Electron para um servidor local em Go).

## Requisitos
- Go 1.22+

## Executar (desenvolvimento)
```powershell
cd goapp
go run ./cmd/edudata
```
O servidor abre no browser em `http://127.0.0.1:8787` e usa a pasta de dados predefinida:
- `Documentos\EduData Concept\Dados` (ou `Documentos\EducStat Tete\Dados` se já existir)

## Compilar (servidor/navegador)
```powershell
cd goapp
go build -o edudata.exe ./cmd/edudata
.\edudata.exe
```

## Versão desktop (Wails + WebView2)
Requisitos: WebView2 (já incluído no Windows 11) e a CLI do Wails.

```powershell
go install github.com/wailsapp/wails/v2/cmd/wails@v2.10.2
wails doctor
```

Compilar e executar a janela nativa:
```powershell
cd goapp
wails build -s -skipbindings -skipembedcreate
.\build\bin\edudataw.exe
```

O executável fica em `build/bin/edudataw.exe` (também copiado para `edudataw.exe` na raiz de `goapp`).
A pasta `app/` (interface) tem de ficar junto do executável ou até 3 níveis acima; a configuração
(`dataDir`, tamanho/posição da janela, servidor Apps Script) é guardada em
`%AppConfig%\EduDataConcept\config.json`.

Também é possível compilar sem a CLI (sem ícone/manifest):
```powershell
go build -o edudataw.exe ./cmd/edudataw
```

## O que foi portado
- Servidor HTTP em Go que serve a interface (`app/`) e expõe uma API local (`/api/...`).
- Armazenamento local compatível com o formato original (coleções JSON, partição por ano para `fichas`/`alfa`/`resumo`, gravação atómica com cópia `.anterior` e checksum `.sha256`).
- Autenticação local (scrypt compatível com as contas existentes), entrada como visitante, activação de conta, alteração de palavra-passe.
- Cópias de segurança automáticas/listagem/leitura.
- Diagnóstico local.
- Shim `window.educstat` (no `app/local.js`) que liga a interface existente à API Go quando não está em Electron.
- Google Drive/Apps Script: bootstrap do pacote de dados de base, manifestos, snapshots por coleção, gravação atómica e fila de envio.
- **Tudo no Drive**: dados, contas, definições, agentes de IA e preferências (tema, cores, letra, zoom) por utilizador. No modo web cada gravação só é confirmada depois do Drive aceitar; se falhar fica pendente na fila com aviso. No desktop a gravação local é imediata e o envio segue em segundo plano.
- **Assistente Gemini** com vários agentes (assistente, analista de dados, redactor de relatórios, revisor de qualidade e formador) e agentes próprios. A chave fica no servidor e é sincronizada como definição; o frontend nunca a recebe.
- Barra superior adaptada ao Windows 11, com ícones próprios e controlos de janela na versão Wails sem moldura.

## Assistente (Gemini)
1. Obtenha uma chave gratuita em <https://aistudio.google.com/apikey>.
2. No programa, abra o ícone do robô na barra superior (ou a conta > Assistente Gemini) e cole a chave em ⚙.
3. Escolha o modelo (`gemini-2.5-flash` por omissão) e crie agentes próprios, se precisar.
4. A chave também pode ser dada ao servidor pela variável `GEMINI_API_KEY` (ou `EDUDATA_GEMINI_KEY`/`GOOGLE_API_KEY`).

O assistente recebe apenas um resumo com contagens (nunca nomes, palavras-passe ou registos individuais) e não altera dados. As conversas ficam em `config/iaConversa_<utilizador>` e as definições em `config/ia`; ambas seguem para o Drive.

## Apps Script
O backend remoto está em `apps_script/Code.gs`. Depois de publicado (Implementar > Aplicação web, executar como o proprietário, acesso a qualquer pessoa), defina `CHAVE` e `PASTA_ID` no topo do ficheiro e publique o URL no programa (Administração > Sincronização ou `config-go.json`). Sem esse URL, as gravações do modo web ficam pendentes na fila e são reenviadas quando o servidor estiver configurado.

## Limitações
- Importação/conversão de bases Access (.mdb/.accdb) e exportação Access/CSV dependem do motor do Access instalado no Windows.
- A geração de PDF/DOCX usa as ferramentas disponíveis no sistema; confirme sempre o resultado antes de publicar.
- A chave do Gemini é uma credencial: a pasta do Drive deve ser partilhada apenas com quem deve poder usá-la.

## Dados
O formato dos dados é o mesmo da versão Electron, pelo que pode apontar para a mesma pasta de dados. A pasta predefinida é `Documentos\EduData Concept\Dados`; no primeiro arranque, se estiver vazia, o programa instala o pacote `.edudata` encontrado na pasta do Google Drive.
