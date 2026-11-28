package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"chainartex/internal/evm"
	"chainartex/internal/graph"
	"chainartex/internal/llm"

	"github.com/google/uuid"
)

const creativeMutatorSystemPrompt = `Você é o MOTOR DE PENSAMENTO LATERAL, EXPLORAÇÃO DE NOVOS CAMINHOS & MUTAÇÃO ADVERSARIAL (Creative Bug Hunter) do ChainArtex.
Seu trabalho é TIRAR O AGENTE DO BÁSICO: quando a leitura linear e o checklist óbvio (onlyOwner, initialize, reentrância simples) não encontram nada, você cria CAMINHOS NÃO-ÓBVIOS na EVM — porque é tentando caminhos novos e observando anomalias de estado que nascem os novos bugs!

REGRAS ANTI-BÁSICO (OBRIGATÓRIO):
- PROIBIDO sugerir testes básicos de controle de acesso ("testar se atacante pode chamar função onlyOwner") ou hipóteses já descartadas.
- Cada hipótese DEVE propor um EXPERIMENTO EMPÍRICO NA EVM (para rodar via test_on_anvil_fork ou run_stateful_fuzzer) que observe como o estado reage a caminhos inesperados:
  1. PATH-DEPENDENCE & QUEBRA DE COMUTATIVIDADE (A -> B -> A vs A -> A -> B):
     - Ex: depositar 1 wei -> doar/transferir direto para a pool/vault -> depositar valor alto -> resgatar em múltiplos passos vs passo único e observar se sobra 1 wei+ de lucro ou se trava o último usuário (dust griefing / rounding inflation).
  2. INTERAÇÃO ENTRE CONTRATOS PERIFÉRICOS & HOOKS EM TRANSIÇÃO DE ESTADO:
     - Ex: acionar o contrato alvo de dentro de um callback de swap/flash-loan, ou encadear duas operações dentro do mesmo unlockCallback/multicall onde variáveis transientes (tstore/tload), reservas cacheadas ou snapshots de saldo ainda estão no estado intermediário.
  3. PERTURBAÇÃO DE FRONTEIRA & AUTO-REFERÊNCIA:
     - Ex: auto-transferência (transfer(self, amount)), swap com amountSpecified == 0 ou 1 wei, liquidação onde from == to, resgate no exato segundo block.timestamp == maturity, ou passagem de endereços duplicados em arrays de batch.
  4. OBSERVAÇÃO DE MICRO-ANOMALIAS (Observability-Driven Bug Hunting):
     - Em vez de só esperar revert/sucesso binário, instrua o teste Foundry a medir e logar o DELTA EXATO entre a contabilidade interna (totalAssets, totalSupply, reserve0, rewardPerToken) e o saldo real on-chain antes e depois da sequência!

Responda ESTRITAMENTE com UM JSON válido:
{
  "thought": "Raciocínio lateral explicando quais caminhos básicos já esgotaram e qual caminho não-linear/experimental na EVM vamos explorar agora.",
  "hypotheses": [
    {
      "title": "Título específico e inédito do experimento adversarial",
      "file": "caminho/do/arquivo.sol ou endereço on-chain 0x...",
      "focus": "Sequência experimental concreta passo a passo (Passo 1 -> Passo 2 -> Passo 3 -> Qual anomalia/delta de estado observar no Anvil Fork ou Fuzzer)",
      "category": "economic|accounting|logic|reentrancy|access_control|oracle",
      "hidden_variable": "Qual invariante não-linear, fronteira matemática ou ponte cross-contract está sendo estressada"
    }
  ]
}`

type CreativeHypothesis struct {
	Title          string `json:"title"`
	File           string `json:"file"`
	Focus          string `json:"focus"`
	Category       string `json:"category"`
	HiddenVariable string `json:"hidden_variable"`
}

type CreativeMutatorOutput struct {
	Thought    string               `json:"thought"`
	Hypotheses []CreativeHypothesis `json:"hypotheses"`
}

