# Medição de descoberta local — 29/11/2026

O planner unificado do ChainArtex usou Codex autenticado (`gpt-6-astra`, esforço
`medium`) para ler cada fixture e escrever seus próprios testes Solidity.
O avaliador executou os testes localmente e conferiu os achados contra controles
corrigidos que não foram expostos ao modelo.

| Medida | Resultado |
| --- | ---: |
| Fixtures distintas / repetições | 4 / 2 |
| Tentativas concluídas | 8/8 |
| Verdadeiros positivos / negativos | 4 / 4 |
| Falsos positivos / negativos | 0 / 0 |
| Abstenções / não avaliados | 0 / 0 |
| Precisão verificada / recall neste conjunto | 100% / 100% |
| Tempo total | 254,428 s |
| Tokens de entrada / saída | 242.885 / 4.133 |
| Tokens de entrada em cache (subconjunto da entrada) | 173.696 |

Cada tentativa consumiu três turnos. Os quatro positivos têm a mesma propriedade
falhando no original e passando no controle corrigido. Todos os oito testes
originais compilaram; nenhum resultado depende de tratar erro de compilação como
achado. Custo monetário não determinado. O piloto anterior está excluído desta
agregação. Duas repetições não constituem oito contratos independentes.

Revisão medida: `b52afa7fc20e8aa58c91da8ef068a427c2d9d6e2`, checkout limpo.
A correção posterior `68164ab` permite reparar testes que não compilam; foi validada
por regressão separada e não está incluída no executável desta medição.
Ferramentas: Codex CLI 0.155.0-alpha.16.3, Forge 1.8.5, solc 0.8.20, Go 1.26.0.
Hashes, versões e resultados completos estão em [report.json](measured/report.json);
as pastas por caso contêm testes gerados, execuções, fontes, decisões e snapshots.
Reprodução: seguir [README.md](README.md), com `-seed 29 -repetitions 2 -turns 8
-tokens 60000 -seconds 180`. Inferência pode variar entre execuções.

## O que a medição permite concluir

Agora existe descoberta por testes escritos pelo agente no perfil local, além do
benchmark anterior de propriedades pré-escritas. O conjunto mede somente duas
famílias didáticas de defeitos: autorização e acumulação contábil. O perfil usa o
planner real com ferramentas fechadas, mas não o pipeline completo de workers,
memória e juiz de produção. Os controles negativos não provam ausência de outras
falhas. Não houve execução comparativa do ARTEX: estes números não demonstram
paridade ou superioridade, nem capacidade em contratos públicos ou DeFi complexo.

Validação da implementação final: suíte Go completa, testes de concorrência do
perfil/avaliador, regressão real de compilação e execução isolada, análise estática
do comando/avaliador e build do backend aprovados. Nenhuma mudança de frontend
nesta etapa. Sem auditorias externas, transações reais, implantação ou merge.
