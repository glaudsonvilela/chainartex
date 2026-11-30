# Continuidade — campanha cooperativa ChainArtex

## Pedido e autorização

Implementar melhorias no motor de descobertas, missões cooperativas com progresso comprovado e comunicação simples em português em cada atualização. Publicar cada etapa concluída no GitHub. Preparar e validar a implantação na VM Debian existente. Não iniciar auditorias externas para validar essas mudanças.

## Estado atual

- Base: `a41d448` em `main`, repositório `glaudsonvilela/chainartex`.
- Etapa atual: **4 concluída — implementada, testada e implantada em 28/11/2026**.
- Fonte de produção: `/opt/chainartex` na VM `sherlock-v62`.
- Checkout de desenvolvimento: `/mnt/sherlock-ssd/chainartex`.
- Código em produção: `09d077f02196bc34447ee27f621177d07b1e78e7`; commits posteriores de documentação não alteram o executável.

## Plano em commits incrementais

- [x] 0. Registrar este documento antes de alterar o código.
- [x] 1. Corrigir provas, cobertura, fechamento e memória; adicionar regressões.
- [x] 2. Persistir missões cooperativas, fila sem perda, deduplicação e recuperação; integrar workers.
- [x] 3. Expor progresso compreensível e quadro de campanha na interface; detalhes técnicos expansíveis.
- [x] 4. Executar testes, build e smoke tests; implantar com backup e verificar serviços.

Cada commit de etapa deve atualizar este documento e ser publicado no GitHub. Se interrompido, conferir `git status`, `git log`, este arquivo e o estado dos serviços antes de continuar. Nunca sobrescrever alterações externas nem assumir que um commit foi implantado só porque foi publicado.

## Defeitos demonstrados na análise

1. `VerifyObjectiveCompletion` aceita `unfinished_needs_reallocation`.
2. O mesmo verificador aceita o rótulo `VERIFIED-POC` sem execução associada.
3. `ValidatePoCExecutionBinding` aceita comentário com nome do alvo e asserção tautológica.
4. `ComputeMultiDimensionalCoverage` credita propriedade verificada a teste reprovado.
5. Squad trunca intents acima de cinco; não há fila persistente com retomada.
6. Workers contam candidatos como confirmados antes da prova/revisão.
7. Memória de lições é extraída antes da revisão final; `[FAIL` isolado vira anomalia.

A suíte original passou na análise. Quatro testes novos reproduziram os quatro primeiros problemas. Ausência de findings nas missões antigas não demonstra falsos negativos: é necessário benchmark com falhas conhecidas para afirmar ganho de descoberta.

## Regras de implementação

- Distinguir candidato, execução, prova vinculada e revisão aprovada.
- Tarefa inconclusiva permanece visível; retomar ou adiar explicitamente com motivo, sem loop infinito.
- Deduplicar por alvo/hipótese; uma nova tentativa conserva identidade e histórico.
- Nenhum crédito por texto, número de tokens, severidade alegada ou compilação isolada.
- Crédito de equipe por evidência revisada e refutação fundamentada; sem incentivar achados inventados.
- Toda atualização apresenta ação atual, resultado/limitação e próximo passo em português simples.
- Não mostrar porcentagem global sem denominador real; não inventar progresso em espera.
- Detalhes de código e ferramentas ficam acessíveis sem dominar a conversa.

## Validação e implantação

Rodar regressões e `go test ./...`, testes de concorrência das novas funções, build do backend e validação/build do frontend. Usar banco temporário e fixtures para testes. Antes da implantação, verificar missões em execução; preservar banco/workspaces, backup do binário e runtime web, validar health/API após reinício. Registrar resultado e comandos relevantes aqui.

## Próxima ação ao retomar

A implementação e a implantação estão concluídas. Conferir `git status`, `git log`, `/opt/chainartex/deployed-campaign.json` e os serviços antes de novos trabalhos. Não reaplicar as etapas abaixo: são o histórico. Para medir ganho real de descoberta, a próxima evolução é um benchmark controlado com vulnerabilidades conhecidas, avaliando acertos, falsos positivos, custo e tempo. Esse benchmark ainda não foi executado.

## Entrega da etapa 1

Regressões de conclusão pendente, rótulo sem prova, comentário/asserção trivial e cobertura de teste reprovado agora passam. Candidatos têm status próprio; juiz final promove aprovados. Memória extraída após revisão e revoga conclusões derivadas antigas; falha genérica de teste não vira anomalia aprendida. `go test ./...` passou em 28/11/2026. Verificação léxica reduz falsos vínculos, mas não substitui revisão semântica independente. Produção permanece intacta.

Próxima ação: implementar quests persistentes e recuperação, integrar squad e ferramentas de retomar/adiar, adicionar API de campanha.

## Entrega da etapa 2

Fila SQLite com claim atômico por proprietário, deduplicação por missão/alvo/experimento e recuperação após interrupção sob exclusão do ciclo de vida. Limite de três workers concorrentes não descarta tarefas excedentes. Explorer repassa pistas ao modeler, que repassa ao experimenter; juiz independente encerra a cadeia. `retry_quest`, `defer_quest` e `resume_worker_quests` expõem as decisões. API GET `/api/audits/{id}/campaign` mostra pendências e pontos calculados a partir da revisão atual; revoga crédito refutado. Pontos iniciais: 10 por achado com prova vinculada e juiz aprovado, 3 por candidato refutado pelo juiz; nenhuma pontuação por descarte textual do worker.

Testes passaram: armazenamento concorrente/reabertura/retomada com nove tarefas e integração de oito tarefas mais dois repasses cooperativos; ambos com `-race`. Suítes agent/storage/api passaram. Próxima ação: integrar mensagens simples e painel de campanha no frontend; ainda não implantado.

## Entrega da etapa 3

Cada nova mensagem não humana recebe uma explicação estruturada: etapa, agora, resultado/limitação e próximo passo. Saídas técnicas ficam expansíveis. O executor distingue compilação falha, teste reprovado, teste aprovado e veredito independente. Prompts pedem resumo público curto, sem raciocínio interno detalhado. Frontend inclui quadro da campanha, agentes, repasses, tentativas, pontos e botão para pedir retomada. Histórico antigo é preservado.

`go test ./...` passou; build Next.js/TypeScript e build Go concluídos. Próxima ação: backup e implantação na VM, smoke tests de API/interface, verificar preservação das duas missões existentes e registrar rollback. Nenhuma auditoria nova ou requisição paga foi iniciada para testar.

## Revisão antes da implantação

A revisão acionada diretamente pelo coordenador também revalida o vínculo da prova e grava o veredito. Crédito não duplica uma mesma execução aprovada e é recalculado quando a evidência é invalidada. Teste de revogação adicionado. O mapa não marca uma região como verificada só por receber um intent. Painel lateral mostra os papéis cooperativos atuais e tarefas efetivamente em execução. Suíte Go passou após a revisão.