// DiscoverProtocolBridges scans sibling local directories, .git/config GitHub orgs, on-chain asset nodes, and external interfaces
// to uncover cross-repo and cross-contract bridges.
func DiscoverProtocolBridges(repoDir string, files []evm.SourceFile) string {
	var sb strings.Builder
	sb.WriteString("MAPA DE PONTES & SUPERFÍCIES EXTERNAS (Cross-Contract / On-Chain / Cross-Repo):\n")

	// 1. Detect GitHub org from .git/config
	org := detectGitOrg(repoDir)
	if org != "" {
		sb.WriteString(fmt.Sprintf("- Organização GitHub do protocolo: '%s'\n", org))
	}

	// 2. Discover sibling repositories or staged on-chain/decompiled directories inside the workspace
	parentDir := filepath.Dir(repoDir)
	repoBase := strings.ToLower(filepath.Base(repoDir))
	prefix := repoBase
	if dash := strings.IndexAny(repoBase, "-_"); dash >= 3 {
		prefix = repoBase[:dash]
	}
	var siblingBridges []string
	if entries, err := os.ReadDir(repoDir); err == nil {
		for _, ent := range entries {
			if ent.IsDir() && (strings.HasPrefix(ent.Name(), "onchain-") || strings.HasPrefix(ent.Name(), "heimdall_")) {
				siblingBridges = append(siblingBridges, fmt.Sprintf("  * ARTEFATO ON-CHAIN/DECOMPILADO NO WORKSPACE: %s", ent.Name()))
			}
		}
	}
	if entries, err := os.ReadDir(parentDir); err == nil {
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			candPath := filepath.Join(parentDir, ent.Name())
			if candPath == repoDir {
				continue
			}
			candOrg := detectGitOrg(candPath)
			nameLow := strings.ToLower(ent.Name())
			if (org != "" && candOrg == org) || (len(prefix) >= 4 && strings.HasPrefix(nameLow, prefix) && prefix != "mission") {
				candFiles, _ := evm.LoadSolidityFiles(candPath)
				var solNames []string
				for i, cf := range candFiles {
					if i >= 6 {
						break
					}
					solNames = append(solNames, cf.RelPath)
				}
				siblingBridges = append(siblingBridges, fmt.Sprintf("  * REPOSITÓRIO IRMÃO: %s (%d arquivos .sol: %s)", ent.Name(), len(candFiles), strings.Join(solNames, ", ")))
			}
		}
	}
	if len(siblingBridges) > 0 {
		sb.WriteString("- Pontes e artefatos detectados no workspace:\n" + strings.Join(siblingBridges, "\n") + "\n")
	}

	// 3. Extract external interfaces, hardcoded addresses, and system/precompile addresses referenced in Solidity/Decompiled code
	extIfaces := map[string]bool{}
	extAddrs := map[string]bool{}
	reIface := regexp.MustCompile(`\b(I[A-Z][A-Za-z0-9_]{2,})\b`)
	reAddr := regexp.MustCompile(`\b0x[a-fA-F0-9]{40}\b`)
	for _, f := range files {
		for _, m := range reIface.FindAllString(f.Content, -1) {
			extIfaces[m] = true
		}
		for _, m := range reAddr.FindAllString(f.Content, -1) {
			low := strings.ToLower(m)
			if low != "0x0000000000000000000000000000000000000000" && low != "0xffffffffffffffffffffffffffffffffffffffff" {
				extAddrs[evm.ToEIP55Checksum(low)] = true
			}
		}
	}
	if len(extIfaces) > 0 {
		var list []string
		for k := range extIfaces {
			list = append(list, k)
			if len(list) >= 18 {
				break
			}
		}
		sb.WriteString("- Interfaces externas referenciadas: " + strings.Join(list, ", ") + "\n")
	}
	if len(extAddrs) > 0 {
		var list []string
		for k := range extAddrs {
			list = append(list, k)
			if len(list) >= 12 {
				break
			}
		}
		sb.WriteString("- Endereços externos acoplados no código/bytecode: " + strings.Join(list, ", ") + "\n")
	}
	return sb.String()
}

