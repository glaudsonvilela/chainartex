# Adaptação do núcleo ARTEX: critérios e limites

Referência examinada: BaaRai/ARTEX em
`16d3a3f59d3912e49e3f1a08498ea0c6895d5e03`. O repositório histórico Autumn-27
não estava disponível. Não se afirma identidade com todas as versões do ARTEX.
Dependência compartilhada: BaaRai/Norma v0.4.13, Apache-2.0; não foi copiado o
código de aplicação AGPL do ARTEX para esta implementação.

O domínio autorizado aqui é revisão defensiva de fontes Solidity locais, com
orçamento limitado. Não inclui descoberta autônoma de contratos públicos,
seleção por liquidez para exploração, transações reais ou execução de ataques.

| Componente | Estado verificável no ChainArtex |
|---|---|
| Sessão de agente, registro de ferramentas, validação de schema, permissões, limites de saída | Norma real, integrada ao fluxo local |
| Histórico nativo e identificação de todas as chamadas | Implementado; pares preservados nos provedores |
| Planejador, worker e verificador locais | Norma, mantendo os handlers Solidity próprios |
| Falhas de leitura, Slither, Foundry/fuzzer, função ausente e finish rejeitado | Resultados tipados; evidência insuficiente não vira prova |
| Demais handlers históricos | Envelope estruturado, mas resultado ainda indeterminado quando não existe sinal instrumental confiável |
| Journal de chamadas locais | Comum aos três papéis; admissão atômica e persistência de resultado |
| Recuperação de operação interrompida | Bloqueia repetição da mesma identidade e pausa missão incerta; reconciliação de efeitos não é automática |
| Contexto ao retomar | Histórico, journal e projeção limitada do grafo com consulta paginada/revisionada; sem replay de ferramentas |
| Compactação de contexto | Norma + projeção determinística do grafo local (12.000 bytes), sem apagar evidências; não equivale ao algoritmo cold-graph do ARTEX |
| Fila cooperativa | Quests persistentes próprias; não equivale ao scheduler do ARTEX acionado por mudanças do grafo |
| Juiz | Implementação própria; resposta completa tipada, aprovação persistida e gates antes/depois da revisão; falhas pausam a conclusão. Não é migração integral do ARTEX |
| Modo contínuo e contratos externos | Caminho legado, não migrado nem ampliado |
| Benchmark de descoberta local | Quatro fixtures, duas repetições; resultados anteriores em benchmarks/norma |
| MiniMax real | Read/finish medido; protocolos dos demais papéis têm teste opt-in separado |

## O que significa concluir uma próxima etapa

- Não declarar equivalência pela simples presença da dependência Norma.
- Para declarar recuperação completa, reconciliar efeitos do handler, journal e
  transcrito com testes de interrupção em cada fronteira; não liberar replay
  apenas para fazer o teste passar.
- Para declarar pipeline completo validado, executar fixtures positivas/negativas
  pelo planejador, fila, worker, executor, vínculo de evidência e juiz, registrando
  erros, limites, tokens e duração. Smokes de protocolo não satisfazem esse critério.
- Para substituir o scheduler, definir contrato de eventos, propriedade de tarefas,
  cancelamento e orçamento, e testar ausência de perda/duplicação. Isso não autoriza
  expansão de alvos ou execução externa.
- Para afirmar ganho sobre ARTEX, realizar comparação controlada no mesmo conjunto,
  provedor e condições. Nenhuma medição atual demonstra essa superioridade.

## Uso da versão atual

Norma é selecionada para diretório local existente com `HuntMode=false`.
A interface ainda expõe o controle de modo contínuo: deixá-lo desligado para revisão
local delimitada. Missões existentes não são convertidas nem retomadas pela implantação.
Consultar docs/CONTINUIDADE-CAMPANHA.md e o manifesto da VM para distinguir o código
publicado do executável ativo. Uma operação incerta permanece pendente: conferir sua
evidência antes de qualquer resolução explícita, sem editar o journal às cegas.


## Validação defensiva da conclusão

A branch `fix/final-review-integrity` verifica quatro desfechos de uma sessão
local real com inferência simulada: revisão válida, refutação válida, resposta
incompleta e falha de gravação. Os dois últimos impedem conclusão. Verificadores
usam snapshots transacionais só de evidências; não dependem de chats. 175 testes
Go de primeiro nível passaram, quatro foram ignorados; isso não é porcentagem de
paridade, cobertura de código ou taxa de descoberta. A equivalência integral e o
benchmark completo de descoberta/prova continuam não demonstrados.
