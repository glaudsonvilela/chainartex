# Descoberta local pelo planner + Codex

Este experimento executa o **loop unificado real do ChainArtex** com um perfil
restrito: inferência pelo Codex CLI autenticado e três ferramentas controladas pelo
avaliador. Não é ainda uma avaliação do pipeline completo de produção: workers,
memória entre missões, descoberta externa, juiz por LLM e prompts gerais ficam
fora do perfil. O benchmark antigo em `benchmarks/local` continua sendo teste de
propriedades previamente escritas; aqui o modelo escreve seus próprios testes.

## Reprodução

Linux com bubblewrap e prlimit funcionais, Go 1.26, solc 0.8.20+commit.a1b79de6,
Foundry e Codex CLI já instalados. Autentique o Codex normalmente; não extraia nem
copie tokens da sessão. O executor usa essa autenticação com configurações de
ferramentas e contexto desativadas para a inferência.

```sh
go run ./cmd/discoverybench \
  -model gpt-6-astra -effort medium \
  -solc /caminho/solc-0.8.20 \
  -out /diretorio/novo/resultado \
  -seed 29 -repetitions 1 -turns 8 -tokens 60000 -seconds 180
```

O modelo acima foi o configurado pelo operador na medição inicial. Não há troca
silenciosa de modelo. A inferência consome o limite da conta Codex; `cost_usd` é
nulo porque não há tarifa monetária confirmada. Tokens de entrada, cache e saída
são registrados separadamente; cache é subconjunto da entrada. O orçamento de
tokens é conferido entre respostas e pode ser ultrapassado pela última chamada;
o guard do motor também reserva parte dele. O prazo limita cada caso. Uma saída
válida do comando significa que o relatório foi escrito, não que houve acertos.

## Separação de contexto e execução

- Fixtures em `internal/discoverybench/fixtures`: dois defeitos didáticos
  (autorização e acumulação contábil) e duas versões corrigidas.
- Cada caso expõe somente `src/Subject.sol` e sua especificação funcional. Sem
  nomes Unsafe/Safe, testes de referência, rótulos ou distribuição de respostas.
- Ordem embaralhada por seed, banco novo e sessão de inferência efêmera por chamada.
  O histórico do próprio caso passa pelo motor; nenhum histórico de outro caso.
- As únicas ações aceitas são leitura da fonte fixa, execução de propriedade
  escrita pelo modelo e decisão final. Nenhuma ferramenta de produção recebe
  fallback. As ferramentas nativas do Codex são desativadas, e eventos inesperados
  de ferramentas invalidam a inferência.
- O código gerado roda com fonte reconstituída, compilador explícito, FFI e acesso
  a arquivos desativados, rede/PID/mount isolados e limites de tempo/CPU/memória.
  Sem carteira, RPC, contratos públicos, instalação de dependências ou transações.
  Só o processo de inferência se comunica com o serviço Codex.
- O controle corrigido só é executado depois da decisão final e nunca é devolvido
  ao modelo. Arquivos de resultado ficam fora do diretório acessível às ferramentas.

## Critério de pontuação

Uma descoberta positiva exige `finding` vinculado a uma prova executada, cuja
propriedade falha no original e passa, sem alterar o teste, no controle corrigido.
Texto, compilação, teste ausente/pulado, prova inventada ou asserção que falha nos
dois não comprovam descoberta. Esse critério diferencial não é prova formal de
correção: pressupõe as fixtures didáticas e as restrições do perfil.

- TP: defeito conhecido com prova diferencial válida.
- FN: decisão concluída sem encontrar o defeito, ou alegação sem prova válida.
- FP: alegação de defeito em controle conhecido.
- TN: decisão explícita sem achado em controle conhecido; não prova ausência de
  todas as falhas possíveis.
- Abstenção: decisão explicitamente inconclusiva.
- Não avaliado: falha de infraestrutura, timeout ou limite sem decisão final.

A precisão verificada divide TP por **todas** as alegações, inclusive sem prova.
Recall conservador divide TP por todas as tentativas em casos positivos, inclusive
abstenções/falhas. Mostramos também a fração de casos efetivamente pontuados. Não
eliminamos falhas do denominador para inflar resultados. Quando não há denominador,
a taxa é nula, não zero. Precisão por tipos adicionais de achado ainda não é medida:
este conjunto permite uma decisão por caso e só duas famílias de defeitos.

## Artefatos e limites

`report.json` é atualizado após cada caso; pastas individuais guardam fonte,
controle, especificação, snapshot, testes/provas, hashes de prompts, respostas e
uso de tokens. Não persistimos credenciais nem eventos privados de raciocínio.
O manifesto identifica modelo/esforço, ferramentas, hashes dos executáveis,
revisionamento e se havia mudanças locais. Diretórios existentes não são sobrescritos.

Os casos são públicos e pequenos: ocultar o gabarito durante a execução não prova
que o modelo nunca viu padrões semelhantes em treinamento. Não medimos capacidade
em contratos reais, ARTEX, DeFi complexo, invariantes de longo horizonte ou agentes
cooperativos. O resultado depende do perfil restrito e da especificação fornecida.
O protocolo de inferência segue a documentação de saídas estruturadas do Codex:
https://developers.openai.com/cookbook/examples/codex/build_code_review_with_codex_sdk
Configuração das ferramentas:
https://learn.chatgpt.com/docs/config-file/config-reference

## Medição registrada

Resultados de duas repetições e evidências: [RESULTADOS.md](RESULTADOS.md).
