# Norma no ChainArtex

## Versão e função

Dependência fixada: `github.com/Autumn-27/norma v0.4.13`, resolvida por
`replace` para `github.com/BaaRai/Norma v0.4.13`. Commit da referência inspecionada:
`ab72477cc131c52c93dc843f4513c8e280a821c8`. Licença declarada pela biblioteca:
Apache-2.0. ARTEX é outro projeto, com licença própria; seu código não foi copiado.
Go mínimo passou de 1.26.0 para 1.26.3 por exigência da dependência.

Norma não é modelo de IA, scanner Solidity nem banco de vulnerabilidades. Ela é
um SDK Go para conduzir sessões de agentes. `llm` traduz provedores; `tool` reúne
schema, implementação e política; `harness` conduz chamadas, resultados, limites
e término; `agentcore` expõe sessões; `transcript` persiste e retoma; `compaction`
reduz contexto. A aplicação continua responsável por escopo, ferramentas, evidência,
configuração de modelo, autorização e classificação de resultados.

## Uso efetivo nesta integração

1. O parser nativo existente usa `tool.ValidateInput` da Norma. O schema é
   normalizado por JSON: nesta versão, `required` precisa ser `[]any`, não
   `[]string`. Sem essa adaptação, a biblioteca ignora os campos obrigatórios.
2. `internal/normaruntime` usa a sessão e o ciclo reais da Norma, com catálogo
   explícito de duas ferramentas: `list_solidity` e `read_solidity`. O schema e o
   executor são registrados juntos. Não são carregadas ferramentas padrão do SDK.
3. `chainartex norma-review` disponibiliza esse ciclo para diretórios Solidity
   locais. Usa o endpoint/modelo configurados no ChainArtex, sem obter credenciais
   do Codex e sem ler conversas do aplicativo.
4. Esse fluxo possui resultados associados aos IDs, erro explícito, limite de
   turnos/tempo/saída, enquadramento de saída não confiável, compactação e transcrito
   opcional. Retomada é explícita e vinculada ao mesmo diretório de fontes.

Exemplo para fixture local, após configurar um provedor autorizado:

```sh
go run ./cmd/chainartex norma-review --target ./testdata/minha-fixture \
  --state /caminho/privado/sessoes --turns 12 --timeout 2m
```

A saída JSON fornece `session_id`, `reason`, `tool_calls`, `tool_errors`, turnos,
uso de tokens e texto. `completed` significa que a revisão textual terminou,
não que uma vulnerabilidade foi provada. Limite/cancelamento/falha não são sucesso.
`--resume ID --state DIRETORIO` retoma somente mediante invocação explícita.
Os transcritos podem conter fontes: escolha diretório privado fora do repositório.

## Correções no caminho legado

Mensagens preservam chamadas e IDs; adaptadores OpenAI e Anthropic serializam os
formatos correspondentes. Resultados duplicados/órfãos e lotes incompletos são
rejeitados antes da requisição ao provedor. Mais de quatro chamadas são rejeitadas
como lote inteiro, sem truncamento silencioso. Compactação não separa uma chamada
de seus resultados. O caminho nativo conserva todas as chamadas do lote.

Handlers antigos que retornam somente texto continuam com estado `indeterminate`:
texto não prova execução bem-sucedida. Não se converte automaticamente mensagem
contendo “erro” em veredito de segurança. Opcode sensível isolado produz candidato
informativo sem confiança numérica de vulnerabilidade, nunca confirmação.

## Limitações e trabalho restante

A biblioteca está integrada e é usada, mas **não substituiu todos os loops da
aplicação**. Scheduler em ondas, campanhas, workers legados, execução Foundry e
juiz ainda usam os caminhos anteriores. O piloto Norma é leitura local, não uma
migração completa da auditoria. Ainda falta migrar esses handlers para resultados
tipados e unificar orquestração/persistência sem alterar os gates de evidência.

A configuração do provedor do piloto não replica todos os fallbacks e opções
específicas do cliente legado. Compatibilidade real com MiniMax/NVIDIA não foi
medida; testes usam provedor simulado. Não se afirma melhoria de descoberta ou
paridade com ARTEX. A retomada testada é de ferramentas somente de leitura; não
há garantia genérica de exactly-once para transações ou efeitos externos.

O piloto não executa compiladores, shell, RPC, transações nem auditorias externas.
Somente requisições ao provedor configurado são necessárias em uso real; os testes
não requerem chaves. Leitura fica contida em `os.Root`, aceita apenas `.sol` regular,
limita arquivo a 256 KiB e enumeração a 200 fontes/10.000 entradas. Sessão encerrada
por orçamento permanece inconclusiva. Nenhuma alteração foi implantada na VM.

## Verificação reproduzível

```sh
go test ./...
go test -race ./internal/normaruntime ./internal/llm ./internal/agent \
  -run 'TestNorma|TestNative|TestSensitiveOpcodes' -count=1
go build ./cmd/chainartex
```

Cenário integrado da Norma: argumento obrigatório ausente → rejeição; chamada
corrigida → leitura da fixture; caminho que escapa da raiz → rejeição; os três IDs
retornam ao modelo; retomada persistida não repete ferramentas. Também há regressões
para shell inexistente, limite de turnos, cancelamento, symlink externo e retomada
com raiz diferente. Os testes de payload verificam ambos os formatos de provedor.

## Migração do núcleo local (etapa seguinte)

Além do piloto CLI, o planejador de missões locais **com modo contínuo desligado**,
workers locais ancorados, verificador local de provas e perfil de benchmark agora
passam pelo ciclo real de sessões da Norma. Os switches de domínio foram extraídos
em callbacks; registradores por papel vinculam seus schemas e handlers. A ponte
mantém o cliente já configurado do ChainArtex (roteamento, fallback e limites do
provedor), sem inventar uma divisão input/output quando só há total de tokens.

O catálogo local não contém busca de mercado, shell, RPC, fork ou seleção de alvos
públicos. A biblioteca controla os turnos e pares chamada/resultado; o ChainArtex
conserva filas cooperativas, orçamentos, pausas, classificadores e gates de prova.
Retomar uma missão preserva fatos/diretrizes SQLite; cada tentativa SDK recebe um
transcrito novo, sem replay automático de ações mutantes. Isso não é garantia
exactly-once após crash. IDs repetidos na tentativa não são reexecutados.

A configuração histórica de modo contínuo não foi alterada. Missões com esse modo
ligado e fluxos externos continuam legados. Isso evita ampliar a busca autônoma
por contratos públicos. A implementação não é cópia integral do ARTEX: o projeto
original está indisponível, a referência é BaaRai/ARTEX, e as decisões de domínio,
armazenamento e orquestração de campanha continuam próprias do ChainArtex.

Testes adicionais cobrem lote nativo válido/inválido, catálogo efetivamente
restrito, fim condicionado ao verificador, restauração de contexto/orçamento,
cooperação com repasses, tentativa de fork rejeitada antes do dispatcher e
inferência interrompida sem repetir o orçamento de retries do cliente. O perfil
local de avaliação usa três ferramentas fechadas, sob o mesmo harness Norma,
com pontuação diferencial fora do contexto do modelo.
