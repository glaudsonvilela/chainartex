package agent

import (
	"context"
	"fmt"
	"strings"

	"chainartex/internal/evm"
	"chainartex/internal/graph"
	"chainartex/internal/llm"

	"github.com/google/uuid"
)

const invariantHunterSystemPrompt = `Você é o ARQUITETO DE FUZZING STATEFUL, FORK PROBING & OBSERVAÇÃO DE ANOMALIAS (Auto-Invariant Hunter) do ChainArtex.
Sua missão é descobrir QUEBRAS INÉDITAS DE INVARIANTES e ANOMALIAS EMERGENTES DE ESTADO usando Foundry Stateful Fuzzing ("run_stateful_fuzzer") ou Fork Probing ("test_on_anvil_fork") diretamente nos contratos reais do protocolo (locais ou on-chain!).

REGRAS TÉCNICAS PARA COMPILAR E DESCOBRIR BUGS NOVOS DE PRIMEIRA:
1. O sandbox já possui "forge-std/Test.sol" linkado automaticamente E converte automaticamente qualquer endereço 0x... para o checksum EIP-55 válido do Solc 0.8+!
2. Para alvos On-Chain ("addr:0x..."), prefira "test_on_anvil_fork" com funções "testFuzz_*" ou experimentos multi-passo que interajam com o endereço real deployado no fork!
3. Para repositórios locais, use "run_stateful_fuzzer" importando os contratos reais do projeto.
4. NÃO TESTE APENAS O BÁSICO (como chamar função onlyOwner esperando revert). Construa experimentos criativos que observem a máquina de estados:
   - Path-Dependence / Comutatividade: depositar/trocar em 2 fragmentos (1 wei + N) vs 1 fragmento único após doação/skim, verificando se o usuário extrai > 0 wei a mais do que depositou!
   - Sequências Multi-Passo & Callbacks: mint/deposit -> swap/donate -> callback/claim -> partial withdraw/redeem no mesmo bloco.
   - Fronteiras Extremas: amount = 0, 1 wei, balanceOf(pool) - 1, auto-transferência (from == to).
5. Se um teste de invariante FALHAR com contraexemplo real (compiled=true, passed=false, [FAIL: ...]), isso é OURO — você acabou de descobrir um contraexemplo empírico na EVM!
6. Se a compilação falhar, leia o erro exato do compilador na OBSERVATION, corrija e rode de novo!
7. NUNCA use cheatcodes proibidos (vm.ffi, vm.broadcast, vm.writeFile, vm.envString, vm.mockCall, vm.store).

FERRAMENTAS E SCHEMA EXATO DE "args":
- "read_code": {"file": "src/Arquivo.sol", "start_line": 1, "end_line": 200}
- "run_stateful_fuzzer": {"test_name": "InvariantHunt", "fuzz_runs": 512, "solidity_code": "// SPDX-License-Identifier: MIT\n..."}
- "test_on_anvil_fork": {"test_name": "ForkStateAnomalyHunt", "chain_or_rpc": "base|ethereum|arbitrum|bsc|https://...", "solidity_code": "// SPDX-License-Identifier: MIT\n..."}
- "finish_campaign": {"summary": "Resumo dos invariantes/caminhos testados e eventuais anomalias ou contraexemplos observados."}

Responda ESTRITAMENTE com UM JSON válido:
{"thought": "...", "action": "...", "args": {...}}`

type AutoInvariantResult struct {
	Executed            bool
	Compiled            bool
	CounterexampleFound bool
	Passed              bool
	TestName            string
	SolidityCode        string
	Output              string
	Summary             string
}

