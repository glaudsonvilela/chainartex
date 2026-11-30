package agent

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"chainartex/internal/evm"
	"chainartex/internal/graph"
	"chainartex/internal/llm"

	"github.com/google/uuid"
)

const pocProverSystemPrompt = `Você é o ESPECIALISTA DE PROVAS EXECUTÁVEIS EM FOUNDRY (PoC-Prover Worker) do ChainArtex.
Sua ÚNICA missão é transformar um achado de auditoria ("CODE-VERIFIED") em uma PROVA EXECUTÁVEL E REPRODUTÍVEL na EVM usando Foundry local isolado (ou stateful fuzzer), corrigindo erros de compilação até o teste compilar e demonstrar o bug/invariante quebrado!

REGRAS TÉCNICAS PARA COMPILAR DE PRIMEIRA (Foundry Nativo & Hardhat):
1. O sandbox copia o repositório, preserva foundry.toml + remappings.txt + symlink de lib/ (forge-std, openzeppelin, solady) e configura auto_detect_solc.
2. Em projetos Foundry nativos (com src/ e foundry.toml), o teste roda em test/chainartex/<Nome>.t.sol → importe contratos com "../../src/Nome.sol" (ou "src/Nome.sol") e pode usar "forge-std/Test.sol" OU interface Vm mínima!
3. Em projetos Hardhat (com contracts/), o teste roda em test_chainartex/<Nome>.t.sol → importe com "../contracts/Nome.sol".
4. Interface Vm mínima (caso não importe forge-std/Test.sol):
   interface Vm { function prank(address) external; function deal(address,uint256) external; function warp(uint256) external; function expectRevert() external; function expectRevert(bytes memory) external; }
   Vm constant vm = Vm(address(uint160(uint256(keccak256("hevm cheat code")))));
5. Para bugs em funções internas, crie um contrato Harness que HERDA do contrato real (ou mocks mínimos das interfaces externas) e exponha a função para provar o revert/panic 0x11 ou drenagem de saldo com assertGt/assertEq.
6. Se a primeira compilação falhar, LEIA O ERRO EXATO do compilador na OBSERVATION, ajuste imports/assinaturas/construtor e rode de novo!
7. NUNCA use cheatcodes proibidos (vm.ffi, vm.broadcast, vm.writeFile, vm.envString).

FERRAMENTAS E SCHEMA EXATO DE "args" (OBRIGATÓRIO):
- "read_code": {"file": "caminho/arquivo.sol", "start_line": 1, "end_line": 220}
- "read_function": {"file": "caminho/arquivo.sol", "function": "nomeDaFuncao"}
- "test_hypothesis_foundry": {"test_name": "PoC_BugName", "solidity_code": "// SPDX-License-Identifier: MIT\npragma solidity ..."}
- "run_stateful_fuzzer": {"test_name": "Fuzz_BugName", "fuzz_runs": 256, "solidity_code": "..."}
- "test_on_anvil_fork": {"test_name": "Fork_BugName", "chain_or_rpc": "base|arbitrum|bsc|ethereum|optimism|polygon|https://...", "solidity_code": "// SPDX-License-Identifier: MIT\npragma solidity ..."}
- "conclude_unverifiable": {"reason": "Explicação técnica objetiva de por que não pôde ser compilado/reproduzido."}

Responda ESTRITAMENTE com UM objeto JSON válido:
{"thought": "Análise do contrato/erro de compilação e plano da prova Solidity.", "action": "...", "args": {...}}`

type PoCProverResult struct {
	Attempted    bool
	Verified     bool
	Compiled     bool
	Passed       bool
	RunID        string
	Mode         string
	TestName     string
	SolidityCode string
	Output       string
	Summary      string
}

