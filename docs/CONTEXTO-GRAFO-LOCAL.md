# Contexto limitado do grafo local

Disponível no planejador Norma para diretório local com `HuntMode=false`.
O armazenamento continua completo. A projeção de até 12.000 bytes substitui o
resumo antigo de grafo na retomada e também está presente no início da sessão.
Orientações do operador, orçamento, histórico e evidências recentes mantêm seus
caminhos próprios; o teto não se aplica ao prompt inteiro.

## Integridade

- Prioriza estados desconhecidos/inconclusivos, achados, execuções de testes,
  referências `poc_run_id`, ancestrais e relações supports/verifies/refutes.
- Observações encerradas há mais de uma hora podem ficar fora da visão inicial;
  quantidade omitida e quantidade prioritária omitida são explícitas.
- Não exclui registros, não altera status/confiança e não calcula novo crédito.
- A conclusão continua consultando a evidência original, nunca a projeção.
- Leitura transacional inclui os dois grafos, sem consultar mensagens/eventos.
  JSON inválido falha explicitamente.

## Recuperação de conteúdo

Ferramenta `read_local_graph`, somente leitura do grafo da missão corrente:

| view | Conteúdo | Unidade de offset |
|---|---|---|
| index | IDs e rótulos das explorações | Registros |
| node | JSON original de uma exploração, incluindo evidências | Caracteres Unicode |
| edges | Relações entre explorações; `id` opcional filtra extremidades | Registros |
| assets | IDs e rótulos do mapa de contratos/funções | Registros |
| asset | JSON original de um ativo, incluindo metadados | Caracteres Unicode |
| asset_edges | Relações do mapa de contratos; `id` opcional filtra extremidades | Registros |

`id` é obrigatório para node/asset. Cada resposta contém `revision` e
`next_offset`; null indica última página. As páginas seguintes exigem a revisão
recebida. Se a revisão mudar, reiniciar a consulta para evitar combinar versões.
A revisão cobre o conteúdo dos dois grafos, não mensagens ou checkpoints.

Índices têm até 25 registros e até 4.000 bytes antes do envelope. Fragmentos têm
até 1.000 caracteres por página. Esses limites deixam espaço para o envelope e a
proteção de saída da Norma. Reconstrução de node/asset concatena os campos data
antes de interpretar o JSON; fragmentos isolados não são documentos completos.

## Medição e limites

Fixture de 1.005 registros: resumo antigo 208.504 bytes; projeção 11.908 bytes,
901 registros fora da primeira visão e nenhuma das cinco pendências prioritárias
omitida. Consulta nativa com provedor simulado recuperou um registro sob demanda;
paginação reconstruiu JSON com Unicode e evidências extensas exatamente.

É uma medição sintética de texto serializado, não economia medida de tokens,
latência, qualidade de descoberta ou comparação de desempenho com ARTEX.
Não é o algoritmo de compactação de grafo frio do ARTEX: não há descarte físico,
resumo semântico gerado por modelo, nem política de resfriamento por rodadas.
O leitor ainda carrega o grafo completo para produzir revisão/projeção; uso de
memória do servidor não está limitado aos 12.000 bytes do contexto.

Regressões em internal/graph/context_test.go, internal/storage/graph_context_test.go
 e internal/agent/local_graph_context_test.go. Validar com `go test ./...` e
regressões `-race` dos pacotes graph/storage/agent antes de ativar alterações.