// RunAutoInvariantFuzzerCampaign proactively synthesizes and executes Foundry stateful fuzzing or on-chain fork state-anomaly probing
// using the dedicated Verification Reserve vault to uncover non-obvious bugs that static reading missed.
func (e *Engine) RunAutoInvariantFuzzerCampaign(
	ctx context.Context,
	sess *graph.AuditSession,
	repoDir string,
	client *llm.Client,
	guard *ExecutionGuard,
	files []evm.SourceFile,
	focusHint string,
	goalID string,
) AutoInvariantResult {
	var res AutoInvariantResult
	if len(files) == 0 {
		files = LoadAuditSolidityOrDecompiledFiles(repoDir)
	}
	isOnChainTarget := strings.HasPrefix(sess.TargetPath, "addr:") || strings.HasPrefix(sess.TargetPath, "tx:")
	if client == nil || !client.Enabled() || e.cfg.FoundryBinDir == "" || (len(files) == 0 && !isOnChainTarget) {
		res.Summary = "Auto-Invariant Hunter ignorado (LLM, Foundry ou alvo indisponíveis)."
		return res
	}
	if guard.VerificationBudgetRemaining() < 20000 {
		res.Summary = "Auto-Invariant Hunter ignorado (reserva de verificação esgotada)."
		return res
	}

	campNum := guard.RecordInvariantCampaign()
	contracts, _, _ := evm.BuildProtocolGraph(sess.ID, files)
	coupling := evm.ExtractStateCouplingMatrix(contracts)
	hidden := DetectHiddenVariableVectors(files)
	learningCtx := BuildCrossMissionLearningContext(e.store, sess.Name+" "+sess.TargetPath)

	var fileList []string
	for i, f := range files {
		if i >= 20 {
			break
		}
		fileList = append(fileList, fmt.Sprintf("- %s (%d linhas)", f.RelPath, len(f.Lines)))
	}
	if len(fileList) == 0 {
		fileList = append(fileList, fmt.Sprintf("- Alvo On-Chain: %s (execute test_on_anvil_fork com fuzzing/sequências multi-passo diretamente contra o endereço on-chain!)", sess.TargetPath))
	}

	var prompt strings.Builder
	prompt.WriteString(fmt.Sprintf("CAMPANHA AUTOMÁTICA DE FUZZING & EXPLORAÇÃO DE ESTADO #%d — %s (%s)\n", campNum, sess.Name, sess.TargetPath))
	prompt.WriteString("ARQUIVOS / ALVOS:\n" + strings.Join(fileList, "\n") + "\n\n")
	if len(coupling) > 0 {
		prompt.WriteString(truncateText(evm.FormatStateCouplingReport(coupling, 12), 2000) + "\n\n")
	}
	if learningCtx != "" {
		prompt.WriteString(learningCtx + "\n")
	}
	prompt.WriteString("CAMINHOS NÃO-ÓBVIOS E VARIÁVEIS OCULTAS PARA TESTAR:\n- " + strings.Join(hidden, "\n- ") + "\n")
	if len(files) > 0 {
		if harness := evm.ExtractFoundryHarnessContext(repoDir, files); harness != "" {
			prompt.WriteString("\n" + truncateText(harness, 3200) + "\n")
		}
	}
	if strings.TrimSpace(focusHint) != "" {
		prompt.WriteString("\nFOCO PRIORITÁRIO DESTA CAMPANHA: " + focusHint + "\n")
	}
	if isOnChainTarget {
		prompt.WriteString("\nREGRA OBRIGATÓRIA: como o alvo está deployado on-chain (" + sess.TargetPath + "), chame 'test_on_anvil_fork' (ou 'run_stateful_fuzzer' se houver contratos locais) testando sequências criativas multi-passo, fronteiras de 1 wei e invariantes de solvência! Se falhar ao compilar, corrija e reexecute!")
	} else {
		prompt.WriteString("\nREGRA OBRIGATÓRIA: você tem no máximo 1 leitura opcional. Chame 'run_stateful_fuzzer' IMEDIATAMENTE usando os construtores e o setUp() acima! Se falhar ao compilar, leia o erro, corrija e reexecute!")
	}

	client = client.WithoutTools().WithConversation()
	history := []llm.Message{
		{Role: "system", Content: invariantHunterSystemPrompt},
		{Role: "user", Content: prompt.String()},
	}

	_, _ = e.postChat(sess.ID, "system", "logic", "tool_card",
		fmt.Sprintf("Auto-Invariant & State-Anomaly Hunter #%d Ativado", campNum),
		"Sintetizando invariantes de solvência, testes de comutatividade (path-dependence) e fuzzing multi-passo na EVM...", nil)

	const maxSteps = 8
	readSteps := 0
	for stepIdx := 1; stepIdx <= maxSteps; stepIdx++ {
		if guard.StopRequested() || guard.VerificationBudgetRemaining() <= 0 {
			break
		}
		compressed := append([]llm.Message(nil), history...)
		if stepIdx == maxSteps {
			compressed = append(compressed, llm.Message{
				Role:    "user",
				Content: "ÚLTIMO PASSO: execute run_stateful_fuzzer / test_on_anvil_fork com a versão corrigida agora ou chame finish_campaign.",
			})
		}

		resp, err := client.ChatHistory(ctx, compressed)
		if err != nil {
			if resp.TokensUsed > 0 {
				_, sess.TokensUsed, _ = guard.ConsumeVerificationTokens(resp.TokensUsed)
				_ = e.store.UpdateAudit(*sess)
			}
			res.Summary = "Erro LLM no Auto-Invariant Hunter: " + err.Error()
			break
		}
		_, curTok, _ := guard.ConsumeVerificationTokens(resp.TokensUsed)
		sess.TokensUsed = curTok
		_ = e.store.UpdateAudit(*sess)

		step, parseErr := parsePlannerStep(resp.Content)
		if parseErr != nil {
			history = append(history,
				llm.Message{Role: "assistant", Content: resp.Content},
				llm.Message{Role: "user", Content: "ERRO: responda apenas com JSON válido {thought, action, args}."},
			)
			continue
		}
		history = append(history, llm.Message{Role: "assistant", Content: resp.Content})

		if strings.TrimSpace(step.Thought) != "" {
			_, _ = e.postChat(sess.ID, "assistant", "logic", "text",
				fmt.Sprintf("Auto-Invariant Hunter (Passo %d/%d) — %s", stepIdx, maxSteps, step.Action),
				step.Thought, map[string]any{"worker": "invariant-hunter", "step": stepIdx})
		}

		var obs string
		action := strings.ToLower(strings.TrimSpace(step.Action))
		switch action {
		case "read_code":
			if readSteps >= 1 {
				obs = "BLOQUEADO (limite de leitura atingido no Auto-Invariant Hunter): chame 'run_stateful_fuzzer' ou 'test_on_anvil_fork' AGORA!"
				break
			}
			readSteps++
			fArg := strArgAny(step.Args, "file", "path", "file_path", "filePath")
			if _, err := ValidateReadPath(repoDir, fArg); err != nil {
				obs = err.Error()
			} else {
				sLine := intArgAny(step.Args, 1, "start_line", "startLine")
				eLine := intArgAny(step.Args, sLine+200, "end_line", "endLine")
				obs = e.toolReadCode(repoDir, fArg, sLine, eLine)
				if !strings.HasPrefix(obs, "Erro") {
					guard.RecordFileRead(fArg)
					guard.RecordCodeDigest(fArg, BuildCompactCodeDigest(fArg, obs))
				}
			}

		case "run_stateful_fuzzer", "test_hypothesis_foundry", "test_on_anvil_fork":
			res.Executed = true
			testName := sanitizeTestName(strArgAny(step.Args, "test_name", "name", "testName"))
			solCode := strArgAny(step.Args, "solidity_code", "code", "solidity")
			fuzzRuns := intArgAny(step.Args, 512, "fuzz_runs", "runs")
			mode := "fuzz_stateful"
			forkURL := ""
			if action == "test_on_anvil_fork" || isOnChainTarget {
				mode = "anvil_fork"
				forkSpec := strArgAny(step.Args, "chain_or_rpc", "fork_url", "chain")
				if forkSpec == "" && strings.Contains(sess.TargetPath, "@") {
					parts := strings.SplitN(sess.TargetPath, "@", 2)
					forkSpec = parts[1]
				}
				forkURL, _ = evm.ResolveChainRPC(forkSpec, e.cfg.DefaultRPCURL)
			}
			if err := ValidateFoundryCode(solCode); err != nil {
				obs = err.Error()
			} else if strings.TrimSpace(solCode) == "" {
				obs = "Erro: solidity_code vazio."
			} else {
				sbx := evm.RunAdversarialSandbox(ctx, evm.SandboxExecOptions{
					RepoDir:       repoDir,
					FoundryBinDir: e.cfg.FoundryBinDir,
					TestName:      testName,
					SolidityCode:  solCode,
					Mode:          mode,
					FuzzRuns:      fuzzRuns,
					ForkURL:       forkURL,
				})
				res.Compiled = sbx.Compiled
				res.Passed = sbx.Passed
				res.TestName = testName
				res.SolidityCode = solCode
				res.Output = sbx.Output

				hasFail := sbx.Compiled && strings.Contains(sbx.Output, "[FAIL")
				if hasFail {
					res.CounterexampleFound = true
				}

				tID := uuid.NewString()
				_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
					ID: tID, AuditID: sess.ID, ParentID: goalID, Worker: "logic", Kind: "invariant_run",
					Title:       fmt.Sprintf("Auto-Fuzz #%d [%s] compiled=%v passed=%v counterexample=%v", campNum, testName, sbx.Compiled, sbx.Passed, hasFail),
					Description: fmt.Sprintf("Foundry Stateful/Fork Fuzz (%s, %d runs, %dms).", mode, fuzzRuns, sbx.DurationMs),
					Status:      "confirmed", Severity: "info", Category: "invariant", Confidence: 0.96,
					Evidence: map[string]any{
						"compiled":       sbx.Compiled,
						"passed":         sbx.Passed,
						"counterexample": hasFail,
						"mode":           mode,
						"fuzz_runs":      fuzzRuns,
						"solidity_code":  solCode,
						"output":         sbx.Output,
					},
				})
				_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: goalID, ToID: tID, Relation: "yields"})

				_, _ = e.postChat(sess.ID, "tool", "logic", "tool_card",
					fmt.Sprintf("Auto-Fuzz(%s) compiled=%v passed=%v counterexample=%v", testName, sbx.Compiled, sbx.Passed, hasFail),
					"```text\n"+truncateText(sbx.Output, 1600)+"\n```", nil)

				if hasFail {
					res.Summary = fmt.Sprintf("ANOMALIA / CONTRAEXEMPLO REAL OBSERVADO NA EVM (%s, mode=%s)! Analise o trace abaixo, amplifique o caminho e confirme se há impacto econômico real:\n%s",
						testName, mode, truncateText(sbx.Output, 2200))
					return res
				}
				if sbx.Compiled && sbx.Passed {
					res.Summary = fmt.Sprintf("Experimento Foundry (%s, mode=%s) compilou e passou (%dms). Trace observado:\n%s",
						testName, mode, sbx.DurationMs, truncateText(sbx.Output, 1200))
					return res
				}
				obs = fmt.Sprintf("Falha de compilação no Fuzzer/Fork (compiled=%v, %dms):\n%s\nCorrija o código Solidity e reexecute!", sbx.Compiled, sbx.DurationMs, sbx.Output)
			}

		case "finish_campaign":
			res.Summary = strArgAny(step.Args, "summary", "reason")
			return res

		default:
			obs = "Use read_code, run_stateful_fuzzer, test_on_anvil_fork ou finish_campaign."
		}

		history = append(history, llm.Message{Role: "user", Content: observationForHistory(repoDir, obs)})
	}

	if res.Summary == "" {
		res.Summary = fmt.Sprintf("Auto-Invariant Hunter #%d finalizado (executed=%v, compiled=%v, counterexample=%v).", campNum, res.Executed, res.Compiled, res.CounterexampleFound)
	}
	return res
}