// RunPoCProverWorker runs a dedicated auto-debug loop (up to 6 steps) to prove a candidate finding in Foundry.
func (e *Engine) RunPoCProverWorker(
	ctx context.Context,
	sess *graph.AuditSession,
	repoDir string,
	client *llm.Client,
	guard *ExecutionGuard,
	finding graph.ExplorationNode,
	files []evm.SourceFile,
	hierarchy *evm.ContractHierarchy,
) PoCProverResult {
	var result PoCProverResult
	if client == nil || !client.Enabled() || e.cfg.FoundryBinDir == "" {
		result.Summary = "PoC-Prover ignorado (LLM ou Foundry indisponível)."
		return result
	}
	if guard.VerificationBudgetRemaining() < 12000 {
		result.Summary = "PoC-Prover ignorado (reserva de verificação esgotada)."
		return result
	}

	file := fmt.Sprintf("%v", finding.Evidence["file"])
	if file == "<nil>" {
		file = ""
	}
	proverRepoDir := resolveSolidityProjectDir(repoDir, file)
	fn := fmt.Sprintf("%v", finding.Evidence["function"])
	if fn == "<nil>" {
		fn = ""
	}

	var initPrompt strings.Builder
	initPrompt.WriteString(fmt.Sprintf("ACHADO PARA PROVAR EM FOUNDRY:\n- Título: %s\n- Severidade: %s\n- Arquivo: %s:%v\n- Função: %s\n- Descrição: %s\n- Impacto: %v\n",
		finding.Title, finding.Severity, file, finding.Evidence["line"], fn, finding.Description, finding.Evidence["impact"]))

	if file != "" && fn != "" {
		codeSnippet := e.toolReadFunctionWithHierarchy(repoDir, file, fn, hierarchy)
		initPrompt.WriteString("\nTRECHO DA FUNÇÃO ALVO:\n" + truncateText(codeSnippet, 3500) + "\n")
	} else if file != "" {
		codeSnippet := e.toolReadCode(repoDir, file, 1, 200)
		initPrompt.WriteString("\nTRECHO DO ARQUIVO ALVO:\n" + truncateText(codeSnippet, 3500) + "\n")
	}
	if hierarchy != nil && file != "" {
		initPrompt.WriteString("\nHIERARQUIA:\n" + truncateText(hierarchy.FormatContractHierarchy(file, fn, files), 1400) + "\n")
	}
	if harness := evm.ExtractFoundryHarnessContext(repoDir, files); harness != "" {
		initPrompt.WriteString("\n" + truncateText(harness, 3200) + "\n")
	}
	initPrompt.WriteString("\nREGRA OBRIGATÓRIA: você tem no máximo 1 leitura opcional. Escreva e execute 'test_hypothesis_foundry' ou 'run_stateful_fuzzer' IMEDIATAMENTE usando os construtores e o setUp() acima. Se houver erro de compilação, corrija e reexecute até passar!")

	readSteps := 0
	executeStep := func(ctx context.Context, step plannerStep) (obs string, done bool) {
		action := strings.ToLower(strings.TrimSpace(step.Action))
		switch action {
		case "read_code":
			if readSteps >= 1 {
				obs = "BLOQUEADO (limite de leitura atingido no PoC-Prover): você já recebeu o Harness de Construtores/setUp() acima e já fez sua leitura permitida. AGORA você DEVE chamar 'test_hypothesis_foundry' ou 'run_stateful_fuzzer' com código Solidity executável!"
				break
			}
			readSteps++
			fArg := strArgAny(step.Args, "file", "path", "file_path", "filePath")
			if fArg == "" {
				fArg = file
			}
			if _, err := ValidateReadPath(repoDir, fArg); err != nil {
				step.outcome("rejected", "invalid_request", "Correct the rejected input before retrying.")
				obs = err.Error()
			} else {
				sLine := intArgAny(step.Args, 1, "start_line", "startLine", "from")
				eLine := intArgAny(step.Args, sLine+220, "end_line", "endLine", "to")
				obs = e.toolReadCodeOutcome(step, repoDir, fArg, sLine, eLine)
				guard.RecordFileRead(fArg)
			}

		case "read_function":
			if readSteps >= 1 {
				obs = "BLOQUEADO (limite de leitura atingido no PoC-Prover): chame 'test_hypothesis_foundry' ou 'run_stateful_fuzzer' agora usando o Harness de Construtores já fornecido!"
				break
			}
			readSteps++
			fArg := strArgAny(step.Args, "file", "path", "file_path", "filePath")
			if fArg == "" {
				fArg = file
			}
			fnArg := strArgAny(step.Args, "function", "fn", "function_name", "method", "name")
			obs = e.toolReadFunctionOutcome(step, repoDir, fArg, fnArg, hierarchy)
			if !strings.HasPrefix(obs, "Erro") && !strings.HasPrefix(obs, "guard:") {
				guard.RecordFileRead(fArg)
			}

		case "test_hypothesis_foundry", "run_stateful_fuzzer", "test_on_anvil_fork":
			if action == "test_on_anvil_fork" && useNormaLocalWorker(*sess, repoDir) {
				obs = "Fork/RPC is unavailable in the local Norma scope; use local fixtures."
				break
			}
			result.Attempted = true
			testName := sanitizeTestName(strArgAny(step.Args, "test_name", "name", "testName"))
			solCode := strArgAny(step.Args, "solidity_code", "code", "solidity", "test_code")
			mode := "unit"
			fuzzRuns := 0
			forkURL := ""
			if action == "run_stateful_fuzzer" {
				mode = "fuzz_stateful"
				fuzzRuns = intArgAny(step.Args, 256, "fuzz_runs", "runs")
			} else if action == "test_on_anvil_fork" || strings.HasPrefix(sess.TargetPath, "addr:") {
				mode = "anvil_fork"
				forkSpec := strArgAny(step.Args, "chain_or_rpc", "fork_url", "chain")
				if forkSpec == "" && strings.Contains(sess.TargetPath, "@") {
					parts := strings.SplitN(sess.TargetPath, "@", 2)
					forkSpec = parts[1]
				}
				forkURL, _ = evm.ResolveChainRPC(forkSpec, e.cfg.DefaultRPCURL)
			}
			if err := ValidateFoundryCode(solCode); err != nil {
				step.outcome("rejected", "invalid_request", "Correct the rejected input before retrying.")
				obs = err.Error()
			} else if strings.TrimSpace(solCode) == "" {
				step.outcome("rejected", "empty_source", "Provide Solidity source before retrying.")
				obs = "Erro: solidity_code vazio."
			} else {
				res := evm.RunAdversarialSandbox(ctx, evm.SandboxExecOptions{
					RepoDir:       proverRepoDir,
					FoundryBinDir: e.cfg.FoundryBinDir,
					TestName:      testName,
					SolidityCode:  solCode,
					Mode:          mode,
					FuzzRuns:      fuzzRuns,
					ForkURL:       forkURL,
				})
				step.sandboxOutcome(res.Compiled, res.Passed)
				result.Compiled = res.Compiled
				result.Passed = res.Passed
				result.Mode = mode
				result.TestName = testName
				result.SolidityCode = solCode
				result.Output = res.Output

				tID := uuid.NewString()
				_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
					ID:            tID,
					AuditID:       sess.ID,
					ParentID:      finding.ID,
					AnchorAssetID: finding.AnchorAssetID,
					Worker:        "logic",
					Kind:          "invariant_run",
					Title:         fmt.Sprintf("PoC-Prover [%s] compiled=%v passed=%v", testName, res.Compiled, res.Passed),
					Description:   fmt.Sprintf("Verificação automática (%s, src=%s) em %dms.", mode, res.SrcDir, res.DurationMs),
					Status:        "confirmed",
					Severity:      "info",
					Category:      "invariant",
					Confidence:    0.96,
					Evidence: map[string]any{
						"compiled":      res.Compiled,
						"passed":        res.Passed,
						"mode":          mode,
						"solidity_code": solCode,
						"output":        res.Output,
					},
				})
				_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{
					ID: uuid.NewString(), AuditID: sess.ID, FromID: finding.ID, ToID: tID, Relation: "verifies",
				})

				_, _ = e.postChat(sess.ID, "tool", "logic", "tool_card",
					fmt.Sprintf("PoC-Prover(%s) compiled=%v passed=%v", testName, res.Compiled, res.Passed),
					"```text\n"+truncateText(res.Output, 1400)+"\n```", nil)

				if res.Compiled && res.Passed {
					if okMeth, _, methReject := ValidatePoCMethodology(solCode, finding.Description, fmt.Sprintf("%v", finding.Evidence["impact"])); !okMeth {
						step.outcome("rejected", "methodology_rejected", "Correct methodology before claiming proof.")
						obs = fmt.Sprintf("Foundry compilou e passou, MAS A POC FOI REJEITADA POR FALHA METODOLÓGICA (Falso Positivo): %s\nReescreva o teste sem Time-Travel/Lookahead entre pernas, sem liquidar em DEX congelada após vm.warp e sem vm.mockCall/vm.store, ou chame conclude_unverifiable!", methReject)
						break
					}
					okBind, bindMsg := verifyProverSnapshot(func() (graph.AuditSnapshot, error) { return e.store.EvidenceSnapshot(ctx, sess.ID) }, tID, finding.ID, file, fn, finding.Title)
					if !okBind {
						step.outcome("rejected", "proof_binding_rejected", "Resolve evidence loading or binding before claiming proof.")
						obs = "Prova não confirmada: " + bindMsg
						break
					}
					result.RunID = tID
					result.Verified = true
					result.Summary = fmt.Sprintf("VERIFIED-POC (run_id=%s): teste `%s` (%s) compilou, passou em %dms e comprovou vínculo com `%s`.", tID, testName, mode, res.DurationMs, res.SrcDir)
					return obs, true
				}
				obs = fmt.Sprintf("Foundry result (compiled=%v, passed=%v, src=%s, %dms):\n%s\n\nAnalise o erro acima, corrija o código Solidity e tente novamente!", res.Compiled, res.Passed, res.SrcDir, res.DurationMs, res.Output)
			}

		case "conclude_unverifiable":
			reason := strArgAny(step.Args, "reason", "description", "summary")
			result.Summary = "PoC não verificável automaticamente no sandbox offline: " + reason
			return obs, true

		default:
			obs = fmt.Sprintf("Ação desconhecida no PoC-Prover: %s. Use read_code, read_function, test_hypothesis_foundry, run_stateful_fuzzer ou conclude_unverifiable.", step.Action)
		}

		return obs, false
	}
	if useNormaLocalWorker(*sess, repoDir) {
		err := e.runNormaLocalProver(ctx, sess, repoDir, client, guard, initPrompt.String(), executeStep)
		if err != nil && result.Summary == "" {
			result.Summary = "Verificação local interrompida: " + err.Error()
		}
	} else {
		client = client.WithoutTools().WithConversation()
		history := []llm.Message{
			{Role: "system", Content: pocProverSystemPrompt},
			{Role: "user", Content: initPrompt.String()},
		}

		_, _ = e.postChat(sess.ID, "system", "logic", "tool_card",
			"PoC-Prover Ativado → "+truncateText(finding.Title, 70),
			fmt.Sprintf("Iniciando verificação executável em Foundry para `%s` (`%s`)...", file, fn), nil)

		const maxProverSteps = 10
		for stepIdx := 1; stepIdx <= maxProverSteps; stepIdx++ {
			if guard.VerificationBudgetRemaining() <= 0 {
				break
			}
			compressed := append([]llm.Message(nil), history...)
			if stepIdx == maxProverSteps {
				compressed = append(compressed, llm.Message{
					Role:    "user",
					Content: "ÚLTIMO PASSO DO POC-PROVER: execute a versão corrigida de test_hypothesis_foundry agora ou chame conclude_unverifiable.",
				})
			}

			resp, err := client.ChatHistory(ctx, compressed)
			if err != nil {
				if resp.TokensUsed > 0 {
					_, sess.TokensUsed, _ = guard.ConsumeVerificationTokens(resp.TokensUsed)
					_ = e.store.UpdateAudit(*sess)
				}
				result.Summary = "Erro LLM no PoC-Prover: " + err.Error()
				break
			}
			_, curTokens, _ := guard.ConsumeVerificationTokens(resp.TokensUsed)
			sess.TokensUsed = curTokens
			_ = e.store.UpdateAudit(*sess)

			step, parseErr := parsePlannerStepFromResponse(resp)
			if parseErr != nil {
				history = append(history,
					llm.Message{Role: "assistant", Content: resp.Content},
					llm.Message{Role: "user", Content: plannerToolRepairFeedback(parseErr)},
				)
				continue
			}
			history = append(history, llm.Message{Role: "assistant", Content: resp.Content})

			if strings.TrimSpace(step.Thought) != "" {
				_, _ = e.postChat(sess.ID, "assistant", "logic", "text",
					fmt.Sprintf("PoC-Prover (Passo %d/%d) — %s", stepIdx, maxProverSteps, step.Action),
					step.Thought, map[string]any{"worker": "poc-prover", "step": stepIdx})
			}

			obs, done := executeStep(ctx, step)
			if done {
				return result
			}

			history = append(history, llm.Message{Role: "user", Content: observationForHistory(repoDir, obs)})
		}

	}

	if result.Summary == "" {
		result.Summary = fmt.Sprintf("PoC-Prover esgotou tentativas (attempted=%v, compiled=%v, passed=%v).", result.Attempted, result.Compiled, result.Passed)
	}
	return result
}

