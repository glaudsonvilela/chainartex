# Benchmark defensivo local

Este benchmark testa **propriedades escritas previamente**, não a capacidade de um
LLM descobrir defeitos. Só usa os três arquivos locais permitidos pelo executor;
cada execução copia-os para um projeto temporário novo. Não consulta RPC, não usa
fork, carteira, broadcast, FFI, imports remotos ou provedor de IA. O ambiente do
subprocesso não herda credenciais nem configurações Foundry do operador.

## Reprodução

Ferramentas usadas: Go 1.26.0, solc **0.8.20+commit.a1b79de6**, Foundry **1.8.5**,
commit `51a52c59cffd940f76eddd0b4bb1791aa4b5ac7f`. Instale as ferramentas antes;
o executor não baixa compiladores. Execute na raiz do repositório:

```sh
go run ./cmd/localbench -solc /caminho/absoluto/solc-0.8.20 -forge /caminho/forge -out /diretorio/resultados
go test ./...
```

O solc compila via standard JSON. O Forge executa com `--offline`. A configuração
fixa EVM Paris, otimizador desativado e nenhuma biblioteca externa. Artefatos:
`compiler-input.json`, `compiler-output.json`, `tests.json`, `coverage.log`,
`lcov.info` e `report.json`. O relatório registra versões, hashes SHA-256 das
entradas/artefatos, tempo total de compilação/testes/cobertura e resultados.
O tempo não inclui a compilação do executor Go nem instalação de ferramentas.

## Verdade conhecida

| Caso | Propriedade | Resultado esperado no Forge | Classificação |
| --- | --- | --- | --- |
| UnsafeVault | Outro contrato não pode alterar amount | Failure: unauthorized write accepted | Positivo conhecido |
| SafeVault | A mesma chamada é rejeitada e estado preservado | Success | Negativo conhecido |
| UnsafeLedger | Depósitos 3 + 5 acumulam 8 | Failure: deposit overwrites balance | Positivo conhecido |
| SafeLedger | A mesma sequência acumula 8 | Success | Negativo conhecido |

Os dois testes vulneráveis **devem falhar**. O executor só conta as violações
esperadas, rejeita compilação inválida, casos ausentes, pulados, JSON malformado e
falhas inesperadas. O comando final retorna sucesso apenas com FP=0 e FN=0.
Esses quatro casos não são uma estimativa estatística de precisão de auditoria.

## Evidência instrumental e semântica

A interpretação fica em `internal/evm`, separada da execução em `cmd/localbench`.
O modelo do compilador conserva identidade arquivo:contrato, IDs AST, bases
linearizadas, referências a declarações, visibilidade/mutabilidade, seletores de
assinaturas sobrecarregadas e storage layout. O SafeVault confirma herança de
owner no slot 0, amount no slot 1 e dois seletores distintos para deposit.
Não se afirma análise completa de fluxo de dados, resolução de delegatecall,
prova formal ou cobertura de todas as variáveis de estado. IDs AST valem apenas
para a compilação registrada; referências não são automaticamente leituras/escritas.

LCOV mede linhas com hits da execução local: títulos e código gerado não dão
crédito. Arquivos de teste e externos ficam fora do denominador de contratos.
Zero hits não é prova de segurança. Um teste aprovado não verifica todas as
propriedades, e falhas de teste ainda podem produzir hits de execução válidos.
O Forge usado emite avisos de anchors ao mapear múltiplos contratos no mesmo
arquivo; preservamos esses avisos em coverage.log. O relatório é evidência de
instrumentação da ferramenta, não garantia de completude dos seus mapas.

## Resultados medidos em 29/11/2026

Três projetos temporários independentes: TP=2, TN=2, FP=0, FN=0 em todas as execuções.
Cobertura instrumental: **6/9 linhas** de `src/Vault.sol` nas três execuções.
Tempos: **191 ms, 457 ms e 561 ms** (mediana 457 ms). Houve outras verificações de
build em paralelo; esses tempos não são um comparativo de desempenho.

Artefato do compilador idêntico nas três execuções:
`9c7cdd157941d0185378d2bdd3f6b3210081b42c0e42604f0edd4a21c231b352`.
LCOV idêntico:
`fb3dccae7fca9315e205e76786e67ab9b711f528462482c0b25e44e9d370bc8f`.
Os logs de teste têm durações variáveis; seus hashes não precisam coincidir.

## Relação com ARTEX e limites

O contexto fornecido descreve a intenção de adaptar a orquestração do ARTEX ao
domínio EVM. A mudança demonstrada aqui é tornar explícitos os requisitos desse
domínio: identidade do compilador, herança/armazenamento, execução local medida
e distinção entre dado de mercado e evidência. Reaproveitar coordenação de agentes
não fornece automaticamente essas evidências.

Não executamos ARTEX, não temos aqui uma versão/commit de referência validada e
não tratamos as respostas opacas da conversa anterior como evidência técnica.
Não há medição de superioridade, ganho de descoberta, redução de falsos positivos
em contratos públicos ou equivalência entre ferramentas. Também não há avaliação
autônoma do planner/LLM: isso exigiria outro benchmark local controlado, com
orçamento, versão do modelo e tarefas cegas fixados.

A integração semântica e instrumental é deliberadamente local nesta etapa.
Missões antigas continuam com cobertura dinâmica indeterminada; não se migra
texto histórico para prova. O radar tem ordenação determinística por identidade,
limites de paginação e dados de provedores potencialmente incompletos. Saldo ERC-20
pode incluir doações e tokens não pertencentes à pool, decimais são configurados,
e o bloco observado pode sofrer reorganização. Não inferimos preço, resgate,
liquidez utilizável, legitimidade ou vulnerabilidade desses saldos.