## Entrega da etapa 4 — implantação verificada

Publicado em etapas no GitHub: `b58ef31` (continuidade antes do código), `88dbf0a` (evidências), `554ad1a` (missões cooperativas), `2ea26b9` (comunicação/interface), `e45cfc7d` (revisão e crédito).

Validação final:

- `go test ./...`: aprovado.
- `go test -race ./internal/agent ./internal/storage -run 'TestCampaign|TestQuest|TestAudit|TestProgress' -count=1`: aprovado.
- Build do backend e `npm run build` no frontend: aprovados.
- API saudável, interface HTTP 200 e endpoint de campanha disponível após reinício.
- Duas missões existentes preservadas; nenhuma missão real iniciada para testar.
- Conferência visual da interface implantada e de fixture local isolada: quadro, tarefa pendente, explicação Agora/Resultado/Próximo e detalhes expansíveis. Fixture não foi inserida no banco de produção.

Release: `/opt/chainartex/releases/campaign-e45cfc7d`.
Backup: `/opt/chainartex/backups/campaign-e45cfc7d`.
Manifesto: `/opt/chainartex/deployed-campaign.json`.
SHA256 do binário: `e3d045b7f7d3eefdb71af7a61d1af8d1cc8f9957213e06232812bd7644546184`.
Serviços: `chainartex-api` e `chainartex-web`.

### Reversão, apenas se necessária

Verificar primeiro se há missão ativa; interromper de forma controlada antes de reverter. Parar os dois serviços. Preservar uma cópia do estado atual. Restaurar `internal`, `cmd`, `web`, `web-runtime`, `bin`, `go.mod`, `go.sum` e `README.md` do backup acima para `/opt/chainartex`, conservando proprietário `sherlock:sherlock`; iniciar os serviços e verificar `/api/health` na porta 8090 e interface na 3000. A tabela nova é aditiva: não restaurar automaticamente o banco antigo, pois isso perderia atividade posterior. O snapshot SQLite do backup serve para recuperação explícita de desastre, com os serviços parados e após preservar banco/WAL/SHM atuais.

### Limites da validação

As regressões demonstram correções de integridade e retomada; não demonstram aumento de descobertas em contratos reais. A vinculação léxica de testes é uma barreira conservadora, não uma prova formal; a revisão independente continua necessária. Mensagens antigas mantêm seu formato original. Tarefas inconclusivas exigem retomada ou adiamento explícito, e crédito pode ser revogado quando a evidência deixa de ser válida.

## Correção de reconhecimento — concluída e implantada

Pedido: corrigir dificuldades observadas na missão de 28/11. Evidências: clone EIP-1167 marcado como não proxy; buscas RSS irrelevantes; consultas GitHub confundindo arquivo com repositório; ABI decompilada incerta; nenhuma delegação inicial. Plano: detectar clones exatos, filtrar resultados por identidade/domínio, preservar erros HTTP do GitHub, orientar recuperação e delegação com base em arquivos existentes. Validar regressões antes de implantar; preservar missão ativa.

### Explicação em dois níveis — implementação

Cada nova mensagem não humana passa a persistir `metadata.progress.technical` com método, evidência disponível e limite da conclusão. A interface apresenta “Em palavras simples” e “Explicação técnica”, mantendo o registro integral expansível. Evidências são trechos identificados como saída de ferramenta ou relato do agente, sem promover relato a prova. Mensagens antigas indicam quando não possuem explicação técnica estruturada.

Reconhecimento: suporte ao runtime exato EIP-1167 no inspetor e radar; implementação fixa não recebe pontuação de upgradeabilidade. Busca web rejeita resultados incompatíveis com endereço exato/site; isso é filtro heurístico, não certificação de fonte oficial. GitHub rejeita consulta de arquivo no endpoint de repositórios e preserva erro HTTP. Prompt orienta ABI verificada, URL confirmada e delegação de perguntas independentes com arquivos reais; não força tarefas fictícias nem garante comportamento do modelo.

### Validação e implantação da correção

`go test ./...`, build Go e `npm run build`: aprovados. Regressões cobrem runtime do clone, falsos resultados de busca, consulta de arquivo no endpoint errado, preservação de HTTP 403 e explicações em dois níveis. Os testes detectaram um lembrete de cooperação que deslocava o pedido mais recente: removido; conversa/anexos/retomada passaram novamente.

Código `09d077f` implantado; API saudável e web HTTP 200. Backup atual: `/opt/chainartex/backups/campaign-09d077f0`. Binário SHA256 `3182a9d5ac5adaf3009a16d081348418ddbfd755410f9031daac3a346fb7af86`. Manifesto atualizado em `/opt/chainartex/deployed-campaign.json`.

A missão ativa foi pausada pelo endpoint de parada, preservada e retomada no turno 6 após atualização. A pausa cancelou operações em andamento, registradas como interrompidas; elas podem precisar ser repetidas. Na implantação havia uma missão, preservada integralmente; as duas mencionadas na entrega anterior são o estado histórico daquela implantação. Interface e API confirmaram a mensagem nova com explicação técnica persistida. Histórico antigo permanece sem reconstrução artificial.

Limites: filtragem web é heurística; reconhecimento de clone cobre runtime EIP-1167 exato, não todas as variantes. Delegação e escolha correta de ABI/repositório receberam orientação explícita no prompt; não há garantia de obediência do modelo nem benchmark de ganho de descobertas. Explicações técnicas usam método conhecido e trechos identificados das mensagens/saídas, não uma chamada extra de IA. Próxima retomada: conferir manifesto e estado da missão, sem reinstalar esta etapa.

## Equipe com dois modelos e credenciais — implantada

Pedido: usar duas chaves NVIDIA da VM para cooperação rápida sem análise rasa; preservar Kimi/max para hipóteses difíceis e revisão. Implementar credencial separada para exploradores Lightning, roteamento por papel, repasse persistente com fonte e limitação, e delegação inicial efetiva baseada em arquivo real. Nunca promover consenso textual a prova. Localização da segunda chave em investigação, sem expor valores. Testes com provedores simulados devem verificar chave/modelo/payload e entrega da pista ao próximo papel antes de ativação real.

### Retomada em 28/11 — equipe híbrida implementada

Exploradores usam `CHAINARTEX_FAST_LLM_MODEL` e `CHAINARTEX_FAST_LLM_API_KEY`; modeler/experimenter/revisor mantêm o cliente principal e Kimi/max. Sessões com endpoint/credencial próprios não recebem a chave global dos exploradores. Repasse persistido inclui nó, tarefa, agente de origem e ressalva de que o relato exige verificação. Mensagens mostram modelo configurado no início e modelo efetivamente utilizado nas respostas, incluindo fallback.

