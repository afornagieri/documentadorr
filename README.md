# Documentadorr

Documentadorr é um CLI Go para gerar documentação com agentes em diálogo.

## Estado atual

O CLI carrega perfis, rotas, prompts, premissas e fontes de conhecimento de um
arquivo JSON e arquivos Markdown. Para cada turno, ele chama o Copilot CLI com
`--prompt` e `--agent`; autenticação e acesso a modelos ficam a cargo do próprio
Copilot CLI. É possível encaminhar um modelo com `--model`. O fluxo interativo
aceita respostas humanas quando Writer ou Reviewer precisam de contexto ou uma
decisão.

## Requisitos

- Go 1.24 ou mais recente.
- Copilot CLI 1.0.103 ou compatível, instalado e autenticado (`copilot login`).

## Executar

Na raiz do repositório, autentique o Copilot CLI e copie a configuração de exemplo:

```sh
copilot login
cp documentadorr.example.json documentadorr.json
go run ./cmd/documentadorr --config documentadorr.json \
  --app-path /caminho/para/outra-aplicacao \
  --request "Documente o fluxo de autenticação desta aplicação"
```

`--app-path` é opcional. Quando informado, o Documentadorr concede aos agentes
acesso somente de leitura à pasta indicada para consultar o código durante a
documentação. O caminho pode ser absoluto ou relativo ao diretório atual; a
pasta deve existir. Também é possível definir `copilot_cli.app_directory` no
JSON; `--app-path` prevalece sobre essa configuração.

Para escolher um modelo disponível no Copilot CLI, passe seu identificador:

```sh
go run ./cmd/documentadorr --config documentadorr.json \
  --model auto \
  --request "Documente o fluxo de autenticação desta aplicação"
```

Sem `--model` e sem `copilot_cli.model` na configuração, o CLI é chamado sem
seleção explícita e usa o modelo padrão configurado no Copilot CLI. `auto` pede
ao Copilot para escolher; para fixar um modelo, use o identificador aceito pela
versão e conta do Copilot CLI. Consulte `copilot --help` para as opções da
versão instalada. `--model` na linha de comando prevalece sobre `model` no JSON.

O CLI mostra progresso em `stderr` e a documentação final em `stdout`. Se um
agente devolver `WAITING_FOR_HUMAN`, o CLI apresenta a pergunta, lê sua resposta
do terminal e continua a partir dos resultados já concluídos. Os resultados e
a resposta final ficam em `.documentadorr/sessions/`; sessões não são retomadas
automaticamente depois que o processo termina.

O adaptador usa `--add-dir` para carregar os agentes customizados em
`.documentadorr/copilot-agents/.github/agents/` e, quando informado,
disponibilizar o projeto-alvo. Os perfis permitem somente leitura e busca
(`view`, `grep` e `glob`), selecionam o perfil com `--agent` e enviam a tarefa
em `--prompt`.
O CLI também desativa MCPs internos, instruções do workspace e a ferramenta de
perguntas humana; a interação humana é controlada pelo workflow. O modo prompt
exige `--allow-all-tools`, mas os perfis padrão continuam limitados às
ferramentas de leitura. O subprocesso recebe os argumentos sem passar por um
shell. O adaptador fica em `internal/copilotcli` e pode ser substituído sem
alterar o motor.

## Personalizar agentes e conhecimento

- **Personalidade e instruções:** edite os arquivos em
  `.documentadorr/copilot-agents/.github/agents/` e referencie-os em
  `agents.*.profile_file`.
- **Premissas:** `internal/workflow/premises.md` contém os cinco princípios
  padrão, incluídos em todos os agentes. Adicione regras do projeto em
  `premises` no JSON.
- **Fontes de consulta:** adicione arquivos Markdown e registre seus caminhos,
  títulos e agentes em `knowledge`. Uma lista `agents` vazia aplica a fonte a
  todos os agentes.
- **Rotas e diálogo:** edite `routes`, seus `intent_patterns`, `priority`,
  ordem de `agents`, `dialogue` e `final_agent`. Prioridade maior é avaliada
  primeiro; empates são ordenados pelo nome da rota.
- **Prompts:** edite o objeto `prompts` no JSON. Placeholders como
  `{{request}}`, `{{transcript}}` e `{{results}}` são substituídos pelo motor.

Perfis, premissas e conhecimento orientam o modelo, mas não garantem obediência.
O conteúdo de fontes e os arquivos do projeto consultados são enviados ao
Copilot CLI e ao modelo selecionado; não inclua segredos que você não queira
transmitir.

## Testes

Na raiz do repositório:

```sh
go test ./...
go test -race ./...
go vet ./...
```

Os testes são locais e não precisam de rede, credenciais ou um modelo. Eles
verificam a ordem do diálogo, a montagem dos prompts, retentativas,
cancelamento, persistência, pausa para intervenção humana e retomada a partir
dos resultados já concluídos. `-race` também valida o uso concorrente das
etapas paralelas.

## Fluxo

```text
cmd/documentadorr
  |
  +--> lê JSON, perfis, premissas e fontes de conhecimento
  +--> seleciona rota e inicializa cliente do modelo
  |
  | workflow.Execute(ctx, Options)
  v
Validar rota e resultados anteriores
  |
  v
Executar etapas pendentes
  +----+--------------------+
  | sequencial / paralelo  |
  | ou diálogo alternado   |
  +----+--------------------+
  |
  +--> OnProgress: informar agente/turno/tentativa
  |
  +--> RunAgent: perfil como system + tarefa como user
  |       +--> erro/vazio: repetir até Retries
  |       +--> WAITING_FOR_HUMAN: pausar e devolver quem perguntou
  |       +--> resultado: adicionar ao histórico
  |
  +--> PersistResult: gravar resultado da sessão em disco
  |
  v
Executar FinalAgent com os resultados anteriores
  |
  v
Devolver Outcome (resultados, resposta final ou pedido humano)
```

Para retomar uma pausa durante a execução, o CLI fornece em `InitialResults` os
resultados concluídos e acrescenta a resposta humana a `Request`. O motor valida
a ordem e executa somente as etapas restantes. A recuperação após encerrar o
processo ainda não está implementada.

## Organização

```text
go.mod
cmd/documentadorr/        aplicação de terminal
internal/app/             configuração e perfis
internal/copilotcli/      adaptador do Copilot CLI
internal/workflow/       motor e testes unitários
internal/workflow/premises.md  premissas padrão embutidas
.documentadorr/copilot-agents/.github/agents/  perfis customizados sem ferramentas
.documentadorr/knowledge/                         exemplo de fonte de consulta
documentadorr.example.json configuração de exemplo
README.md                  uso, fluxo e comandos de teste
```
