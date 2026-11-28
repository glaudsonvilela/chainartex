# Continuidade — campanha cooperativa ChainArtex

## Pedido e autorização

Implementar melhorias no motor de descobertas, missões cooperativas com progresso comprovado e comunicação simples em português em cada atualização. Publicar cada etapa concluída no GitHub. Preparar e validar a implantação na VM Debian existente. Não iniciar auditorias externas para validar essas mudanças.

## Estado atual

- Base: `a41d448` em `main`, repositório `glaudsonvilela/chainartex`.
- Etapa atual: **3 concluída — próxima etapa: validação final e implantação**.
- Fonte de produção: `/opt/chainartex` na VM `sherlock-v62`.
- Checkout de desenvolvimento: `/mnt/sherlock-ssd/chainartex`.
- Produção ainda não alterada por esta campanha.

## Plano em commits incrementais

- [x] 0. Registrar este documento antes de alterar o código.
- [x] 1. Corrigir provas, cobertura, fechamento e memória; adicionar regressões.
- [x] 2. Persistir missões cooperativas, fila sem perda, deduplicação e recuperação; integrar workers.
- [x] 3. Expor progresso compreensível e quadro de campanha na interface; detalhes técnicos expansíveis.
- [ ] 4. Executar testes, build e smoke tests; implantar com backup e verificar serviços.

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

Implementar etapa 1 em `internal/agent/verifier.go`, `internal/evm/coverage.go`, `internal/agent/memory_ledger.go` e respectivos testes. Verificar compatibilidade dos produtores de evidência antes de endurecer os consumidores.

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