Lightning recebe `chat_template_kwargs.enable_thinking=true` e orçamento explícito `CHAINARTEX_FAST_REASONING_BUDGET` (16384 por padrão), com espaço adicional para resposta. Referência: https://build.nvidia.com/nvidia/nemotron-3.5-lightning-30b-a3b/build . Isso não reduz o esforço do Kimi.

Credenciais adicionais localizadas nos perfis de modelos do PostgreSQL do Artex. Somente configurações foram consultadas; conversas não foram lidas. Material secreto permanece na VM, fora do repositório e dos logs.

`go test ./...` e teste `-race` de roteamento/campanha passaram; fixture verifica cabeçalho de autenticação, modelo por papel, parâmetros de raciocínio e entrega da pista ao modeler. Build Go aprovado. Não há benchmark de ganho de descobertas; não foi implementada delegação inicial automática adicional. Implantação desta etapa ainda pendente neste commit.

### Implantação da equipe híbrida concluída

Código `8d9bd45a68a0a50a03cbf9c66bd3c4cfad9e4a85`; release `hybrid-8d9bd45a`; SHA256 `96564ce5158e46c0e75586c9356b97c736cf1c90b54ecf621969a410e8f81f05`. Backup do binário, ambiente, manifesto e SQLite em `/opt/chainartex/backups/hybrid-8d9bd45a`. Manifesto em `/opt/chainartex/deployed-campaign.json`. Esta é a versão corrente; releases anteriores neste documento são histórico.

Uma missão preservada e retomada, observada em `running`, turno 16. API `ok`, uma missão ativa, interface HTTP 200. Ambiente do processo conferido: Kimi K3.1 Pro/max, Lightning nos exploradores, orçamento 16384 e duas chaves distintas carregadas; nenhum valor secreto exibido. O chat do Artex não foi consultado.

Smoke tests reais de inferência com pergunta aritmética simples tiveram sucesso nos dois modelos. Isso valida acesso, não qualidade de investigação nem ganho de desempenho. Comunicação entre papéis e credenciais foi validada com provedor simulado; ainda não se demonstrou ganho em achados reais nem se confirmou um novo achado. A delegação depende do coordenador e dos arquivos disponíveis.

Retomada: conferir este manifesto e estado do serviço antes de qualquer reinstalação. Rollback desta etapa: parar controladamente missões, preservar dados atuais, restaurar `chainartex` no diretório bin, `chainartex.env` em `/etc/chainartex.env` e `manifest.json` no manifesto a partir do backup; reiniciar API e retomar somente as missões antes ativas. Não restaurar SQLite antigo automaticamente.

## Planejamento rápido — 28/11/2026

Pedido retomado: reduzir a espera entre ações e manter atividade contínua. O endpoint de atividade mostrou uma chamada Kimi recebendo dados por mais de 90 segundos; isso evidencia geração longa, não travamento da interface.

Adicionado `CHAINARTEX_FAST_PLANNER` (opt-in): somente a seleção de ações usa o cliente rápido; modeler, experimenter, PoC-Prover e revisão mantêm o cliente principal. `CHAINARTEX_FAST_MAX_OUTPUT_TOKENS` limita a geração rápida sem alterar o cliente principal. A configuração pública/health expõe modelo rápido e limites, sem credenciais. Na VM, perfil planejado: Lightning, orçamento de raciocínio 2048, saída 4096; Kimi permanece em max para análise e revisão. A alternativa automática de modelos continua disponível em falhas do provedor.

Validação: `go test ./...` passou; regressões verificam roteamento opt-in, preservação de modelo/credencial/raciocínio dos papéis profundos e limite real enviado na requisição HTTP. Build local concluído. Não foi iniciada auditoria externa para testar. Ganho de tempo ainda depende de medição em produção e disponibilidade do provedor.

Implantado o commit `41ae3fe` na VM. Backup de executável, ambiente e SQLite em `/opt/chainartex/backups/fast-planner-20261128T213634Z`; registro em `/opt/chainartex/deployed-fast-planner.json`. SHA-256 do binário local e remoto idêntico: `ec492108b48bade2b640cfa3df4507c2f5d6c440933b1fb458552d109bd1a5e7`. Health retornou `ok`, banco íntegro e uma missão recuperada; API e web ativos. O endpoint de atividade confirmou chamada real ao Lightning após a retomada. Teste de corrida dos roteamentos híbrido/planejador passou. Não se afirma ganho percentual ou tempo garantido sem benchmark comparativo.

## Investigação rotineira no modelo rápido — 28/11/2026

O operador confirmou que deseja acelerar a investigação, além do planejamento. Metadados da missão mostraram somente dois experimenters ativos; ambos usavam Kimi. Adicionado `CHAINARTEX_FAST_WORKERS` (opt-in): explorer, modeler e experimenter passam ao cliente rápido. Não altera papéis persistidos nem evidências; o PoC-Prover do worker continua chamando `clientForSession`, e a revisão final conserva o cliente principal. Papéis desconhecidos/revisão também permanecem no principal. O fallback já existente pode usar outros modelos em falhas do provedor.

Validação: `go test ./...`, build e testes de corrida de campanha/roteamento passaram. A integração executa a fila e seus repasses tanto com o modo antigo quanto com workers rápidos, verificando modelo e credencial em cada requisição. Regressões cobrem preservação da revisão, isolamento de credenciais e provedor diferente. Implantação usará Lightning com raciocínio 2048 e saída 4096; Kimi max permanece para provas/revisão. Não foi iniciada auditoria externa para validação.

Implantado `90bfe4d` com backup em `/opt/chainartex/backups/fast-workers-20261128T214302Z` e registro `/opt/chainartex/deployed-fast-workers.json`. Binários local/remoto com SHA-256 `056d674ebee27d85d38f7c1f43f78738fce4555f4541cf3387052da86a7b9d68`. API e web ativos, health `ok`, `fast_workers=true`, uma missão recuperada. Às 21:43:11 UTC, o endpoint de atividade confirmou duas chamadas simultâneas ao Lightning, ambas recebendo dados na primeira tentativa. Isso confirma uso real pelos trabalhadores; não constitui benchmark comparativo de velocidade ou qualidade.

## Substituição do modelo principal — 28/11/2026

O operador pediu substituir Kimi por um modelo mais rápido. Escolhido o Lightning já funcional nos workers. Novo perfil: Lightning principal com orçamento de raciocínio 4096 e saída 8192; planejamento/workers seguem com 2048/4096. As etapas de prova e revisão continuam separadas, agora usando o mesmo modelo base em chamadas independentes. Não se afirma equivalência de qualidade com Kimi.

Adicionados `CHAINARTEX_REASONING_BUDGET` e `CHAINARTEX_DISABLE_MODEL_FALLBACK`; este último impede retorno automático aos modelos NVIDIA embutidos, incluindo Kimi. Sem modelo explícito, sessões do provedor configurado agora respeitam `LLMModel`. Configuração de saída principal passa ao cliente. A missão atual terá o modelo persistido atualizado com o serviço parado, após backup. Outros provedores de reserva não estão configurados na VM.

