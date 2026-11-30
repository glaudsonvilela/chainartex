# Regressão de descoberta local com núcleo Norma

Medição de 30/11/2026 sobre `d18addd382dd45bfd1ff4285395c7edc62a1cf09`, checkout
limpo. Referência anterior: `b52afa7fc20e8aa58c91da8ef068a427c2d9d6e2`.
Codex `gpt-6-astra`, esforço medium, seed 29, quatro fixtures didáticas, duas
repetições, limite de oito inferências/60.000 tokens/180 s por caso. Solc 0.8.20
fixado; execução local isolada; controles corrigidos fora do contexto do modelo.

| Medida | Anterior | Norma |
| --- | ---: | ---: |
| Tentativas concluídas | 8/8 | 8/8 |
| Positivos verdadeiros | 4 | 4 |
| Negativos verdadeiros | 4 | 4 |
| Falsos positivos / negativos | 0 / 0 | 0 / 0 |
| Abstenções / não avaliados | 0 / 0 | 0 / 0 |
| Tempo total | 254,428 s | 239,932 s |
| Tokens de entrada | 242.885 | 251.888 |
| Tokens de saída | 4.133 | 4.210 |
| Tokens totais | 247.018 | 256.098 |
| Entrada em cache (subconjunto) | 173.696 | 128.384 |

Cada caso usou três inferências. A Norma também encerra internamente a sessão
após a decisão do avaliador, sem nova chamada ao modelo. Os quatro positivos foram
validados pela mesma propriedade falhando no original e passando no controle.
O comando e os hashes estão em `report.json`; os artefatos completos permanecem
no diretório de outputs da tarefa, `benchmark-norma-local`.

A comparação preservou acertos neste conjunto. Não demonstra maior capacidade
de descoberta, redução causal de latência nem custo monetário menor: houve mais
tokens, mudança de cache e revisões diferentes do aplicativo. Não foi executado
ARTEX como baseline, nem o pipeline completo de workers/juiz com modelo real.
São quatro fixtures, não oito contratos independentes; somente duas famílias de
defeitos didáticos. Custo monetário não determinado.

Reprodução, ajustando caminhos de binários previamente instalados:

```sh
go run ./cmd/discoverybench -model gpt-6-astra -effort medium \
  -solc /caminho/solc-0.8.20 -forge /caminho/forge \
  -out /diretorio/novo -seed 29 -repetitions 2 -turns 8 -tokens 60000 -seconds 180
```

O runner usa autenticação normal do Codex para inferência sem ferramentas; não
extrai chaves. Nenhuma rede, carteira, RPC ou estado público entra na execução
Solidity. Chaves não são persistidas nos artefatos.

A correção posterior `517fa22` de orientação concorrente foi validada por teste
race separado; não integra o executável medido. O resultado do benchmark não
valida essa corrida nem todos os fluxos do aplicativo.
