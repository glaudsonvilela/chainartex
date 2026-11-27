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

const creativeMutatorSystemPrompt = `Você é o MOTOR DE PENSAMENTO LATERAL & MUTAÇÃO ADVERSARIAL (Creative Bug Hunter) do ChainArtex v5.
Seu trabalho é pensar FORA DA CAIXA e descobrir BRECHAS CRÍTICAS INÉDITAS em PONTES (cross-contract / cross-repo / protocol-to-protocol) e VARIÁVEIS INVISÍVEIS que os desenvolvedores NÃO modelaram no código.

REGRAS ANTI-ÓBVIO:
- NUNCA repita hipóteses já confirmadas ou descartadas.
- NÃO sugira erros básicos de checklist.
- FOQUE em combinações criativas de 3 a 6 passos envolvendo:
  1. PONTES & COMPOSABILIDADE: interação entre o protocolo alvo e contratos/repositórios irmãos (ex: Marketplace, Router, Escrow, Oracle, Beacon Chain/EIP-7002, L2 Bridge, WETH, ERC-721 hooks).
  2. VARIÁVEIS INVISÍVEIS DA EVM: ETH forçado sem acionar receive() (selfdestruct / coinbase / Beacon partial withdrawal sweep), dessincronização entre address(this).balance e contabilidade interna, pré-financiamento de endereços CREATE2, slashing / atraso de fila de saída, bloqueio de saque por contrato receptor que reverte em receive()/onERC721Received (griefing DoS), returnbomb / 63/64 gas griefing.
  3. INVARIANTES TEMPORAIS E DE FRONTEIRA: block.timestamp no segundo exato de maturidade (== vs >), acumulação de dust/arredondamento em N ciclos de mint/redeem, front-run de transições de estado (acceptOwnership, clearDefault, list/fill offer, initialize), reentrância cross-function ou read-only.

Responda ESTRITAMENTE com UM JSON válido:
{
  "thought": "Raciocínio lateral conectando pontes e variáveis invisíveis ainda não exploradas.",
  "hypotheses": [
    {
      "title": "Título específico e inédito da hipótese",
      "file": "caminho/do/arquivo.sol",
      "focus": "Sequência concreta passo a passo (tx1 -> tx2 -> tx3 -> impacto) e qual variável oculta/ponte explorar e provar no Foundry.",
      "category": "economic|accounting|logic|reentrancy|access_control|oracle",
      "hidden_variable": "Qual variável invisível ou ponte externa está sendo testada"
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

// DiscoverProtocolBridges scans sibling local directories, .git/config GitHub orgs, and external interfaces
// to uncover cross-repo and cross-protocol bridges (e.g. Coffer <-> CofferMarketplace).
func DiscoverProtocolBridges(repoDir string, files []evm.SourceFile) string {
	var sb strings.Builder
	sb.WriteString("MAPA DE PONTES & SUPERFÍCIES EXTERNAS (Cross-Repo / Cross-Protocol):\n")

	// 1. Detect GitHub org from .git/config
	org := detectGitOrg(repoDir)
	if org != "" {
		sb.WriteString(fmt.Sprintf("- Organização GitHub do protocolo: '%s'\n", org))
	}

	// 2. Discover sibling repositories in the parent workspaces directory (same prefix or same GitHub org!)
	parentDir := filepath.Dir(repoDir)
	repoBase := strings.ToLower(filepath.Base(repoDir))
	prefix := repoBase
	if dash := strings.IndexAny(repoBase, "-_"); dash >= 3 {
		prefix = repoBase[:dash]
	}
	var siblingBridges []string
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
			if (org != "" && candOrg == org) || (len(prefix) >= 4 && strings.HasPrefix(nameLow, prefix)) {
				candFiles, _ := evm.LoadSolidityFiles(candPath)
				var solNames []string
				for i, cf := range candFiles {
					if i >= 6 {
						break
					}
					solNames = append(solNames, cf.RelPath)
				}
				cloneHint := ""
				if candOrg != "" {
					cloneHint = fmt.Sprintf(" | clone via git_clone_repo: https://github.com/%s/%s", candOrg, ent.Name())
				} else if org != "" {
					cloneHint = fmt.Sprintf(" | clone via git_clone_repo: https://github.com/%s/%s", org, ent.Name())
				}
				siblingBridges = append(siblingBridges, fmt.Sprintf("  * REPOSITÓRIO IRMÃO: %s (%d arquivos .sol: %s)%s (NÃO passe caminho absoluto em read_code; use git_clone_repo!)", ent.Name(), len(candFiles), strings.Join(solNames, ", "), cloneHint))
			}
		}
	}
	if len(siblingBridges) > 0 {
		sb.WriteString("- Pontes locais detectadas (contratos irmãos no workspace!):\n" + strings.Join(siblingBridges, "\n") + "\n")
	}

	// 3. Extract external interfaces and system/precompile addresses referenced in Solidity
	extIfaces := map[string]bool{}
	reIface := regexp.MustCompile(`\b(I[A-Z][A-Za-z0-9_]{2,})\b`)
	rePrecompile := regexp.MustCompile(`0x0{10,}[a-fA-F0-9]+`)
	precompiles := map[string]bool{}
	for _, f := range files {
		for _, m := range reIface.FindAllString(f.Content, -1) {
			extIfaces[m] = true
		}
		for _, m := range rePrecompile.FindAllString(f.Content, -1) {
			precompiles[m] = true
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
	if len(precompiles) > 0 {
		var list []string
		for k := range precompiles {
			list = append(list, k)
		}
		sb.WriteString("- Endereços de sistema / precompiles (ex: EIP-7002 / Beacon): " + strings.Join(list, ", ") + "\n")
	}
	return sb.String()
}

// DetectHiddenVariableVectors produces a tailored matrix of unmodeled EVM/economic variables
// based on the actual Solidity primitives detected in the protocol.
func DetectHiddenVariableVectors(files []evm.SourceFile) []string {
	var corpus strings.Builder
	for _, f := range files {
		corpus.WriteString(strings.ToLower(f.Content))
		corpus.WriteByte('\n')
	}
	txt := corpus.String()

	var vectors []string
	if strings.Contains(txt, "payable") || strings.Contains(txt, "receive()") || strings.Contains(txt, ".balance") {
		vectors = append(vectors, "FORCED_ETH_INJECTION: ETH injetado via selfdestruct / coinbase / Beacon partial withdrawal sweep altera address(this).balance SEM executar receive() — verifique toda comparação ou subtração envolvendo address(this).balance!")
		vectors = append(vectors, "RECEIVER_REVERT_DOS: contrato malicioso como comprador/beneficiário/owner que reverte no receive() ou consome gás no fallback pode travar resgates, reembolsos ou liquidações em lote?")
	}
	if strings.Contains(txt, "erc721") || strings.Contains(txt, "safemint") || strings.Contains(txt, "safetransfer") || strings.Contains(txt, "nft") {
		vectors = append(vectors, "ERC721_HOOK_REENTRANCY_AND_STATE_DESYNC: callback onERC721Received durante mint/transfer permite reentrância cross-function ou alteração de estado (ex: resgate/transferência enquanto bond está listado ou em escrow)?")
	}
	if strings.Contains(txt, "validator") || strings.Contains(txt, "beacon") || strings.Contains(txt, "pubkey") || strings.Contains(txt, "withdrawal") || strings.Contains(txt, "0x00000961") {
		vectors = append(vectors, "CONSENSUS_LAYER_ASYMMETRY: slashing do validador, retiradas parciais automáticas (skimming), pico na taxa EIP-7002 (getFee), atraso na exit queue ou pré-envio de ETH para o endereço do Coffer/Escrow podem quebrar invariantes de solvência?")
	}
	if strings.Contains(txt, "block.timestamp") || strings.Contains(txt, "maturity") || strings.Contains(txt, "interest") || strings.Contains(txt, "duration") {
		vectors = append(vectors, "TEMPORAL_BOUNDARY_AND_ROUNDING_DRIFT: testar fronteira exata block.timestamp == maturity/start, janelas de 1 segundo, arredondamento acumulado em N operações de 1 wei/dust e divisão truncada em juros/taxas.")
	}
	if strings.Contains(txt, "create2") || strings.Contains(txt, "clone") || strings.Contains(txt, "factory") {
		vectors = append(vectors, "FACTORY_CREATE2_PREFUND_OR_FRONTRUN: pré-financiamento do endereço determinístico antes do deploy, colisão de salt/parâmetros, ou front-run de inicialização/registro na Factory.")
	}
	if strings.Contains(txt, "multicall") || strings.Contains(txt, "delegatecall") {
		vectors = append(vectors, "DELEGATECALL_MSG_VALUE_REUSE: reutilização de msg.value em chamadas payable dentro de loop multicall/batch ou corrupção de storage via delegatecall.")
	}
	if strings.Contains(txt, "marketplace") || strings.Contains(txt, "offer") || strings.Contains(txt, "listing") || strings.Contains(txt, "swap") {
		vectors = append(vectors, "CROSS_CONTRACT_ORDER_STALENESS: ordem/oferta/listagem aberta que permanece preenchível após mudança de estado do ativo subjacente (resgate parcial, default, troca de owner, mudança de taxa/preço).")
	}
	if len(vectors) == 0 {
		vectors = append(vectors, "GENERAL_HIDDEN_STATE: dust/1-wei edge cases, multi-tx state machine transitions, external callback reentrancy, forced token/ETH donation.")
	}
	return vectors
}

// RunCreativeBridgeMutator synthesizes 3 non-obvious lateral-thinking hypotheses exploring cross-repo bridges and unseen EVM variables.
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
	bridges := DiscoverProtocolBridges(repoDir, files)
	hiddenVectors := DetectHiddenVariableVectors(files)

	var alreadyTested []string
	for _, n := range existingNodes {
		if n.Kind == "finding" || n.Kind == "discarded" || n.Kind == "intent" {
			alreadyTested = append(alreadyTested, fmt.Sprintf("- [%s|%s] %s", n.Kind, n.Status, n.Title))
		}
	}

	var fileList []string
	for _, f := range files {
		fileList = append(fileList, fmt.Sprintf("- %s (%d linhas)", f.RelPath, len(f.Lines)))
	}

	var prompt strings.Builder
	prompt.WriteString(fmt.Sprintf("ONDA CRIATIVA #%d — PROTOCOLO: %s\n\n", waveNum, sess.Name))
	prompt.WriteString("ARQUIVOS DO PROTOCOLO:\n" + strings.Join(fileList, "\n") + "\n\n")
	prompt.WriteString(bridges + "\n")
	prompt.WriteString("VARIÁVEIS INVISÍVEIS A EXPLORAR:\n- " + strings.Join(hiddenVectors, "\n- ") + "\n\n")
	if digest := guard.FormatSharedDigest(20); digest != "" {
		prompt.WriteString(digest + "\n")
	}
	if len(alreadyTested) > 0 {
		prompt.WriteString("JÁ INVESTIGADO (PROIBIDO REPETIR):\n" + strings.Join(alreadyTested, "\n") + "\n\n")
	}
	prompt.WriteString("Gere 3 hipóteses ALTAMENTE CRIATIVAS, CONCRETAS e INÉDITAS conectando pontes externas e variáveis invisíveis que possam resultar em achado CRITICAL ou HIGH com PoC em Foundry!")

	var out CreativeMutatorOutput
	if client != nil && client.Enabled() {
		_, _ = e.postChat(sess.ID, "system", "planner", "tool_card",
			fmt.Sprintf("Creative Mutator Onda #%d — Sintetizando Pontes & Variáveis (%s)", waveNum, client.Model),
			"Analisando repositórios irmãos, interfaces externas e matriz de variáveis invisíveis da EVM...", nil)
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
				fmt.Sprintf("Creative Mutator Onda #%d — Fallback Determinístico", waveNum),
				"Timeout/erro do LLM no Mutator ("+err.Error()+"); aplicando matriz determinística de variáveis invisíveis.", nil)
		}
	}

	// Deterministic creative fallback if LLM returns empty/offline
	if len(out.Hypotheses) == 0 && len(files) > 0 {
		for i, vec := range hiddenVectors {
			if i >= 3 {
				break
			}
			out.Hypotheses = append(out.Hypotheses, CreativeHypothesis{
				Title:          fmt.Sprintf("Mutação Criativa #%d: %s", i+1, truncateText(vec, 72)),
				File:           files[0].RelPath,
				Focus:          vec,
				Category:       "economic",
				HiddenVariable: vec,
			})
		}
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("MOTOR CRIATIVO — ONDA #%d (Pontes & Variáveis Invisíveis):\n", waveNum))
	sb.WriteString(bridges + "\n")
	if out.Thought != "" {
		sb.WriteString("Raciocínio Lateral: " + out.Thought + "\n\n")
	}
	sb.WriteString("NOVAS HIPÓTESES CRIATIVAS GERADAS (despache via spawn_worker_squad ou prove via run_stateful_fuzzer!):\n")
	for i, h := range out.Hypotheses {
		sb.WriteString(fmt.Sprintf("%d. [%s] %s (%s) — Variável Oculta: %s\n   Foco: %s\n",
			i+1, h.Category, h.Title, h.File, h.HiddenVariable, h.Focus))
		hID := uuid.NewString()
		_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
			ID: hID, AuditID: sess.ID, ParentID: goalID, Worker: "planner", Kind: "hint",
			Title: "[Criativo] " + h.Title, Description: h.Focus, Status: "confirmed",
			Severity: "info", Category: h.Category, Confidence: 0.8,
			Evidence: map[string]any{"file": h.File, "hidden_variable": h.HiddenVariable},
		})
		_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: goalID, ToID: hID, Relation: "yields"})
	}

	_, _ = e.postChat(sess.ID, "tool", "planner", "tool_card",
		fmt.Sprintf("Creative Mutator Onda #%d (%d novas hipóteses)", waveNum, len(out.Hypotheses)),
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