Validação: suíte `go test ./...`, build e testes de corrida do roteamento passaram. Regressões verificam ausência de fallbacks, orçamento separado e respeito a modelos explícitos/provedores diferentes. Uma chamada neutra de conectividade ao Lightning com a credencial principal respondeu em 0,64 s; não é benchmark de auditoria. Não foi iniciada auditoria externa para validar a mudança.

Implantado `6d9e322`; backup `/opt/chainartex/backups/primary-lightning-20261128T214614Z`, registro `/opt/chainartex/deployed-primary-lightning.json`. SHA-256 local/remoto: `8a82eee170cd91a72e6b1063d51b3ec3efa7dc898a50308f148e83bab740950c`. Atualizado o modelo persistido da missão `567e3581-3263-46e4-a595-5fa5330909f1`. API/web ativos; health `ok`, uma missão retomada, principal Lightning e fallback de modelos desativado. Atividade confirmou nova chamada ao Lightning e nenhuma chamada Kimi após reinício. Missões antigas não ativas com modelo explícito não foram alteradas.

## Continuidade defensiva local — 29/11/2026

Nova autorização: somente melhorias incrementais e validação local, sem implantação,
merge, auditorias externas ou transações reais. Este escopo substitui autorizações
históricas de implantação acima. Base remota conferida: `5c4ab29`; somente `main`
existia no remoto. Checkout principal local limpo e preservado; trabalho em clone
separado, branch `fix/local-evidence-integrity`.

Etapa P0.1: fechamento agora exige carregar o snapshot antes de verificar conclusão.
A barreira foi separada da interpretação de evidências e cobre falha de armazenamento
em modo normal e hunt. Testes focados e suítes agent/evm/api passaram. Nenhuma VM
foi acessada. Próximo: integridade do radar, cobertura e benchmark local.

Etapa P0.2: radar separado de auditorias. A rota antiga de abertura responde 410;
a atualização periódica apenas consulta mercado. Nenhuma seleção por risco ou
classificação de liquidez falsa está ligada ao fluxo. USD do provedor permanece
reportado; saldos brutos têm bloco, horário e status individual. Falha parcial,
retorno vazio/malformado e pools não suportadas são indeterminados. Preços fixos
e multiplicadores de saldo foram removidos. Interface expõe a distinção.
Regressões evm/api passaram com RPC simulado, sem chamadas externas.

Etapa P0.3: cobertura deixou de aceitar títulos, descrições, nomes em código gerado,
compilação ou mensagens do terminal como execução. Caminhos de leitura são exatos;
contratos homônimos em arquivos diferentes não colapsam. Dimensões dinâmicas sem
instrumentação ficam explicitamente `unmeasured`, inclusive no texto exibido.
Duas expectativas antigas que creditavam texto foram atualizadas; regressões
adversariais novas e `go test ./...` passaram. O benchmark seguinte interpreta LCOV
produzido localmente, sem inserir crédito artificial nas missões existentes.

Etapa local.4: benchmark e modelo de compilador separados da orquestração.
Reprodução, versões, hashes, resultados e limites em `benchmarks/local/README.md`.
Três execuções isoladas: 2 TP / 2 TN / 0 FP / 0 FN; LCOV 6/9 linhas; 191, 457 e
561 ms. Compilador/LCOV idênticos nas três. Não é benchmark de descoberta por IA
nem comparação executada com ARTEX. Semantics local preserva AST, referências,
herança, assinaturas sobrecarregadas e layout de armazenamento; não substitui
integralmente o analisador heurístico das missões.

Revisão final: preservados relatos por fonte/pool, sem escolher automaticamente o
maior USD. Retornos não finitos/negativos do provedor não entram como valores
válidos. Testes locais de proveniência passaram. Suíte Go completa, regressões com
`-race`, build Go e build Next.js/TypeScript passaram. Nenhum teste consultou
contratos públicos para auditoria; o radar foi validado com respostas simuladas.
Checkout original continua limpo em `5c4ab29`; nenhuma implantação ou merge feito.
A cobertura dinâmica das missões permanece indeterminada até existir integração
instrumental confiável; somente o benchmark local fornece LCOV nesta etapa.

Entrega publicada na branch `fix/local-evidence-integrity`, PR de revisão em
https://github.com/glaudsonvilela/chainartex/pull/1 (draft). Última suíte completa e
regressão de concorrência do radar passaram após o ajuste de proveniência.
Próxima retomada: revisar o PR e seus limites; implantação e merge dependem de nova
autorização específica. Não retomar os procedimentos históricos de VM acima.

## Benchmark de descoberta pelo planner — 29/11/2026, em andamento

Autorizado prosseguir após leitura integral da conversa de estudo. Usuário escolheu
usar o Codex autenticado, sem consultar VM ou extrair credenciais. Perfil de teste
usa o loop unificado real do ChainArtex, com inferência via Codex CLI e fronteira
de ferramentas fechada. Não representa ainda o conjunto completo de workers,
memória entre missões e juiz de produção.

Quatro fixtures locais com identidades neutras, gabarito fora do contexto, banco
novo por caso, limites de turnos/tokens/prazo. O agente escreve seu próprio teste;
o avaliador executa a mesma propriedade no original e no controle corrigido.
Somente falha original + sucesso no controle pode comprovar descoberta positiva.
Execuções geradas ficam em namespaces isolados de rede, processos e arquivos.
Falhas de infraestrutura e abstenções são separadas de contratos negativos.

Regressão adicional do executor: um teste Solidity malformado inicialmente era
classificado como falha de infraestrutura, o que impediria pontuar uma correção
posterior do agente. Agora permanece `Invalid` e pode ser corrigido no turno
seguinte. A regressão foi reproduzida e passou após a correção. Isso não transforma
compilação em prova; continuam obrigatórias execuções original/controle distintas.

Etapa concluída: duas repetições formais em b52afa7, 8/8 tentativas, 4 TP e 4 TN,
zero FP/FN/abstenções/não avaliados; 254,428 s. Evidências e limites em
`benchmarks/discovery/RESULTADOS.md`. Testes Go completos, regressões com race,
vet do benchmark e build do backend aprovados após a correção de compilação.
A medição não inclui workers/juiz de produção e não compara desempenho ao ARTEX.
Continua proibido retomar VM, merge ou auditorias externas sem nova autorização.

## Atualização autorizada da instalação e modelo — 29/11/2026

O usuário autorizou explicitamente atualizar a interface existente para a versão
da branch revisada e, em seguida, substituir a IA por MiniMax M3.1. Essa autorização
substitui a restrição anterior de não implantar nesta etapa; não autoriza merge ou
retomada de auditorias externas.