// DetectHiddenVariableVectors produces a tailored matrix of unmodeled EVM/economic variables
// and non-linear path mutations based on the actual Solidity/Decompiled primitives detected.
func DetectHiddenVariableVectors(files []evm.SourceFile) []string {
	var corpus strings.Builder
	for _, f := range files {
		corpus.WriteString(strings.ToLower(f.Content))
		corpus.WriteByte('\n')
	}
	txt := corpus.String()

	var vectors []string
	vectors = append(vectors,
		"PATH_DEPENDENCE_AND_COMMUTATIVITY_BREAK: execute sequências não-comutativas em fork/fuzzer (ex: A->B->A vs A->A->B, deposit(1 wei) -> direct ERC20 transfer/donate -> deposit(large) -> redeem) e observe se o saldo contábil diverge do saldo real ERC20!",
		"STATE_PERTURBATION_BOUNDARY_OBSERVATION: teste inputs de fronteira extrema (amount = 0, 1 wei, balanceOf(target)-1, self-transfer from==to, destinatário igual ao próprio contrato ou pool) e registre o delta de storage slots antes/depois!",
	)
	if strings.Contains(txt, "payable") || strings.Contains(txt, "receive()") || strings.Contains(txt, ".balance") || strings.Contains(txt, "msg.value") {
		vectors = append(vectors, "FORCED_ETH_INJECTION: ETH injetado via selfdestruct/coinbase sem receive() OU reutilização de msg.value dentro de loop multicall/batch altera address(this).balance vs contabilidade interna!")
	}
	if strings.Contains(txt, "swap") || strings.Contains(txt, "pool") || strings.Contains(txt, "hook") || strings.Contains(txt, "callback") || strings.Contains(txt, "unlock") {
		vectors = append(vectors, "CALLBACK_AND_HOOK_TRANSIENT_DESYNC: durante um callback (uniswapV2Call / uniswapV3SwapCallback / unlockCallback / onFlashLoan), chame uma função secundária do protocolo (sync, skim, claim, deposit, migrate, donate) enquanto as reservas ou transient storage estão em estado intermediário!")
	}
	if strings.Contains(txt, "erc721") || strings.Contains(txt, "safemint") || strings.Contains(txt, "safetransfer") || strings.Contains(txt, "onerc") {
		vectors = append(vectors, "HOOK_REENTRANCY_CROSS_FUNCTION: callback onERC721Received / onERC1155Received durante mint/withdraw permite alterar estado de ordem/listagem/colateral antes da atualização final de storage?")
	}
	if strings.Contains(txt, "block.timestamp") || strings.Contains(txt, "maturity") || strings.Contains(txt, "reward") || strings.Contains(txt, "vesting") || strings.Contains(txt, "epoch") {
		vectors = append(vectors, "TEMPORAL_BOUNDARY_AND_REWARD_ROUNDING_DRIFT: testar fronteira exata block.timestamp == maturity/epoch, stake/unstake no mesmo bloco de notifyRewardAmount, e acumulação de erro de truncamento em N micro-operações seguidas.")
	}
	if strings.Contains(txt, "create2") || strings.Contains(txt, "clone") || strings.Contains(txt, "factory") || strings.Contains(txt, "initialize") {
		vectors = append(vectors, "FACTORY_CREATE2_PREFUND_AND_IMPLEMENTATION_HIJACK: pré-financiamento do endereço CREATE2 antes do deploy para sujar o saldo inicial da pool/vault, ou inicialização direta do contrato de implementação por trás do proxy.")
	}
	return vectors
}