// RunFinalVerificationAndJudgePhase runs automatically at the end of an audit to:
// 1) Execute PoC-Prover on unverified Critical/High/Medium findings (up to 3 findings),
// 2) Run the independent LLM Judge with inheritance/recovery + PoC context on EVERY confirmed finding,
// 3) Return a consolidated verification report section.
func (e *Engine) RunFinalVerificationAndJudgePhase(
	ctx context.Context,
	sess *graph.AuditSession,
	repoDir string,
	client *llm.Client,
	guard *ExecutionGuard,
) (verifiedPoCs int, approvedFindings int, refutedByJudge int, reportSection string, reviewErr error) {
	snap, err := e.store.EvidenceSnapshot(ctx, sess.ID)
	if err != nil {
		return 0, 0, 0, "", fmt.Errorf("carregar evidências da revisão final: %w", err)
	}

	var findings []graph.ExplorationNode
	for _, n := range snap.ExplorationNodes {
		if n.Kind == "finding" && (n.Status == "confirmed" || n.Status == "candidate" || n.Status == "review_unavailable") {
			findings = append(findings, n)
		}
	}
	if len(findings) == 0 {
		return 0, 0, 0, "", nil
	}

	// Prioritize Critical -> High -> Medium -> Low
	sevRank := map[string]int{"critical": 4, "high": 3, "medium": 2, "low": 1, "info": 0}
	sort.Slice(findings, func(i, j int) bool {
		return sevRank[strings.ToLower(findings[i].Severity)] > sevRank[strings.ToLower(findings[j].Severity)]
	})

	files, err := evm.LoadSolidityFiles(repoDir)
	if err != nil {
		return 0, 0, 0, "", fmt.Errorf("carregar fontes da revisão final: %w", err)
	}
	hierarchy := evm.BuildInheritanceGraph(files)

	_, _ = e.postChat(sess.ID, "system", "remediation", "tool_card",
		fmt.Sprintf("Fase Final Obrigatória — PoC-Prover & Juiz Econômico (%d achado(s))", len(findings)),
		"Validando provas executáveis no Foundry e calibrando severidade com o Juiz Independente (com análise de herança e funções de emergência)...", nil)

	var sb strings.Builder
	sb.WriteString("\n\n### Veredito Final — PoC-Prover & Juiz Independente\n")

	proverBudgetCount := 0
	for _, f := range findings {
		if f.Evidence == nil {
			f.Evidence = map[string]any{}
		}
		alreadyVerified := fmt.Sprintf("%v", f.Evidence["proof_status"]) == "VERIFIED-POC"
		alreadyAttempted, _ := f.Evidence["poc_attempted"].(bool)
		pocSummary := ""
		if diag := fmt.Sprintf("%v", f.Evidence["poc_diagnostic"]); diag != "" && diag != "<nil>" {
			pocSummary = diag
		}
		hasPoC := false

		// Run PoC-Prover for up to top 3 Critical/High/Medium unverified findings that were NOT already attempted inline!
		sevLow := strings.ToLower(f.Severity)
		if !alreadyVerified && !alreadyAttempted && proverBudgetCount < 3 && (sevLow == "critical" || sevLow == "high" || sevLow == "medium") {
			if guard.VerificationBudgetRemaining() >= 12000 && (len(files) > 0 || strings.HasPrefix(sess.TargetPath, "addr:")) {
				proverBudgetCount++
				f.Evidence["poc_attempted"] = true
				pocRes := e.RunPoCProverWorker(ctx, sess, repoDir, client, guard, f, files, hierarchy)
				pocSummary = pocRes.Summary
				if pocRes.Verified {
					hasPoC = true
					verifiedPoCs++
					if sevLow == "critical" {
						guard.MarkVerifiedCritical()
					}
					f.Evidence["proof_status"] = "VERIFIED-POC"
					f.Evidence["poc_run_id"] = pocRes.RunID
					f.Evidence["poc_test_name"] = pocRes.TestName
					f.Evidence["poc_code"] = pocRes.SolidityCode
					f.Evidence["poc_output"] = truncateText(pocRes.Output, 2000)
				} else if pocRes.Attempted {
					f.Evidence["poc_diagnostic"] = pocRes.Summary
				}
			}
		} else if alreadyVerified {
			if snapNow, sErr := e.store.EvidenceSnapshot(ctx, sess.ID); sErr == nil {
				runID := fmt.Sprintf("%v", f.Evidence["poc_run_id"])
				if runID == "<nil>" {
					runID = ""
				}
				fileCheck := fmt.Sprintf("%v", f.Evidence["file"])
				fnCheck := fmt.Sprintf("%v", f.Evidence["function"])
				if okBind, bindMsg, bindMeta := ValidatePoCExecutionBinding(snapNow, runID, f.ParentID, fileCheck, fnCheck, f.Title); okBind {
					hasPoC = true
					for k, v := range bindMeta {
						f.Evidence[k] = v
					}
					verifiedPoCs++
					pocSummary = "PoC compilado, aprovado e vinculado: " + bindMsg
				} else {
					hasPoC = false
					f.Evidence["proof_status"] = "CODE-VERIFIED (vínculo PoC ausente)"
					pocSummary = "Vínculo de PoC recusado pelo verificador: " + bindMsg
				}
			} else {
				return verifiedPoCs, approvedFindings, refutedByJudge, sb.String(), fmt.Errorf("revalidar evidências persistidas: %w", sErr)
			}
		}

		file := fmt.Sprintf("%v", f.Evidence["file"])
		if file == "<nil>" {
			file = ""
		}
		fn := fmt.Sprintf("%v", f.Evidence["function"])
		if fn == "<nil>" {
			fn = ""
		}
		// Attach latest captured PoC code/methodology errors from terminal or sandbox runs if not already attached
		if fmt.Sprintf("%v", f.Evidence["poc_code"]) == "" || fmt.Sprintf("%v", f.Evidence["poc_code"]) == "<nil>" {
			if snapNow, sErr := e.store.EvidenceSnapshot(ctx, sess.ID); sErr == nil {
				for i := len(snapNow.ExplorationNodes) - 1; i >= 0; i-- {
					rn := snapNow.ExplorationNodes[i]
					if rn.Kind == "invariant_run" && rn.ID == evidenceString(f.Evidence, "poc_run_id") && boolFromEvidence(rn.Evidence, "passed") {
						if sc := strings.TrimSpace(fmt.Sprintf("%v", rn.Evidence["solidity_code"])); sc != "" && sc != "<nil>" {
							f.Evidence["poc_code"] = sc
							if okM, _, mRej := ValidatePoCMethodology(sc, f.Description, fmt.Sprintf("%v", f.Evidence["impact"])); !okM {
								hasPoC = false
								f.Evidence["poc_methodology_valid"] = false
								f.Evidence["poc_methodology_error"] = mRej
							}
							break
						}
					}
				}
			}
		}
		hCtx := ""
		if hierarchy != nil && (file != "" || fn != "") {
			hCtx = hierarchy.FormatContractHierarchy(file, fn, files)
		}

		verdict, jTok := RunLLMJudgeReviewWithContext(ctx, client, f, hCtx, pocSummary, hasPoC)
		if jTok > 0 {
			_, curTok, _ := guard.ConsumeVerificationTokens(jTok)
			sess.TokensUsed = curTok
			_ = e.store.UpdateAudit(*sess)
		}

		f.Severity = verdict.CalibratedSeverity
		f.Confidence = verdict.Confidence
		f.Evidence["proof_status"] = verdict.ProofStatus
		f.Evidence["economic_feasibility"] = verdict.EconomicFeasibility
		f.Evidence["judge_critique"] = verdict.Critique
		f.Evidence["judge_approved"] = verdict.Approved
		f.Evidence["judge_available"] = verdict.JudgeAvailable
		statusTag := "APROVADO"
		if !verdict.JudgeAvailable || verdict.ProofStatus == "REVIEW_UNAVAILABLE" {
			f.Status = "review_unavailable"
			statusTag = "REVISÃO INDISPONÍVEL (NÃO APROVADO)"
		} else if !verdict.Approved {
			f.Status = "refuted_by_judge"
			refutedByJudge++
			statusTag = "REJEITADO PELO JUIZ"
		} else {
			f.Status = "confirmed"
			approvedFindings++
		}
		if err := e.store.UpsertExplorationNode(f); err != nil {
			return verifiedPoCs, approvedFindings, refutedByJudge, sb.String(), fmt.Errorf("persistir revisão final: %w", err)
		}
		cardTitle := fmt.Sprintf("Juiz [%s | %s | %s] %s", statusTag, strings.ToUpper(verdict.CalibratedSeverity), verdict.ProofStatus, truncateText(f.Title, 65))
		cardBody := fmt.Sprintf("**Local:** `%s` (`%s`)\n**Viabilidade Econômica:** %s\n**Crítica do Juiz:** %s", file, fn, verdict.EconomicFeasibility, verdict.Critique)
		if pocSummary != "" {
			cardBody += "\n**PoC-Prover:** " + pocSummary
		}
		reviewState := "pending"
		if verdict.Approved && hasPoC {
			reviewState = "validated"
		} else if verdict.JudgeAvailable && !verdict.Approved {
			reviewState = "refuted"
		}
		_, _ = e.postChat(sess.ID, "tool", "remediation", "tool_card", cardTitle, cardBody, map[string]any{"review_state": reviewState, "finding_id": f.ID})
		sb.WriteString(fmt.Sprintf("- **[%s | %s | %s]** %s (`%s`): %s\n", statusTag, strings.ToUpper(verdict.CalibratedSeverity), verdict.ProofStatus, f.Title, file, verdict.Critique))
		if !verdict.JudgeAvailable {
			return verifiedPoCs, approvedFindings, refutedByJudge, sb.String(), fmt.Errorf("revisão independente indisponível; conclusão não autorizada")
		}
	}

	return verifiedPoCs, approvedFindings, refutedByJudge, sb.String(), nil
}

// Missing evidence must never authorize a proof, even after a passing test.
func verifyProverSnapshot(load func() (graph.AuditSnapshot, error), runID, findingID, file, fn, title string) (bool, string) {
	snap, err := load()
	if err != nil {
		return false, "Não foi possível carregar as evidências; confirmação bloqueada: " + err.Error()
	}
	ok, reason, _ := ValidatePoCExecutionBinding(snap, runID, findingID, file, fn, title)
	return ok, reason
}