Implantado backend/source c5ce030 e frontend d0bdeef (rótulos passam a mostrar o
modelo configurado, removendo anúncios fixos de Kimi). Testes Go completos e
builds Go/Next.js/TypeScript passaram. API saudável, web HTTP 200, SQLite íntegro,
missão preservada em paused ao concluir a implantação, e zero missões ativas.
Antes da troca de modelo, a consulta inicial já retornava zero missões; não houve
remoção pelo script de configuração. O usuário confirmou que excluiu
a missão pela interface e pediu mantê-la excluída. Backup anterior preservado;
nenhuma restauração realizada.

O catálogo autenticado NVIDIA retornou `minimaxai/minimax-m3.1-flash`; esse é o
MiniMax M3.1 disponível no provedor. Configurados modelo principal, modelo dos
trabalhadores/planejador rápido. Não havia missão persistida nessa etapa. Credenciais
existentes preservadas. Fallback de modelos permanece desativado. Budgets exclusivos
do Nemotron zerados; o cliente não envia esse parâmetro ao MiniMax.

Smoke test apenas com mensagem curta: principal respondeu OK; trabalhadores tiveram
um timeout na primeira tentativa e responderam OK na repetição em streaming. Não
foi feita auditoria para testar. Isso não é benchmark de qualidade ou latência do
MiniMax; os resultados de descoberta anteriores continuam sendo do Codex.

Backup da aplicação/configuração e snapshot SQLite:
`/opt/chainartex/backups/defensive-c5ce030-20261130T013324Z`.
SHA256 backend: `4bd6f6fc049a7a01342434ce309c6f32ea3691609070a65fa5334604fca6c55b`.
Backup anterior à troca de modelo: `/opt/chainartex/backups/minimax-m31-20261130T013732Z`.
Backup do frontend: `/opt/chainartex/backups/ui-d0bdeef`.
Manifestos na VM: `deployed-defensive.json`, `deployed-minimax.json` e
`deployed-ui-model-label.json`. Os manifestos antigos são histórico.

Para reverter, conferir e parar missões/serviços primeiro, preservar o estado
corrente e restaurar arquivos da aplicação e ambiente dos backups apropriados.
Não restaurar automaticamente SQLite antigo. Para desfazer só o modelo, restaurar
o ambiente anterior e o campo llm_model da missão conforme snapshot, mantendo os
demais dados. Nenhuma alteração em main ou merge foi feita.

## Radar com reserva mínima e rede automática — 29/11/2026

Pedidos incrementais: melhorar filtro de liquidez, abrir verificação local/autorizada
pelo botão e detectar rede no chat. Branch separada fix/market-reserve-filter,
PR https://github.com/glaudsonvilela/chainartex/pull/2, baseado no PR #1 sem merge.

Implantado 007be67. Critérios e limitações em docs/RADAR-LIQUIDEZ.md: USDC nativo
em Uniswap V2 de cinco redes; formatos sem suporte e RPC inconclusivo são
excluídos, não certificados como liquidez falsa. Formulário de análise exige
cópia local/autorizada; metadados de mercado não viram alvos externos.
Rede automática usa nomes/hosts exatos, não varredura on-chain. Prévia e criação
compartilham o resolvedor. Endereço sem rede e mensagens conflitantes exigem
correção em vez de fallback silencioso.

Suíte Go completa, regressões race, build Go e Next.js/TypeScript passaram.
Smoke da API: Base/Arbitrum detectadas (200); endereço sem rede e conflito
rejeitados (400). API saudável, zero missões, MiniMax preservado.
Backup: `/opt/chainartex/backups/market-reserve-007be67-20261130T015206Z`.
Manifesto: /opt/chainartex/deployed-market-reserve.json.
Nenhuma auditoria ou transação real iniciada para validação.

Validação visual concluída: modo conservador padrão, mínimos em USDC, resumo de
exclusões, botão abrindo formulário local com início desabilitado sem caminho/
autorização, e prévia “Rede: base (detectada)”. Texto de teste removido. Nenhuma
missão criada. Filtro conservador restaurado após testar o formulário no modo
reportado. Consulta de mercado conservadora: 119 relatos, 32 examinados, zero
aprovados, 32 sem suporte e 87 não examinados; 1.807 ms. Isso mede comportamento
de exclusão/cobertura da amostra, não precisão geral ou descoberta de falhas.

## Recuperação controlada de compilador — 30/11/2026

Usuário relatou `can't install missing solc 0.8.23 in offline mode` e pediu que os
agentes resolvam a dependência automaticamente, com acesso à internet. Não foram
lidas conversas ou evidências de missões: somente código, configuração não secreta,
versões de ferramentas e contagem de estados das missões.

Branch `fix/compiler-recovery`, baseada em `90b4b2a`. O executor compartilhado
reconhece esse diagnóstico exato, baixa a versão publicada de linux/amd64 de
`https://binaries.soliditylang.org/linux-amd64/`, valida SHA256 contra o índice
oficial e publica o binário atomicamente no cache do usuário. Não executa comandos
sugeridos pelo modelo nem aceita URL de download do modelo. Uma repetição por
invocação, prazo total de 120 s, cooldown de 5 minutos após falha de provisionamento.
`CHAINARTEX_COMPILER_AUTO_INSTALL=false` desabilita o provisionamento automático.
Preparação acessa internet; teste mantém ambiente sanitizado e modo offline.

Não muda pragma nem fontes do projeto: a repetição usa explicitamente a versão
exata ausente. Projetos que exigem múltiplas versões incompatíveis podem continuar
bloqueados; não há recuperação genérica de imports, erros de código, permissões,
forks/RPC ou falta de ferramentas. A recuperação não é aplicada a `anvil_fork`.
Cache verificado exige acesso ao índice; sem rede o provisionamento pode falhar.
A mitigação existente de fallback quando namespaces não estão disponíveis permanece
inalterada; não é isolamento completo de filesystem/processos.

Classificação exige evidência positiva de compilação/execução: erro de infraestrutura
não vira `compiled=true`. Interface identifica compilador ausente como preparação
bloqueada, inclusive diante de título legado contraditório. Histórico persistido
não é reescrito.

Validação: suíte `go test ./...` e regressões `-race` de compilador/progresso passaram.
Smoke opt-in local com contrato sintético, compilador fixado em 0.8.23 e cache novo:
download oficial, SHA256, repetição offline e 32/32 execuções aprovadas, 3,24 s
para o teste completo. Nenhum contrato público foi auditado. A primeira fixture
sem versão fixa gerou diagnóstico diferente (nenhuma versão disponível); esse
caso permanece explicitamente fora da recuperação automática.

Implantação pendente: uma missão estava `running` na consulta agregada. Binário
preparado, sem reiniciar ou interromper a missão. Aguardando escolha do operador
para a janela de atualização; não ler o chat nem retomar auditorias automaticamente.

Revisão adicional de ferramentas: Slither podia retornar JSON `success:false` e
ser marcado como sucesso pelo integrador. Agora preserva `error` e retorna falha
sem achados. Regressão usa executável simulado, sem auditar código externo.
O usuário confirmou que pausaria a missão e o estado agregado foi conferido como
`paused`; autorizada a aplicação sem retomar automaticamente a missão.