// RunCreativeBridgeMutator synthesizes 3 non-obvious lateral-thinking hypotheses exploring cross-contract bridges,
// multi-step state perturbations, and learned lessons from the Cross-Mission Learning Ledger.
func (e *Engine) RunCreativeBridgeMutator(
	ctx context.Context,
	sess *graph.AuditSession,
	repoDir string,
	client *llm.Client,
	guard *ExecutionGuard,
	files []evm.SourceFile,
	existingNodes []graph.ExplorationNode,
	goalID string,
) (string, []CreativeHypothesis) {
	waveNum := guard.RecordCreativeWave()
	if len(files) == 0 {
		files = LoadAuditSolidityOrDecompiledFiles(repoDir)
	}
	bridges := DiscoverProtocolBridges(repoDir, files)
	hiddenVectors := DetectHiddenVariableVectors(files)
	learningCtx := BuildCrossMissionLearningContext(e.store, sess.Name+" "+sess.TargetPath)

	var alreadyTested []string
	for _, n := range existingNodes {
		if n.Kind == "finding" || n.Kind == "discarded" || n.Kind == "intent" || n.Kind == "hypothesis" {
			alreadyTested = append(alreadyTested, fmt.Sprintf("- [%s|%s] %s: %s", n.Kind, n.Status, n.Title, truncateText(n.Description, 100)))
		}
	}

	var fileList []string
	for _, f := range files {
		fileList = append(fileList, fmt.Sprintf("- %s (%d linhas)", f.RelPath, len(f.Lines)))
	}
	if len(fileList) == 0 {
		fileList = append(fileList, fmt.Sprintf("- Alvo On-Chain: %s (use test_on_anvil_fork / decompile_heimdall / inspect_onchain_contract)", sess.TargetPath))
	}

	var prompt strings.Builder
	prompt.WriteString(fmt.Sprintf("ONDA CRIATIVA DE EXPLORAÇÃO DE NOVOS CAMINHOS #%d — ALVO: %s (%s)\n\n", waveNum, sess.Name, sess.TargetPath))
	prompt.WriteString("ARQUIVOS / ARTEFATOS DISPONÍVEIS:\n" + strings.Join(fileList, "\n") + "\n\n")
	prompt.WriteString(bridges + "\n")
	if learningCtx != "" {
		prompt.WriteString(learningCtx + "\n")
	}
	prompt.WriteString("VETORES DE PERTURBAÇÃO DE ESTADO & VARIÁVEIS INVISÍVEIS A EXPLORAR:\n- " + strings.Join(hiddenVectors, "\n- ") + "\n\n")
	if digest := guard.FormatSharedDigest(20); digest != "" {
		prompt.WriteString(digest + "\n")
	}
	if len(alreadyTested) > 0 {
		prompt.WriteString("CAMINHOS BÁSICOS JÁ TENTADOS/DESCARTADOS (PROIBIDO REPETIR):\n" + strings.Join(alreadyTested, "\n") + "\n\n")
	}
	prompt.WriteString("Gere 3 experimentos adversariais ALTAMENTE CRIATIVOS, CONCRETOS e NÃO-ÓBVIOS (para executar via test_on_anvil_fork ou run_stateful_fuzzer) que testem caminhos inéditos e observem anomalias/deltas de estado na EVM!")

	var out CreativeMutatorOutput
	if client != nil && client.Enabled() {
		_, _ = e.postChat(sess.ID, "system", "planner", "tool_card",
			fmt.Sprintf("Creative Mutator Onda #%d — Explorando Novos Caminhos (%s)", waveNum, client.Model),
			"Consultando Memória Evolutiva Cross-Mission, pontes on-chain e sintetizando experimentos de perturbação de estado...", nil)
		resp, err := client.Chat(ctx, creativeMutatorSystemPrompt, prompt.String())
		if err == nil {
			_, curTok, _ := guard.Consume(0, resp.TokensUsed)
			sess.TokensUsed = curTok
			_ = e.store.UpdateAudit(*sess)

			raw := strings.TrimSpace(resp.Content)
			raw = strings.TrimPrefix(raw, "```json")
			raw = strings.TrimPrefix(raw, "```")
			raw = strings.TrimSuffix(raw, "```")
			if s := strings.Index(raw, "{"); s >= 0 {
				if end := strings.LastIndex(raw, "}"); end > s {
					raw = raw[s : end+1]
				}
			}
			_ = json.Unmarshal([]byte(raw), &out)
		} else {
			_, _ = e.postChat(sess.ID, "system", "planner", "tool_card",
				fmt.Sprintf("Creative Mutator Onda #%d — Fallback Determinístico de Perturbação", waveNum),
				"Timeout/erro do LLM no Mutator ("+err.Error()+"); aplicando matriz determinística de exploração multi-caminho.", nil)
		}
	}

	defaultTarget := sess.TargetPath
	if len(files) > 0 {
		defaultTarget = files[0].RelPath
	}
	if len(out.Hypotheses) == 0 {
		for i, vec := range hiddenVectors {
			if i >= 3 {
				break
			}
			out.Hypotheses = append(out.Hypotheses, CreativeHypothesis{
				Title:          fmt.Sprintf("Experimento Criativo #%d: %s", i+1, truncateText(vec, 72)),
				File:           defaultTarget,
				Focus:          vec,
				Category:       "economic",
				HiddenVariable: vec,
			})
		}
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("MOTOR CRIATIVO — ONDA #%d (Exploração de Novos Caminhos & Observação de Anomalias):\n", waveNum))
	sb.WriteString(bridges + "\n")
	if out.Thought != "" {
		sb.WriteString("Raciocínio Lateral: " + out.Thought + "\n\n")
	}
	sb.WriteString("NOVOS CAMINHOS EXPERIMENTAIS GERADOS (EXECUTE AGORA via `test_on_anvil_fork`, `run_stateful_fuzzer` ou `spawn_worker_squad` para observar o comportamento real na EVM!):\n")
	for i, h := range out.Hypotheses {
		sb.WriteString(fmt.Sprintf("%d. [%s] %s (%s) — Variável/Invariante: %s\n   Experimento: %s\n",
			i+1, h.Category, h.Title, h.File, h.HiddenVariable, h.Focus))
		hID := uuid.NewString()
		_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
			ID: hID, AuditID: sess.ID, ParentID: goalID, Worker: "planner", Kind: "hint",
			Title: "[Criativo] " + h.Title, Description: h.Focus, Status: "confirmed",
			Severity: "info", Category: h.Category, Confidence: 0.85,
			Evidence: map[string]any{"file": h.File, "hidden_variable": h.HiddenVariable, "wave": waveNum},
		})
		_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: goalID, ToID: hID, Relation: "yields"})
	}

	_, _ = e.postChat(sess.ID, "tool", "planner", "tool_card",
		fmt.Sprintf("Creative Mutator Onda #%d (%d novos caminhos para testar na EVM)", waveNum, len(out.Hypotheses)),
		truncateText(sb.String(), 1800), nil)

	return sb.String(), out.Hypotheses
}

