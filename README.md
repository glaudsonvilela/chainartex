<div align="center">
  <img src="./assets/logochainartex.png" alt="ChainArtex Logo" width="260" />

  # ChainArtex

  **Autonomous Multi-Agent Smart Contract Auditing, DeFi Economic Verification & On-Chain EVM Forensics Platform**

  [![License: MIT](https://img.shields.io/badge/License-MIT-10b981.svg)](./LICENSE)
  [![Go](https://img.shields.io/badge/Backend-Go_1.24+-00ADD8.svg)](https://go.dev/)
  [![Next.js](https://img.shields.io/badge/Console-Next.js_15.5-000000.svg)](https://nextjs.org/)
  [![Foundry](https://img.shields.io/badge/EVM_Sandbox-Foundry_&_Anvil-f59e0b.svg)](https://book.getfoundry.sh/)
  [![Open Source](https://img.shields.io/badge/Open_Source-Free_for_Everyone-22d3ee.svg)](./LICENSE)
</div>

---

## Sobre o Projeto

O **ChainArtex** é uma plataforma open-source (**Licença MIT — 100% gratuita e livre para uso da comunidade**) de auditoria autônoma de contratos inteligentes, análise de falhas de lógica de negócio, verificação de invariantes econômicas DeFi e investigação forense on-chain em redes EVM (Ethereum, Arbitrum, Base, Optimism, Polygon, BNB Smart Chain e forks locais).

### De Onde Ele Foi Baseado e Sua Inspiração

O ChainArtex nasceu da fusão de três pilares técnicos:
1. **Arquitetura Cognitiva Dual-Graph do ARTEX:** Inspirado diretamente no motor de raciocínio orientado a grafos do **ARTEX** (*Dual-Graph Cognitive Architecture*), o ChainArtex separa a **Realidade Objetiva do Protocolo** (*Protocol Asset Graph*: contratos, proxies EIP-1967/ZeppelinOS, cadeias de herança, oráculos, papéis de controle de acesso, matriz de acoplamento de variáveis de estado e superfícies de callback) da **Memória de Investigação Adversarial** (*Exploration Graph*: `goal` $\rightarrow$ `intents` $\rightarrow$ `hypotheses` $\rightarrow$ `invariant_runs` $\rightarrow$ `facts` / `hints` $\rightarrow$ `findings` / `discarded`), somada às políticas de economia de tokens do ARTEX (**Tool-RAG via BM25**, **prefix caching estável**, **micro-compactação de leituras** e **compactação incremental de contexto**).
2. **Metodologia de Auditoria Adversarial de Primeiros Princípios (Padrão Sherlock / Spearbit):** Em vez de operar como um linter estático preso a checklists genéricos, os agentes modelam o protocolo como uma máquina de estados econômica (Modo Red vs. Modo Blue), procurando quebras de invariantes de solvência, inflação/arredondamento de shares ERC-4626, manipulação de oráculos/TWAP, *read-only reentrancy*, acoplamento de estado cross-function e vetores de variáveis ocultas da EVM (como injeção forçada de ETH via `selfdestruct`/coinbase, callbacks ERC-721/ERC-1155 e deriva temporal).
3. **Provas Executáveis Determinísticas em Foundry & Forense de Bytecode On-Chain:** Nenhuma afirmação do modelo de IA é aceita no grito. Todo achado crítico/alto passa por um **PoC-Prover** dedicado que compila e executa testes unitários, *stateful fuzzing* (`testFuzz_*` / `invariant_*`) ou *Mainnet/BSC forks* reais no **Foundry**, seguido por um **Verificador Criptográfico de Vínculo de PoC** e um **Juiz de Auditoria Independente (Fail-Closed)**.

---

## Arquitetura do Sistema

```mermaid
flowchart TD
    User["Operador / Auditor (Chat Auto, Endereço 0x, Tx Hash, Nome do Protocolo ou Repo Local)"] --> Planner["Planner Central Autônomo (ReAct + Multi-Tool Batch + Tool-RAG BM25)"]

    subgraph DualGraph["Memória Persistente Dual-Graph & Ledger (SQLite WAL)"]
        AssetGraph["Protocol Asset Graph (Contratos, Herança, ABI/Slots via forge inspect, Callbacks, State Coupling)"]
        ExplGraph["Exploration Graph (Goals, Intents, Hypotheses, Facts, Hints, Invariant Runs, Findings, Discarded)"]
        Registry["Protocol Registry & Structured Evidence Ledger + Action Checkpoints"]
    end

    Planner <--> DualGraph

    subgraph Recon["Descoberta & Forense On-Chain Multi-Explorador"]
        OnChain["EIP-1967 / Beacon Proxy Resolver + RPC Storage & View Calls"]
        Explorers["Sourcify + Blockscout v2 + Routescan + Etherscan V2 + DeFiLlama + GitHub"]
        Heimdall["Heimdall-rs Decompiler & 4-Byte Opcode Disassembler + Cast Tx Replay"]
    end

    Planner --> Recon

    subgraph Squad["Pool Concorrente de Especialistas & Provas EVM"]
        Workers["Squad Paralelo (Até 5 Workers Red/Blue × 12 Passos com Redistribuição Automática)"]
        Fuzzer["Auto-Invariant Hunter (Foundry Stateful Fuzzer)"]
        Mutator["Creative Bridge Mutator (Pensamento Lateral & Variáveis Ocultas EVM)"]
        Prover["PoC-Prover Worker (Loop de Auto-Debug Foundry de 10 Passos)"]
    end

    Planner --> Squad

    subgraph Verification["Camada de Alta Garantia (Fail-Closed)"]
        Sandbox["OS-Isolated Foundry Sandbox (unshare --user --net + prlimit + Sanitized Env)"]
        PoCBind["Validador de Vínculo de PoC (Contrato Alvo + Asserção Real + Run ID)"]
        Judge["Juiz Econômico e de Severidade Independente (Fail-Closed)"]
        ObjVerifier["Verificador Independente de Conclusão do Objetivo (Finish Gate)"]
    end

    Squad --> Sandbox --> PoCBind --> Judge --> ObjVerifier
```

---

## Principais Diferenciais Técnicos

### 1. Descoberta Autônoma por Nome, Endereço `0x`, Tx Hash ou **Live EVM Radar ($1k+ Liquidez)**
- **📡 Live EVM Radar & Auto-Pilot Hunter 24/7:** Varre em tempo real contratos e pools recém-lançados nas redes **Base, Arbitrum, BNB Smart Chain (BSC), Ethereum, Optimism e Polygon** com liquidez mínima configurável (`≥ $1,000 USD` a `≥ $50,000+ USD`). Antes de acionar o LLM, executa uma **pré-triagem de bytecode on-chain em ~2 segundos** via RPC (`eth_getCode`, slots de proxy EIP-1967, opcodes `DELEGATECALL`/`SELFDESTRUCT`/`CREATE2` e 24 seletores de alto risco como `sync()`, `skim()`, `burnPairTokens()`, `uniswapV2Call`, `uniswapV3SwapCallback`, `pancakeCall`, `onFlashLoan`, `upgradeToAndCall`, `initialize()`, `execute()` e `emergencyWithdraw()`), ranqueando os contratos por **Critical Vulnerability Risk Score (0–99)** e permitindo auditoria com **Anvil Fork em 1 clique** ou caça contínua automática a cada 5 minutos.
- **Modo Auto + Caça Contínua:** Basta digitar o nome de um protocolo, colar o endereço de um contrato `0x...`, uma transação suspeita ou anexar arquivos `.md` de documentação.
- **Resolução Multi-Explorador Sem Chave:** Baixa código-fonte verificado automaticamente encadeando **Sourcify** $\rightarrow$ **Blockscout v2** (keyless) $\rightarrow$ **Routescan** (keyless) $\rightarrow$ **Etherscan V2**, além de buscar repositórios oficiais no GitHub e catálogo DeFiLlama.
- **Forense de Contratos Não-Verificados:** Quando o contrato não possui código-fonte público, o ChainArtex extrai seletores `PUSH4`, detecta opcodes críticos (`DELEGATECALL`, `SELFDESTRUCT`, `CREATE2`) e executa decompilação automática via **Heimdall-rs** (`decompiled.sol` + `abi.json`).

### 2. Compreensão Profunda de Código & Cobertura Multidimensional (4D)
- **Resolução Automática de Herança & Harness:** A ferramenta `read_function` percorre toda a árvore de herança Solidity automaticamente, aponta contratos irmãos que implementam a mesma função e extrai assinaturas de construtores e `setUp()` reais para os testes Foundry compilarem de primeira.
- **Inspeção via Compilador (`forge inspect`):** Complementa a análise estática com seletores de função e layouts de *storage slots* extraídos diretamente do compilador Solidity.
- **Cobertura Multidimensional em 4 Dimensões Independentes:** Não confunde leitura de arquivo com cobertura de execução. O relatório separa:
  1. **Inspeção Estática** (`%` de contratos core efetivamente lidos);
  2. **Execução Real em EVM** (`%` de contratos exercitados em testes Foundry compilados);
  3. **Estado & Acoplamento** (`%` de variáveis críticas da Matriz de Acoplamento de Estado cobertas por testes/evidências);
  4. **Propriedades & Invariantes** (`%` de contratos com provas `testFuzz_*`, `invariant_*`, `assert*` ou `expectRevert`).

### 3. Confiabilidade de Nível Militar & Verificação Fail-Closed
- **Vínculo Obrigatório de PoC (`ValidatePoCExecutionBinding`):** Um achado só recebe o selo `VERIFIED-POC` se estiver criptograficamente vinculado a um nó `invariant_run` real (`poc_run_id`) que compilou, passou, referencia o contrato/função alvo e contém asserções reais (`assertEq`, `assertGt`, `expectRevert`, `require`).
- **Juiz Econômico Independente Fail-Closed:** Avalia viabilidade econômica líquida (descontando `depositFee`, `withdrawFee`, `flashLoanFee`, slippage e gas) e funções de emergência na cadeia de herança. Se a chamada ao Juiz falhar ou retornar JSON inválido, o sistema opera em modo **fail-closed** (`Approved: false`, `ProofStatus: "REVIEW_UNAVAILABLE"`), jamais aprovando um achado não revisado.
- **Verificador Independente do Objetivo (`VerifyObjectiveCompletion`):** O comando `finish` não confia cegamente em `objective_met=true` declarado pelo modelo; um verificador determinístico audita o grafo, intents pendentes e arquivos citados antes de permitir a conclusão da missão.
- **Checkpoints por Ação, Cache Anti-Loop & Retomada Automática:** Todas as ações são gravadas na tabela `mission_checkpoints` com chave de idempotência, evitando loops de chamadas repetidas e retomando missões interrompidas automaticamente no início do serviço (`RecoverInterruptedAudits`).
- **Isolamento de SO no Sandbox Foundry:** Testes offline executam dentro de namespaces isolados de usuário e rede (`unshare --user --net`) com limites de CPU/descritores (`prlimit`), grupo de processos próprio para cancelamento imediato (`SIGKILL` em `-pgid`) e ambiente higienizado (sem vazamento de chaves de API para subprocessos).

---

## Pré-requisitos

- **Go 1.24+**
- **Node.js 20+ & npm** (para o console Web3 em Next.js 15.5)
- **Foundry** (`forge`, `cast`, `anvil`) — recomendado para provas executáveis e replay de transações
- **Opcionais:** `slither`, `heimdall`, `halmos`, `aderyn`

---

## Como Instalar e Executar

### 1. Clonar e Compilar o Backend (Go)

```bash
git clone https://github.com/glaudsonvilela/chainartex.git
cd chainartex

# Compilar o binário principal
go build -o ./bin/chainartex ./cmd/chainartex

# Executar a suíte de avaliação operacional de alta garantia
./bin/chainartex eval
```

### 2. Configurar Variáveis de Ambiente

Copie o arquivo de exemplo `.env.example` para `.env` e configure a chave do seu provedor de IA preferido (NVIDIA NIM com `moonshotai/kimi-k3.1-pro` em `max`, OpenAI, Anthropic, ou local via Ollama / LM Studio):

```bash
cp .env.example .env
```

### 3. Iniciar a API e o Console Web3

```bash
# Terminal 1 — Iniciar a API na porta 8090
./bin/chainartex serve --listen 127.0.0.1:8090 --db ./chainartex.db

# Terminal 2 — Iniciar a interface Web3 na porta 3000
cd web
npm install
npm run dev
```

Acesse **`http://127.0.0.1:3000`** no navegador.

### 4. Uso via Linha de Comando (CLI)

```bash
# Auditar um repositório Solidity local (exemplo didático incluso)
./bin/chainartex audit --target ./examples/vulnerable-vault --name "MiniLendVault" --out relatorio.md

# Criar backup online verificado do banco SQLite (VACUUM INTO)
./bin/chainartex backup --db ./chainartex.db --out ./chainartex.backup.db

# Restaurar banco a partir de backup com verificação PRAGMA integrity_check
./bin/chainartex restore --from ./chainartex.backup.db --db ./chainartex.db
```

---

## Estrutura do Repositório

```text
chainartex/
├── assets/
│   └── logochainartex.png       # Logo oficial do ChainArtex
├── cmd/chainartex/
│   └── main.go                  # CLI (serve, audit, backup, restore, eval)
├── internal/
│   ├── agent/                   # Orquestrador Autônomo, Squad ARTEX, PoC-Prover, Fuzzer, Mutator, Verifier e Juiz
│   ├── api/                     # Servidor HTTP/SSE, Delta API (/delta), Auth Middleware e Deep Health Check
│   ├── config/                  # Configuração multi-provedor, normalização NVIDIA NIM e detecção de ferramentas
│   ├── evm/                     # Parser Solidity, AST/Forge Inspector, 4D Coverage, Forense On-Chain e Sandbox OS-Isolated
│   ├── graph/                   # Tipos do Protocol Asset Graph, Exploration Graph, Checkpoints, Registry e Evidências
│   ├── llm/                     # Cliente LLM multi-provedor, Native Tool Calling, Failover, Tool-RAG BM25 e Compactação
│   └── storage/                 # Persistência SQLite WAL, Checkpoints idempotentes, Delta queries e Backup/Restore
├── web/                         # Console Web3 Interativo (Next.js 15.5 + React Flow Dual-Graph + Incremental Delta Sync)
└── examples/vulnerable-vault/   # Projeto Solidity didático para testes locais da pipeline
```

---

## Licença e Uso Livre

Este projeto é distribuído sob a **[Licença MIT](./LICENSE)**.
O uso é **100% livre e gratuito** para estudantes, pesquisadores de segurança Web3, auditores independentes e desenvolvedores: você pode usar, estudar, modificar, integrar e distribuir livremente.