Implantado `9b34702` com backup em
`/opt/chainartex/backups/compiler-recovery-9b34702-20261130T025246Z` e manifesto
`/opt/chainartex/deployed-compiler-recovery.json`. SHA256:
`8529f8969013c67302fbd3a83b991ab4700fe68cb1e1f93a6c81f9414a22e09c`.
Health ok e uma missão preservada como paused. Smoke sintético na própria VM,
como usuário sherlock: recuperação 0.8.23 e 32/32 execuções, 4,04 s. Não retomada.

Revisão ampliada solicitada: argumentos nativos malformados eram silenciosamente
convertidos em mapa vazio; parser agora rejeita com orientação concreta. Validação
de tipos/campos obrigatórios antes do despacho; schema de array de intents ganhou
items. Workers de protocolo textual deixam de receber catálogo nativo do planner,
que não corresponde às suas ações. Testes estruturais de 39 schemas, chamadas
inválidas/corrigidas, lote rejeitado antes de executar, cooperação com provedor
simulado, suíte Go completa e race passaram. Esta revisão ainda não foi implantada:
usuário pediu comparação minuciosa do núcleo com ARTEX antes de ampliar alterações.

## Integração Norma e integridade de ferramentas — 30/11/2026

Pedido: implementar diferenças do núcleo e incorporar Norma. Branch separada
`fix/tool-runtime-integrity`, iniciada em `13966d6`, checkout inicialmente limpo.
Sem subagentes, leitura de chat, auditoria externa, transações ou implantação.

- `8b700df`: histórico nativo conserva IDs e todos os resultados; payloads OpenAI/
  Anthropic próprios; pares inválidos rejeitados; compactação respeita lotes.
  Handlers de texto continuam explicitamente indeterminados, sem inventar sucesso.
- `6cf7db3`: opcode sensível isolado é candidato informativo, não vulnerabilidade
  confirmada; regressão para DELEGATECALL, SELFDESTRUCT e CALL.
- Norma v0.4.13 fixada via BaaRai/Norma; Go mínimo 1.26.3. Validação dos schemas
  nativos passa pela biblioteca, com normalização de `required` para `[]any`.
- Ciclo real Norma em `internal/normaruntime`, exposto por `norma-review`, com
  ferramentas somente de leitura de Solidity local, permissões, limites, contexto,
  compactação e transcrito opcional. Retomada explícita vinculada à raiz original.

Validação: suíte `go test ./...` passou; regressões selecionadas com `-race`
passaram; pacote Norma repetido com race após vincular raiz da sessão passou;
build de `cmd/chainartex` passou. Cenário integrado: três chamadas, duas rejeições
corretas (argumento ausente e saída da raiz), uma leitura válida, três IDs
preservados; retomada com zero reexecuções de ferramentas. Tudo com fixtures e
provedor simulado. Nenhuma melhora de descoberta ou compatibilidade real
MiniMax/NVIDIA foi medida.

Estado: integração inicial funcional, não migração integral. Loops antigos,
scheduler em ondas, campanhas, Foundry e juiz ainda precisam convergir para o ciclo
comum após adaptação dos resultados tipados. Não afirmar implementação de todas
as diferenças nem paridade com ARTEX. Ver `docs/NORMA-INTEGRACAO.md` para uso,
componentes da biblioteca, limitações e comandos de verificação. VM permanece no
estado anteriormente implantado; não confundir publicação do código com ativação.

## Núcleo local conduzido pela Norma — etapa em validação

Branch `feat/norma-local-core`, baseada em `b637083`. Pedido posterior: aproximar
o núcleo do ARTEX mantendo adaptação blockchain. Migração efetiva do planejador
local limitado, workers ancorados locais, prover local e benchmark para sessões
Norma; despacho Solidity extraído em callbacks, esquemas vinculados por papel.
Ponte preserva cliente/provedor configurado e separa total de tokens conhecido de
breakdown desconhecido. Preservados contexto salvo e gastos na retomada, gates de
finish, fila e revisão de evidências. Ferramentas externas não são registradas no
núcleo local, e quests fora da raiz são recusadas antes de reenvio.

Modo contínuo e fluxos externos não foram migrados nem ampliados. Não afirmar
cópia integral ou paridade com ARTEX. Ainda há handlers retornando texto cujo
status fica indeterminado; revisão/execução/prova continuam separados. Não houve
implantação, merge, leitura de conversas pelo assistente ou auditoria externa.

Validação da etapa: suíte Go completa, build backend, go vet nos pacotes alterados
e regressões race de sessões/planejador/campanha/retomada aprovados. Regressão
adicional impede executar resposta já superada por nova orientação do operador;
a orientação permanece pendente para continuação, inclusive na janela de finish.
Aviso de procedência e licença Apache-2.0 da dependência incluídos em third_party.
Benchmark real com Codex, quatro fixtures e duas repetições, iniciado sobre
`d18addd` limpo; resultado será registrado ao término, sem generalizar para produção.

Benchmark concluído sobre d18addd limpo: 8/8 tentativas, TP=4, TN=4, FP=0, FN=0,
sem abstenções/não avaliados; 239,932 s; 251.888 tokens de entrada, 4.210 de saída,
128.384 de entrada em cache. Baseline anterior: mesmos acertos, 254,428 s,
242.885 entrada/4.133 saída. Não atribuir diferença temporal à biblioteca; tokens
cresceram e as medições não isolam uma única variável. Apenas quatro fixtures,
duas famílias didáticas, duas repetições. Sem comparação real com ARTEX ou medição
do pipeline completo de workers/juiz. Manifesto e reprodução em benchmarks/norma.

PR inicial de integração: #4 (base fix/compiler-recovery).
PR de migração local: #5 (base fix/tool-runtime-integrity).
Suíte Go final, testes race relevantes, build e go vet aprovados. VM não alterada.

## Resultados de ferramentas e confirmação conservadora — 30/11/2026

Branch `fix/norma-tool-outcomes`, baseada em `946334c`, checkout inicialmente
limpo. Resultado por chamada preenchido exclusivamente pelo host (excluído do
JSON do modelo): leitura de código, Slither e Foundry/fuzzer nos três adaptadores
Norma. Falhas/rejeições propagam IsError; texto não classifica sucesso. Compilação
sem teste aprovado permanece inconclusiva: os booleanos disponíveis não distinguem
toda falha de infraestrutura de falha de propriedade. Aprovação não confere prova.
Handlers ainda sem resultado estruturado continuam indeterminados.

Leitura usa os.Root para impedir saída por symlink e retorna erro tipado. Prover
não confirma prova quando snapshot falha ou vínculo está ausente; antes, erro de
snapshot podia deixar a confirmação prosseguir. Não reescreve histórico existente.