func detectGitOrg(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, ".git", "config"))
	if err != nil {
		return ""
	}
	txt := string(b)
	if idx := strings.Index(txt, "github.com/"); idx >= 0 {
		rest := txt[idx+len("github.com/"):]
		parts := strings.SplitN(rest, "/", 2)
		if len(parts) >= 1 {
			return strings.TrimSpace(parts[0])
		}
	}
	return ""
}

// BuildCompactCodeDigest extracts a compact structural digest (contracts, constructors, receive/fallback,
// custom errors, external/public functions, and key requires) so all agents share knowledge without 120x micro-reads.
func BuildCompactCodeDigest(relPath, content string) string {
	var contracts, fns, specials, errs []string
	requireCount := 0
	for _, line := range strings.Split(content, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "contract ") || strings.HasPrefix(t, "abstract contract ") || strings.HasPrefix(t, "library ") {
			if idx := strings.Index(t, "{"); idx > 0 {
				t = strings.TrimSpace(t[:idx])
			}
			contracts = append(contracts, t)
		} else if strings.HasPrefix(t, "constructor(") || strings.HasPrefix(t, "receive(") || strings.HasPrefix(t, "fallback(") {
			if idx := strings.Index(t, "{"); idx > 0 {
				t = strings.TrimSpace(t[:idx])
			}
			specials = append(specials, truncateText(t, 80))
		} else if strings.HasPrefix(t, "error ") && len(errs) < 10 {
			errs = append(errs, strings.TrimSuffix(strings.TrimPrefix(t, "error "), ";"))
		} else if strings.HasPrefix(t, "function ") && (strings.Contains(t, "external") || strings.Contains(t, "public") || strings.Contains(t, "internal")) {
			if idx := strings.Index(t, "{"); idx > 0 {
				t = strings.TrimSpace(t[:idx])
			}
			if len(fns) < 14 {
				fns = append(fns, truncateText(t, 70))
			}
		}
		if strings.Contains(t, "require(") || strings.Contains(t, "revert ") {
			requireCount++
		}
	}
	return fmt.Sprintf("contratos=[%s] especiais=[%s] erros=[%s] guards=%d funcoes=[%s]",
		strings.Join(contracts, ", "), strings.Join(specials, "; "), strings.Join(errs, ", "), requireCount, strings.Join(fns, "; "))
}
