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

const invariantHunterSystemPrompt = `Você é o ARQUITETO DE FUZZING STATEFUL & INVARIANTES (Auto-Invariant Hunter) do ChainArtex v5.
Sua missão é descobrir QUEBRAS INÉDITAS DE INVARIANTES usando Foundry Stateful Fuzzing / Property Testing diretamente nos contratos reais do protocolo — testando sequências, valores extremos, avanços de tempo (vm.warp), múltiplos atores e variáveis ocultas (como ETH forçado via vm.deal / selfdestruct) que a leitura manual não enxerga!

REGRAS TÉCNICAS PARA COMPILAR E FUZZAR DE PRIMEIRA:
1. O sandbox preserva o foundry.toml, remappings.txt e lib/ (forge-std, openzeppelin, solady) do repositório!
2. Em projetos Foundry nativos (src/), o teste roda em test/chainartex/<Nome>.t.sol → importe contratos com "../../src/Nome.sol" OU "src/Nome.sol" (conforme remappings) e "forge-std/Test.sol" (ou declare interface Vm mínima se preferir).
3. Em projetos Hardhat (contracts/), o teste roda em test_chainartex/<Nome>.t.sol → importe com "../contracts/Nome.sol".
4. Escreva funções "testFuzz_*" que testem invariantes econômicos reais e variáveis ocultas:
   - Conservação de valor / solvência (contabilidade interna vs saldo real após ETH forçado),
   - Fronteiras extremas (amount = 1 wei, uint96 max, block.timestamp == maturity),
   - Sequências multi-step (mint/deposit -> time warp -> partial redeem/exit -> clearDefault/withdraw).
5. Se um teste de invariante FALHAR com contraexemplo real (compiled=true, passed=false, [FAIL: ...]), isso é OURO — você acabou de descobrir um contraexemplo empírico na EVM!
6. Se a compilação falhar, leia o erro exato do compilador na OBSERVATION, corrija imports/construtor e rode de novo!
7. NUNCA use cheatcodes proibidos (vm.ffi, vm.broadcast, vm.writeFile, vm.envString).

FERRAMENTAS E SCHEMA EXATO DE "args":
- "read_code": {"file": "src/Arquivo.sol", "start_line": 1, "end_line": 200}
- "run_stateful_fuzzer": {"test_name": "InvariantHunt", "fuzz_runs": 512, "solidity_code": "// SPDX-License-Identifier: MIT\n..."}
- "finish_campaign": {"summary": "Resumo dos invariantes testados e eventuais contraexemplos encontrados."}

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

// RunAutoInvariantFuzzerCampaign proactively synthesizes and executes Foundry stateful fuzzing / invariants
// using the dedicated Verification Reserve vault to uncover bugs that static reading missed.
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
	if client == nil || !client.Enabled() || e.cfg.FoundryBinDir == "" || len(files) == 0 {
		res.Summary = "Auto-Invariant Hunter ignorado (LLM, Foundry ou arquivos .sol indisponíveis)."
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

	var fileList []string
	for i, f := range files {
		if i >= 20 {
			break
		}
		fileList = append(fileList, fmt.Sprintf("- %s (%d linhas)", f.RelPath, len(f.Lines)))
	}

	var prompt strings.Builder
	prompt.WriteString(fmt.Sprintf("CAMPANHA AUTOMÁTICA DE FUZZING STATEFUL #%d — %s\n", campNum, sess.Name))
	prompt.WriteString("ARQUIVOS CORE:\n" + strings.Join(fileList, "\n") + "\n\n")
	prompt.WriteString(truncateText(evm.FormatStateCouplingReport(coupling, 12), 2000) + "\n\n")
	prompt.WriteString("VARIÁVEIS OCULTAS PARA TESTAR NO FUZZER:\n- " + strings.Join(hidden, "\n- ") + "\n")
	if harness := evm.ExtractFoundryHarnessContext(repoDir, files); harness != "" {
		prompt.WriteString("\n" + truncateText(harness, 3200) + "\n")
	}
	if strings.TrimSpace(focusHint) != "" {
		prompt.WriteString("\nFOCO PRIORITÁRIO DESTA CAMPANHA: " + focusHint + "\n")
	}
	prompt.WriteString("\nREGRA OBRIGATÓRIA: você tem no máximo 1 leitura opcional. Chame 'run_stateful_fuzzer' IMEDIATAMENTE usando os construtores e o setUp() acima! Se falhar ao compilar, leia o erro, corrija e reexecute!")

	client = client.WithConversation()
	history := []llm.Message{
		{Role: "system", Content: invariantHunterSystemPrompt},
		{Role: "user", Content: prompt.String()},
	}

	_, _ = e.postChat(sess.ID, "system", "logic", "tool_card",
		fmt.Sprintf("Auto-Invariant Hunter #%d Ativado (Foundry Stateful Fuzzer)", campNum),
		"Sintetizando invariantes de solvência, variáveis ocultas e fuzzing multi-ator contra contratos reais...", nil)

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
				Content: "ÚLTIMO PASSO: execute run_stateful_fuzzer com a versão corrigida agora ou chame finish_campaign.",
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
		switch strings.ToLower(strings.TrimSpace(step.Action)) {
		case "read_code":
			if readSteps >= 1 {
				obs = "BLOQUEADO (limite de leitura atingido no Auto-Invariant Hunter): use o Harness de Construtores/setUp() já fornecido acima e chame 'run_stateful_fuzzer' AGORA!"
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

		case "run_stateful_fuzzer", "test_hypothesis_foundry":
			res.Executed = true
			testName := sanitizeTestName(strArgAny(step.Args, "test_name", "name", "testName"))
			solCode := strArgAny(step.Args, "solidity_code", "code", "solidity")
			fuzzRuns := intArgAny(step.Args, 512, "fuzz_runs", "runs")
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
					Mode:          "fuzz_stateful",
					FuzzRuns:      fuzzRuns,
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
					Description: fmt.Sprintf("Foundry Stateful Fuzz (%d runs, %dms, src=%s).", fuzzRuns, sbx.DurationMs, sbx.SrcDir),
					Status:      "confirmed", Severity: "info", Category: "invariant", Confidence: 0.96,
					Evidence: map[string]any{
						"compiled":       sbx.Compiled,
						"passed":         sbx.Passed,
						"counterexample": hasFail,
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
					res.Summary = fmt.Sprintf("CONTRAEXEMPLO REAL ENCONTRADO NO FOUNDRY FUZZER (%s, %d runs)! Investigue e transforme em achado VERIFIED-POC:\n%s",
						testName, fuzzRuns, truncateText(sbx.Output, 2200))
					return res
				}
				if sbx.Compiled && sbx.Passed {
					res.Summary = fmt.Sprintf("Fuzzer compilou e rodou %d execuções (%s): todos os invariantes desta rodada passaram (%dms). Saída:\n%s",
						fuzzRuns, testName, sbx.DurationMs, truncateText(sbx.Output, 1000))
					return res
				}
				obs = fmt.Sprintf("Falha de compilação no Fuzzer (compiled=%v, %dms):\n%s\nCorrija o código Solidity e reexecute!", sbx.Compiled, sbx.DurationMs, sbx.Output)
			}

		case "finish_campaign":
			res.Summary = strArgAny(step.Args, "summary", "reason")
			return res

		default:
			obs = "Use read_code, run_stateful_fuzzer ou finish_campaign."
		}

		history = append(history, llm.Message{Role: "user", Content: observationForHistory(repoDir, obs)})
	}

	if res.Summary == "" {
		res.Summary = fmt.Sprintf("Auto-Invariant Hunter #%d finalizado (executed=%v, compiled=%v, counterexample=%v).", campNum, res.Executed, res.Compiled, res.CounterexampleFound)
	}
	return res
}