Validação: suíte Go completa, regressões race de Norma/resultados/campanha/retomada,
build e vet passaram. Teste live opt-in usa MiniMax configurado, banco temporário,
fixture sintética, leitura e finish; não mede descoberta ou workers/prover completos.
Usuário autorizou credencial NVIDIA existente e implantação nesta etapa. Credencial
permanece na VM e não é exibida. Antes da implantação: somente contagem agregada,
uma missão paused. Resultado live e manifesto serão registrados após a validação.

Validação real concluída: `minimaxai/minimax-m3.1-flash` / NVIDIA, sem fallback,
1 read_code, 2 turnos, 2.361 tokens totais, 95,371 s, completed. Fixture sintética,
banco temporário; não é benchmark de descoberta nem validação integral do juiz.

Implantado `7df67c3` após autorização explícita: API e web ativos/HTTP 200;
contagem antes/depois: uma missão paused. Nenhuma retomada automática, nenhum
merge em main. SHA256 do binário:
`576de0d4b7df96f89f2c094547ef4f6ca74eac185f98469ce076a355879fc513`.
Backup de binário e SQLite:
`/opt/chainartex/backups/norma-tool-outcomes-7df67c3-20261130T034816Z`.
Fonte correspondente preservada em
`/opt/chainartex/releases/norma-tool-outcomes-7df67c3`; binário ativo em bin/.
O checkout antigo na raiz não foi sobrescrito: consultar o manifesto antes de
recompilar ou implantar. Manifesto: `/opt/chainartex/deployed-norma-tool-outcomes.json`.
Frontend e configuração do provedor preservados. Norma continua restrita a missões
locais com HuntMode=false; missão contínua/externa usa o caminho legado.
PR #6 empilhado sobre #5. Ainda faltam tipar todos os handlers, reconciliar journals
após crash e medir workers/prover/juiz completos com MiniMax; não afirmar paridade.

## Registro comum de execução local — 30/11/2026

Branch `fix/norma-local-journal`, baseada em `e2310fa`, inicialmente limpa.
Planejador, worker e prover Norma passam pelo mesmo registro durável SQLite.
A admissão é atômica: recusa chamada duplicada e operação mutante com mesmo
alvo/ação/argumentos canônicos ainda started/interrupted, mesmo com outro ID.
Resultado estruturado limitado é persistido antes de ser devolvido à sessão.
Transcrito da Norma não autoriza replay. Finish não aceita operações locais
pendentes; recuperação após reinício pausa a missão local quando há incerteza.
Leituras podem ser repetidas com novo ID. Operações desconhecidas são conservadoras.

Teste concorrente: 12 disputas, uma única admissão. Reabertura conserva bloqueio.
Falha simulada entre efeito e gravação não repete ação, bloqueia finish e pausa
recuperação. Regressões de campanha, retomada, Norma e journal passaram com race;
suíte Go completa passou. Contexto da nova sessão recebe projeção limitada dos
últimos resultados duráveis, identificada como dado e não instrução.

Limite: isto não é transação distribuída entre SQLite, arquivos e processo externo,
nem garantia universal de exactly-once. Operação incerta exige reconciliação da
sua evidência; não há confirmação automática de efeitos após crash. Modos externos
ou contínuos permanecem fora dessa migração. Nenhum chat de usuário foi consultado.

Leitura de funções agora retorna estado tipado (incluindo função ausente e
resolução de herança) com leitura confinada via os.Root. Extração continua léxica,
não substitui AST compilada. Finish rejeitado é IsError; sucesso exige verificador.
Teste opt-in adicional cobre protocolos worker/prover e juiz num caso negativo
sintético; não gera prova ofensiva nem mede descoberta. Credencial NVIDIA usada
somente pelo processo isolado de teste na VM. Limite HTTP 429 observado durante
esta tentativa: não atribuir indisponibilidade do provedor ao contrato analisado.

Teste real de protocolos concluído, apesar de 429 transitório recuperado dentro
 das tentativas limitadas: MiniMax M3.1 Flash/NVIDIA; worker e prover leram a fonte
 e encerraram; juiz disponível rejeitou a alegação falsa. 172,362 s, 3.888 tokens
 dos papéis e 1.570 do juiz (5.458 total). Nenhuma prova executável foi gerada:
 esse resultado mede protocolo e um caso negativo, não descoberta integral.

Implantado `3207c96` sob a autorização vigente de atualização, com backup
`/opt/chainartex/backups/norma-local-journal-3207c96-20261130T040304Z`.
Manifesto `/opt/chainartex/deployed-norma-local-journal.json`; fonte correspondente
em `/opt/chainartex/releases/norma-local-journal-3207c96`.
SHA256: `bbb6400ca90aff19fdce275e6d8486c3bce0e64fde72a2a108376b836c1675f4`.
API saudável, uma missão paused antes/depois, nenhum merge em main.
PR #7 empilhado sobre #6. Critérios de paridade e lacunas detalhados em
`docs/ARTEX-PARIDADE.md`: scheduler por eventos, compactação de grafo, modo contínuo
 e pipeline integral medido não estão concluídos. Não afirmar adaptação completa.

## Projeção limitada do grafo local — 30/11/2026

Branch `feat/local-graph-context`, baseada em `148bd70`, checkout inicialmente
limpo. Continuação defensiva: reduzir contexto sem modificar registros, status,
cobertura ou critérios de prova. Novo leitor transacional de grafos recupera
explorações, relações, contratos e seus metadados; não consulta mensagens/eventos.
Evidência JSON inválida produz erro em vez de ser silenciosamente descartada.

A projeção tem teto de 12.000 bytes, prioriza pendências e dependências de prova,
conta omissões (inclusive prioritárias) e mantém IDs/âncoras/vínculos. Só considera
frias observações explicitamente encerradas há mais de uma hora, sem dependência
prioritária. Não apaga nem reclassifica o grafo. Ciclos são percorridos sem loop.
É projeção determinística de contexto, não cópia do algoritmo cold-graph do ARTEX.

Testes: preservação byte a byte da fonte, dependências, ciclos, omissão explícita,
revisão estável por ordenação, leitura consistente durante escrita concorrente,
rejeição de evidência inválida e independência das tabelas de chat.

Integração: `read_local_graph` recupera por páginas índices, registros originais e
relações dos dois grafos. Revisão SHA256 cobre conteúdo ordenado; página posterior
exige revisão e recusa mistura de versões. Escopo da missão é fixado pelo host,
não por argumento do modelo. Resultados são tipados e registrados como leitura.
O planejador local usa a projeção; histórico/evidências recentes são preservados.
Não exposto aos fluxos externos/contínuos.

Medição sobre o mesmo grafo sintético de 1.005 registros: resumo anterior 208.504
bytes, projeção 11.908 bytes, 901 registros omitidos da primeira visão, zero das
cinco pendências prioritárias omitidas. Não é medição de tokens ou descoberta.
Paginação recupera exatamente JSON com Unicode, evidências e metadados de ativos;
teste integrado Norma recupera registro sob demanda. Suíte Go completa, race de
contexto/storage/Norma/campanha/retomada e vet passaram. Limites e reprodução em
`docs/CONTEXTO-GRAFO-LOCAL.md`. Nenhum teste foi feito com chat/contrato público.

Implantado `35c2a21` sob a autorização vigente de atualização. Processo ativo com
SHA256 `d247c460bf9ad7112cf92e40c244cde2f2626a056b509785e815f7bffcfd0186`.
API e web ativos/HTTP 200; uma missão paused antes/depois, sem retomada automática.
Backup `/opt/chainartex/backups/local-graph-context-35c2a21-20261130T041644Z`.
Fonte em `/opt/chainartex/releases/local-graph-context-35c2a21` e manifesto
`/opt/chainartex/deployed-local-graph-context.json`. Frontend/provedor preservados;
nenhum merge em main. PR #8 empilhado sobre #7. Não houve nova chamada paga de IA:
esta etapa foi validada com fixtures/provedor simulado. Scheduler por eventos,
modo contínuo e validação integral de descoberta/prova continuam pendentes.

## Contenção defensiva do executor — 30/11/2026

Branch `fix/sandbox-path-containment`, base `f52399f`, checkout inicialmente
limpo. Revisados branches, commit e continuidade antes de editar; nenhum chat de
missão ou banco de produção foi consultado.

- A fronteira de escrita do sandbox rejeita nomes de teste vazios, caminhos,
  caracteres de controle e componentes maiores que 128 bytes antes de executar
  ferramentas. O sanitizador do agente deixa de ser a única defesa.
- As duas rotinas de cópia de fontes usam `os.Root`: links de arquivo para fora
  do projeto são recusados; arquivos e links internos continuam funcionando.
- O runner de invariantes usa ambiente mínimo, em vez de herdar todas as
  variáveis do servidor. Um executável fictício comprova que três variáveis
  secretas sintéticas não chegam ao subprocesso.

Os testes usam diretórios temporários e um executável fictício, sem contratos
públicos, modelo pago ou transações. Não medem qualidade de descoberta. A mudança
não equivale a uma fronteira completa de isolamento: links de diretórios de
bibliotecas, imports/configuração Foundry e o isolamento do processo precisam de
avaliação própria; variáveis mínimas como HOME/PATH continuam disponíveis. Não
se afirma proteção universal contra leitura de arquivos pelo compilador.

Critérios globais de paridade em ARTEX-PARIDADE.md continuam pendentes. Não foi
ampliada orquestração de exploração nem seleção de contratos externos. Nenhuma
implantação ou alteração de estado de missão foi realizada nesta etapa.

Validação desta etapa: `go test ./...`, regressões de contenção com `-race`,
`go vet ./internal/evm`, build e `git diff --check` passaram. Inclui nove nomes
inválidos, rejeição de link externo nas duas rotinas, preservação de fonte/link
interno e teste do ambiente real recebido pelo subprocesso fictício.

## Integridade da revisão final — 30/11/2026

Branch `fix/final-review-integrity`, base `5c7b9db`, checkout inicialmente limpo.
Escopo defensivo: impedir aprovação/conclusão sem evidência consistente, sem
ampliar descoberta, geração de ataques, scheduler ou alvos externos.

Correções:
- Respostas do juiz são decodificadas isoladamente com campos obrigatórios,
  tipos, severidade, status e confiança válidos. Uma resposta parcial não herda
  aprovação de uma tentativa inválida anterior. Disponibilidade é definida pelo
  host; advertência textual de known issue não substitui revisão indisponível.
- O wrapper sem snapshot não promove um rótulo VERIFIED-POC a prova executável.
- Falhas de leitura ou gravação da revisão propagam erro e impedem conclusão.
  Após a revisão, uma nova leitura dos registros verifica aprovação persistida;
  falha deixa a análise pausada e o resumo explicitamente preliminar.
- O finish verifica todos os rótulos de prova persistidos, mesmo quando o resumo
  não os menciona. Flags instrumentais exigem booleanos JSON; strings "true" não
  concedem validação. Identidades duplicadas ou de outra missão são recusadas.
- Verificadores usam EvidenceSnapshot: leitura transacional estrita dos grafos,
  com existência da missão verificada na mesma transação, sem mensagens/eventos.
  JSON inválido aborta; não utiliza campos parcialmente decodificados.
- A campanha exige disponibilidade e aprovação do juiz para crédito validado.
- Saída de Foundry com FAIL não é aprovada porque um outro teste teve PASS,
  mesmo quando o processo retorna código zero.

Validação local: suíte Go completa com 175 testes de primeiro nível aprovados,
quatro explicitamente ignorados (não contados como aprovação), nenhuma falha.
Os subtestes integrados cobrem resposta inválida → paused, revisão de fonte
válida → completed, falha de persistência após aprovação → paused, refutação
válida → completed. São sessões Norma reais com SQLite temporário e inferência
simulada; nenhum teste Solidity ofensivo é gerado. Regressões de concorrência,
vet, build e diff check passaram. Nenhuma credencial, chat de missão, contrato
público ou transação foi acessado nesta etapa; zero chamadas de IA real.

Limitações: não mede descoberta, qualidade de PoC ou paridade com ARTEX; não
valida modelo real. A leitura legada de snapshots continua existindo para a UI;
os gates usam a leitura estrita. Booleanos antigos gravados como strings precisam
de revisão; não há migração que os converta automaticamente em confirmação.
Não há transação distribuída que cubra toda a revisão e seus efeitos externos.
Não houve implantação, migração do modo contínuo ou merge em main.

## Implantação das PRs 9 e 10 — 30/11/2026

Usuário autorizou explicitamente aplicar as mudanças no software. Implantado
`1b4fca4` (inclui contenção do executor e integridade da revisão final), após
confirmar o estado anterior `35c2a21` e duas missões paused. Nenhum chat foi lido.
Backup consistente de SQLite e binário anterior:
`/opt/chainartex/backups/final-review-1b4fca4-20261130T043938Z`.
Fontes e binário correspondentes preservados em
`/opt/chainartex/releases/final-review-1b4fca4`.
Manifesto: `/opt/chainartex/deployed-final-review.json`.

SHA256 do binário e do processo efetivamente em execução:
`d12fd3667df35c27c5f2047820566ac0a362ef602b3535cfaf105eebe315ed82`.
API e web HTTP 200, incluindo interface local em 127.0.0.1:3000. Estados antes e
depois: paused=2. Sem retomada automática, leitura de chats, transação real ou
merge em main. Provedor e frontend não foram modificados. O checkout antigo da
raiz da VM permanece preservado; usar a release/manifesto para identificar as
fontes do processo ativo. Implantação não implica paridade integral com ARTEX.
