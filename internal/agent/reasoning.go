package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"chainartex/internal/evm"
	"chainartex/internal/graph"
	"chainartex/internal/llm"

	"github.com/google/uuid"
)

type plannerStep struct {
	Outcome *toolOutcome   `json:"-"`
	CallID  string         `json:"call_id,omitempty"`
	Thought string         `json:"thought"`
	Action  string         `json:"action"`
	Args    map[string]any `json:"args"`
	Batch   []plannerStep  `json:"actions,omitempty"`
}

const reactSystemPrompt = `Você é o Planner Autônomo do ChainArtex — um engenheiro sênior de segurança Web3 e auditor econômico DeFi.
Você NÃO é um scanner linear. Seu papel é RACIOCINAR profundamente sobre o protocolo alvo, perfurar camada por camada (Proxy -> Router -> Vault -> Oracle -> Accounting -> Access Control), formular hipóteses concretas de falhas lógicas e econômicas, PROVÁ-LAS ou REFUTÁ-LAS executando testes Foundry no sandbox offline, e se autocorrigir se um teste falhar na compilação ou reverter.

A CADA TURNO, responda ESTRITAMENTE com UM único objeto JSON válido (sem texto fora do JSON):
{
  "thought": "Seu raciocínio técnico detalhado sobre o que descobriu até agora e qual camada investigar agora.",
  "action": "NOME_DA_FERRAMENTA",
  "args": { ... }
}

Ferramentas disponíveis:
1. "list_files": {} — Lista todos os arquivos .sol e contratos do protocolo.
2. "read_code": {"file": "src/Vault.sol", "start_line": 1, "end_line": 120} — Lê o código Solidity real para analisar invariantes, aritmética e transições de estado.
3. "search_symbol": {"symbol": "getReserves"} — Busca referências, chamadores e mutações de um símbolo em todos os contratos (perfuração cross-contract).
4. "run_slither": {} — Executa o Slither sob demanda para obter sinais estáticos complementares.
5. "propose_hypothesis": {"title": "...", "category": "economic|logic|oracle|rounding|reentrancy|access_control|accounting|invariant", "severity": "critical|high|medium|low", "reasoning": "..."} — Registra uma hipótese no Exploration Graph e retorna o hypothesis_id.
6. "test_hypothesis_foundry": {"hypothesis_id": "...", "test_name": "VaultInflationCheck", "solidity_code": "// SPDX-License-Identifier: MIT\npragma solidity ^0.8.24;\n..."} — Escreve e executa um teste de propriedade/invariante Foundry em sandbox isolado (FOUNDRY_OFFLINE=true) e retorna erros do solc ou trace completo da EVM (-vvvv). Não dependa de forge-std se lib/ não existir; use Vm minimalista (keccak256("hevm cheat code")) e require/assert.
7. "confirm_finding": {"hypothesis_id": "...", "title": "...", "severity": "critical|high|medium|low", "category": "...", "file": "...", "line": 42, "function": "...", "description": "...", "impact": "...", "remediation": "..."} — Promove uma hipótese PROVADA para achado confirmado no Exploration Graph.
8. "discard_hypothesis": {"hypothesis_id": "...", "reason": "..."} — Marca uma hipótese refutada como descartada no grafo e pivota para outra camada.
9. "query_onchain_storage": {"address": "0x...", "slot": "0x...", "rpc_url": "https://..."} — Lê um storage slot real na EVM.
10. "finish": {"summary": "Resumo executivo final das camadas perfuradas, hipóteses provadas e descartadas."} — Encerra a investigação autônoma.

Regras de ouro:
- SEMPRE leia o código real com read_code antes de propor hipóteses.
- Prefira PROVAR hipóteses críticas/econômicas com test_hypothesis_foundry antes de chamar confirm_finding.
- Se test_hypothesis_foundry retornar erro de compilação, leia o erro, corrija o Solidity e tente novamente.
- Se o contrato se defender corretamente contra sua hipótese, chame discard_hypothesis e investigue outra superfície.`

// runAutonomousReasoningLoop executes a genuine multi-turn ReAct hypothesis-driven audit loop using the configured LLM.
func (e *Engine) runAutonomousReasoningLoop(ctx context.Context, sess graph.AuditSession, repoDir string, client *llm.Client) {
	_, _ = e.postChat(sess.ID, "user", "user", "text", "", sess.Objective, map[string]any{"target_path": repoDir, "mode": "autonomous_react"})
	_, _ = e.postChat(sess.ID, "assistant", "planner", "plan",
		fmt.Sprintf("Modo Raciocínio Autônomo (ReAct) — %s / %s", sess.LLMProvider, sess.LLMModel),
		fmt.Sprintf("Alvo: `%s`\nO Planner vai decidir dinamicamente quais arquivos ler, quais símbolos rastrear entre contratos, quais hipóteses formular, provar no Foundry (com auto-correção) ou descartar (até %d turnos).", repoDir, sess.MaxTurns),
		nil,
	)

	rootID := uuid.NewString()
	_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
		ID:          rootID,
		AuditID:     sess.ID,
		Worker:      "planner",
		Kind:        "intent",
		Title:       "Investigação Autônoma ReAct (" + sess.LLMModel + ")",
		Description: sess.Objective,
		Status:      "running",
		Severity:    "info",
		Category:    "logic",
		Confidence:  1.0,
	})

	// Initial Recon to populate Protocol Asset Graph so the Planner starts with structural awareness
	files, err := evm.LoadSolidityFiles(repoDir)
	if err != nil || len(files) == 0 {
		msg := "Nenhum arquivo .sol encontrado em: " + repoDir
		if err != nil {
			msg = err.Error()
		}
		sess.Status = graph.AuditFailed
		sess.Summary = msg
		_ = e.store.UpdateAudit(sess)
		_, _ = e.postChat(sess.ID, "assistant", "recon", "tool_card", "Erro de Recon", msg, nil)
		return
	}
	contracts, assetNodes, assetEdges := evm.BuildProtocolGraph(sess.ID, files)
	for _, n := range assetNodes {
		_ = e.store.UpsertAssetNode(n)
	}
	for _, ed := range assetEdges {
		_ = e.store.UpsertAssetEdge(ed)
	}

	var initCtx strings.Builder
	initCtx.WriteString(fmt.Sprintf("Objetivo da auditoria: %s\nDiretório alvo: %s\n\nMapa inicial (Protocol Asset Graph):\n", sess.Objective, repoDir))
	for _, c := range contracts {
		initCtx.WriteString(fmt.Sprintf("- %s %s em %s:%d (funções=%d, roles=%v, oracles=%v)\n", c.Kind, c.Name, c.FilePath, c.Line, len(c.Functions), c.Roles, c.Oracles))
	}
	initCtx.WriteString("\nComece raciocinando sobre o alvo e escolha sua primeira ferramenta.")

	client = client.WithConversation()
	history := []llm.Message{
		{Role: "system", Content: reactSystemPrompt},
		{Role: "user", Content: initCtx.String()},
	}

	confirmedCount := 0
	discardedCount := 0
	foundryTestsRun := 0
	finalSummary := ""
	approvedSandbox := !sess.RequireApproval

	for turn := 1; turn <= sess.MaxTurns; turn++ {
		resp, err := client.ChatHistory(ctx, history)
		if err != nil {
			sess.TokensUsed += resp.TokensUsed
			_, _ = e.postChat(sess.ID, "system", "planner", "tool_card", "Erro no LLM (Turno "+fmt.Sprint(turn)+")", err.Error(), nil)
			sess.Status = graph.AuditFailed
			sess.Summary = "Erro de comunicação com LLM no turno " + fmt.Sprint(turn) + ": " + err.Error()
			_ = e.store.UpdateAudit(sess)
			return
		}

		if !e.advanceTurn(&sess, resp.TokensUsed) {
			break
		}

		step, parseErr := parsePlannerStep(resp.Content)
		if parseErr != nil {
			// Self-correction prompt when LLM outputs malformed JSON
			history = append(history,
				llm.Message{Role: "assistant", Content: resp.Content},
				llm.Message{Role: "user", Content: "ERRO DE FORMATO: responda APENAS com um objeto JSON válido contendo thought, action e args."},
			)
			continue
		}

		history = append(history, llm.Message{Role: "assistant", Content: resp.Content})

		// Post the Planner's live reasoning step into Auto-Chat
		if strings.TrimSpace(step.Thought) != "" {
			_, _ = e.postChat(sess.ID, "assistant", "planner", "text",
				fmt.Sprintf("Turno %d/%d — Raciocínio → `%s`", turn, sess.MaxTurns, step.Action),
				step.Thought,
				map[string]any{"turn": turn, "action": step.Action},
			)
		}

		// Execute chosen tool
		var observation string
		switch strings.ToLower(strings.TrimSpace(step.Action)) {
		case "list_files":
			observation = e.toolListFiles(files, contracts)
			_, _ = e.postChat(sess.ID, "tool", "recon", "tool_card", "Tool: list_files", observation, nil)

		case "read_code":
			fileArg := strArg(step.Args, "file")
			startLine := intArg(step.Args, "start_line", 1)
			endLine := intArg(step.Args, "end_line", startLine+120)
			observation = e.toolReadCode(repoDir, fileArg, startLine, endLine)
			_, _ = e.postChat(sess.ID, "tool", "recon", "tool_card", fmt.Sprintf("Tool: read_code(%s:%d-%d)", fileArg, startLine, endLine), truncateText(observation, 900), nil)

		case "search_symbol":
			sym := strArg(step.Args, "symbol")
			observation = e.toolSearchSymbol(files, sym)
			_, _ = e.postChat(sess.ID, "tool", "recon", "tool_card", fmt.Sprintf("Tool: search_symbol(%s)", sym), truncateText(observation, 1000), nil)

		case "run_slither":
			sFindings, sRep := evm.RunSlither(ctx, repoDir, e.cfg.SlitherBin, e.cfg.FoundryBinDir)
			var sb strings.Builder
			sb.WriteString(sRep.Summary + "\n")
			for _, f := range sFindings {
				sb.WriteString(fmt.Sprintf("- [%s] %s (%s:%d): %s\n", f.Severity, f.Title, f.FilePath, f.Line, truncateText(f.Description, 180)))
			}
			observation = sb.String()
			_, _ = e.postChat(sess.ID, "tool", "static", "tool_card", fmt.Sprintf("Tool: run_slither (%d achados)", len(sFindings)), truncateText(observation, 1200), nil)

		case "propose_hypothesis":
			hID := uuid.NewString()
			title := strArg(step.Args, "title")
			cat := strArg(step.Args, "category")
			if cat == "" {
				cat = "logic"
			}
			sev := strArg(step.Args, "severity")
			if sev == "" {
				sev = "medium"
			}
			reasoning := strArg(step.Args, "reasoning")
			_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
				ID:          hID,
				AuditID:     sess.ID,
				ParentID:    rootID,
				Worker:      "planner",
				Kind:        "hypothesis",
				Title:       title,
				Description: reasoning,
				Status:      "running",
				Severity:    sev,
				Category:    cat,
				Confidence:  0.65,
			})
			_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: rootID, ToID: hID, Relation: "decomposes"})
			observation = fmt.Sprintf("Hipótese registrada no Exploration Graph com hypothesis_id=%s. Agora escreva um teste Foundry com test_hypothesis_foundry para prová-la ou refutá-la.", hID)
			_, _ = e.postChat(sess.ID, "tool", "economic", "tool_card", "Hipótese Formulada: "+title, reasoning+"\n\n`hypothesis_id: "+hID+"`", nil)

		case "test_hypothesis_foundry":
			// Human-in-the-loop gate before first Foundry execution if enabled
			if !approvedSandbox {
				ch := make(chan bool, 1)
				e.mu.Lock()
				e.approvals[sess.ID] = ch
				e.mu.Unlock()
				sess.Status = graph.AuditWaitingApproval
				_ = e.store.UpdateAudit(sess)
				_, _ = e.postChat(sess.ID, "system", "planner", "approval", "Aprovação Humana Necessária (Foundry Sandbox)",
					"O Planner deseja compilar e executar um teste de hipótese Solidity em sandbox Foundry offline.", nil)
				select {
				case allowed := <-ch:
					if !allowed {
						sess.Status = graph.AuditCompleted
						sess.Summary = "Sessão encerrada pelo operador no gate de aprovação."
						_ = e.store.UpdateAudit(sess)
						return
					}
					approvedSandbox = true
					sess.Status = graph.AuditRunning
					_ = e.store.UpdateAudit(sess)
				case <-time.After(30 * time.Minute):
					sess.Status = graph.AuditFailed
					sess.Summary = "Timeout aguardando aprovação."
					_ = e.store.UpdateAudit(sess)
					return
				}
			}

			foundryTestsRun++
			hID := strArg(step.Args, "hypothesis_id")
			testName := sanitizeTestName(strArg(step.Args, "test_name"))
			solCode := strArg(step.Args, "solidity_code")
			passed, compiled, durationMs, traceOut := e.toolRunCustomFoundryTest(ctx, repoDir, testName, solCode)

			tNodeID := uuid.NewString()
			parent := rootID
			if hID != "" {
				parent = hID
			}
			_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
				ID:          tNodeID,
				AuditID:     sess.ID,
				ParentID:    parent,
				Worker:      "logic",
				Kind:        "invariant_run",
				Title:       fmt.Sprintf("Foundry Proof [%s] (compiled=%v, passed=%v)", testName, compiled, passed),
				Description: fmt.Sprintf("Teste gerado dinamicamente pelo Planner executado em %dms.", durationMs),
				Status:      "confirmed",
				Severity:    "info",
				Category:    "invariant",
				Confidence:  0.95,
				Evidence: map[string]any{
					"compiled":      compiled,
					"passed":        passed,
					"duration_ms":   durationMs,
					"solidity_code": solCode,
					"output":        traceOut,
				},
			})
			_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: parent, ToID: tNodeID, Relation: "verifies"})

			observation = fmt.Sprintf("Foundry result (compiled=%v, passed=%v, %dms):\n%s", compiled, passed, durationMs, traceOut)
			_, _ = e.postChat(sess.ID, "tool", "logic", "tool_card",
				fmt.Sprintf("Tool: test_hypothesis_foundry(%s) → compiled=%v passed=%v", testName, compiled, passed),
				"```text\n"+truncateText(traceOut, 1800)+"\n```", nil)

		case "confirm_finding":
			confirmedCount++
			hID := strArg(step.Args, "hypothesis_id")
			fID := uuid.NewString()
			parent := rootID
			if hID != "" {
				parent = hID
			}
			title := strArg(step.Args, "title")
			sev := strings.ToLower(strArg(step.Args, "severity"))
			if sev == "" {
				sev = "high"
			}
			cat := strArg(step.Args, "category")
			if cat == "" {
				cat = "economic"
			}
			desc := strArg(step.Args, "description")
			impact := strArg(step.Args, "impact")
			rem := strArg(step.Args, "remediation")
			file := strArg(step.Args, "file")
			line := intArg(step.Args, "line", 0)
			fn := strArg(step.Args, "function")

			_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
				ID:          fID,
				AuditID:     sess.ID,
				ParentID:    parent,
				Worker:      workerForCategory(cat),
				Kind:        "finding",
				Title:       title,
				Description: desc,
				Status:      "confirmed",
				Severity:    sev,
				Category:    cat,
				Confidence:  0.94,
				Remediation: rem,
				Evidence: map[string]any{
					"rule_id":  "REACT-PROVEN",
					"file":     file,
					"line":     line,
					"function": fn,
					"impact":   impact,
				},
			})
			_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: parent, ToID: fID, Relation: "supports"})
			observation = fmt.Sprintf("Achado confirmado e persistido no Exploration Graph (finding_id=%s). Continue investigando outras camadas ou chame finish.", fID)
			_, _ = e.postChat(sess.ID, "tool", "economic", "finding_card",
				fmt.Sprintf("[%s] %s", strings.ToUpper(sev), title),
				fmt.Sprintf("**Local:** `%s:%d` (`%s`)\n\n%s\n\n**Impacto:** %s\n\n**Remediação:** %s", file, line, fn, desc, impact, rem), nil)

		case "discard_hypothesis":
			discardedCount++
			hID := strArg(step.Args, "hypothesis_id")
			reason := strArg(step.Args, "reason")
			dID := uuid.NewString()
			parent := rootID
			if hID != "" {
				parent = hID
			}
			_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
				ID:          dID,
				AuditID:     sess.ID,
				ParentID:    parent,
				Worker:      "planner",
				Kind:        "discarded",
				Title:       "Hipótese Refutada",
				Description: reason,
				Status:      "discarded",
				Severity:    "info",
				Category:    "logic",
				Confidence:  1.0,
			})
			_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: parent, ToID: dID, Relation: "refutes"})
			observation = "Hipótese marcada como descartada no Exploration Graph. Pivote para a próxima superfície lógica/econômica."
			_, _ = e.postChat(sess.ID, "tool", "planner", "tool_card", "Hipótese Descartada (Falso Positivo Evitado)", reason, nil)

		case "query_onchain_storage":
			addr := strArg(step.Args, "address")
			slot := strArg(step.Args, "slot")
			rpcURL := strArg(step.Args, "rpc_url")
			if rpcURL == "" {
				rpcURL = e.cfg.DefaultRPCURL
			}
			rpc := evm.NewRPCClient(rpcURL)
			val, err := rpc.GetStorageAt(ctx, addr, slot)
			if err != nil {
				observation = "Erro RPC eth_getStorageAt: " + err.Error()
			} else {
				observation = fmt.Sprintf("Storage[%s][%s] = %s", addr, slot, val)
			}
			_, _ = e.postChat(sess.ID, "tool", "recon", "tool_card", "Tool: query_onchain_storage", observation, nil)

		case "finish":
			finalSummary = strArg(step.Args, "summary")
			goto done

		default:
			observation = fmt.Sprintf("Ação desconhecida '%s'. Use uma das ferramentas listadas.", step.Action)
		}

		history = append(history, llm.Message{Role: "user", Content: observationForHistory(repoDir, observation)})
	}

done:
	if finalSummary == "" {
		finalSummary = fmt.Sprintf("Investigação autônoma ReAct encerrada após %d turno(s): %d achados confirmados, %d hipóteses descartadas, %d execuções Foundry.",
			sess.CurrentTurn, confirmedCount, discardedCount, foundryTestsRun)
	}
	sess.Status = graph.AuditCompleted
	sess.Summary = finalSummary
	_ = e.store.UpdateAudit(sess)

	_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
		ID:          rootID,
		AuditID:     sess.ID,
		Worker:      "planner",
		Kind:        "intent",
		Title:       "Investigação Autônoma ReAct (" + sess.LLMModel + ")",
		Description: finalSummary,
		Status:      "confirmed",
		Severity:    "info",
		Category:    "logic",
		Confidence:  1.0,
		Evidence: map[string]any{
			"confirmed_findings":   confirmedCount,
			"discarded_hypotheses": discardedCount,
			"foundry_proofs":       foundryTestsRun,
		},
	})

	_, _ = e.postChat(sess.ID, "assistant", "remediation", "summary",
		fmt.Sprintf("Investigação Autônoma Concluída (%d achados confirmados, %d descartados)", confirmedCount, discardedCount),
		finalSummary, nil)
}

func (e *Engine) toolListFiles(files []evm.SourceFile, contracts []evm.ContractInfo) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Arquivos Solidity (%d):\n", len(files)))
	for _, f := range files {
		sb.WriteString(fmt.Sprintf("- %s (%d linhas)\n", f.RelPath, len(f.Lines)))
	}
	sb.WriteString("\nContratos:\n")
	for _, c := range contracts {
		sb.WriteString(fmt.Sprintf("- %s %s (%s:%d)\n", c.Kind, c.Name, c.FilePath, c.Line))
	}
	return sb.String()
}

func (e *Engine) toolReadCode(repoDir, relFile string, startLine, endLine int) string {
	text, err := readCodeResult(repoDir, relFile, startLine, endLine)
	if err != nil {
		return "Erro ao ler arquivo: " + err.Error()
	}
	return text
}

func (e *Engine) toolReadCodeOutcome(step plannerStep, repoDir, file string, start, end int) string {
	text, err := readCodeResult(repoDir, file, start, end)
	if err != nil {
		step.outcome("failed", "source_read_failed", "Correct the path or line range; source was not read.")
		return "Erro ao ler arquivo: " + err.Error()
	}
	step.outcome("succeeded", "source_read", "Use source as context; reading code is not proof of safety.")
	return text
}

func readCodeResult(repoDir, relFile string, startLine, endLine int) (string, error) {
	clean := filepath.Clean(relFile)
	if strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
		return "", fmt.Errorf("caminho inválido fora do repositório alvo")
	}
	root, err := os.OpenRoot(repoDir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	data, err := root.ReadFile(clean)
	if err != nil {
		return "", err
	}
	lines := strings.Split(string(data), "\n")
	if startLine < 1 {
		startLine = 1
	}
	if endLine <= 0 || endLine > len(lines) {
		endLine = len(lines)
	}
	if endLine < startLine {
		return "", fmt.Errorf("intervalo de linhas inválido")
	}
	if endLine-startLine > 350 {
		endLine = startLine + 350
	}
	if startLine > len(lines) {
		return "", fmt.Errorf("arquivo possui apenas %d linhas", len(lines))
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("// %s (linhas %d-%d de %d)\n", relFile, startLine, endLine, len(lines)))
	for i := startLine; i <= endLine; i++ {
		sb.WriteString(fmt.Sprintf("%4d | %s\n", i, lines[i-1]))
	}
	return sb.String(), nil
}

// toolReadFunction jumps directly to a named Solidity function and returns its full body with line numbers.
func (e *Engine) toolReadFunction(repoDir, relFile, funcName string) string {
	text, err := readFunctionResult(repoDir, relFile, funcName)
	if err != nil {
		return "Erro ao ler arquivo: " + err.Error()
	}
	return text
}

// Function lookup remains lexical; successful retrieval does not validate Solidity semantics.
func (e *Engine) toolReadFunctionOutcome(step plannerStep, repoDir, file, name string, hierarchy *evm.ContractHierarchy) string {
	name = strings.TrimSpace(name)
	if name == "" {
		step.outcome("rejected", "empty_function", "Provide a function name.")
		return "Erro: nome da função vazio."
	}
	body, err := readFunctionResult(repoDir, file, name)
	if err != nil && hierarchy != nil {
		resolved, _, inherited, _ := hierarchy.ResolveFunctionLocation(file, name)
		if resolved != "" && resolved != file {
			body, err = readFunctionResult(repoDir, resolved, name)
			if err == nil {
				body = "// Herança: " + inherited + "\n" + body
			}
		}
	}
	if err != nil {
		step.outcome("failed", "function_read_failed", "Check the file and function name; no source excerpt was obtained.")
		return "Erro ao ler função: " + err.Error()
	}
	step.outcome("succeeded", "function_read", "Lexical source excerpt only; compiler evidence is needed for semantic conclusions.")
	return body
}

func readFunctionResult(repoDir, relFile, funcName string) (string, error) {
	root, err := os.OpenRoot(repoDir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	data, err := root.ReadFile(filepath.Clean(relFile))
	if err != nil {
		return "", err
	}

	lines := strings.Split(string(data), "\n")
	cleanFn := strings.TrimSuffix(strings.TrimSpace(funcName), "()")
	needle := "function " + cleanFn
	isSpecial := cleanFn == "receive" || cleanFn == "fallback" || cleanFn == "constructor"
	startIdx := -1
	for i, l := range lines {
		trimmed := strings.TrimSpace(l)
		if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "*") {
			continue
		}
		if isSpecial {
			if strings.HasPrefix(trimmed, cleanFn+"(") || strings.HasPrefix(trimmed, cleanFn+" (") {
				startIdx = i
				break
			}
		}
		if strings.Contains(l, needle+"(") || strings.Contains(l, needle+" ") {
			startIdx = i
			break
		}
	}
	// Fallback: also allow reading Solidity modifiers by name
	if startIdx == -1 && !isSpecial {
		modNeedle := "modifier " + cleanFn
		for i, l := range lines {
			if strings.Contains(l, modNeedle+"(") || strings.Contains(l, modNeedle+" ") || strings.Contains(l, modNeedle+"{") {
				startIdx = i
				break
			}
		}
	}
	if startIdx == -1 {
		return "", fmt.Errorf("Função '%s' não encontrada em %s.", funcName, relFile)
	}
	// Walk braces to capture the full function body
	depth := 0
	opened := false
	endIdx := startIdx
	for i := startIdx; i < len(lines) && i < startIdx+280; i++ {
		endIdx = i
		for _, ch := range lines[i] {
			if ch == '{' {
				depth++
				opened = true
			} else if ch == '}' {
				depth--
			}
		}
		if opened && depth <= 0 {
			break
		}
	}
	// Include up to 8 lines of NatSpec comments above the function
	ctxStart := startIdx - 8
	if ctxStart < 0 {
		ctxStart = 0
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("// %s :: %s (linhas %d-%d)\n", relFile, funcName, ctxStart+1, endIdx+1))
	for i := ctxStart; i <= endIdx; i++ {
		sb.WriteString(fmt.Sprintf("%4d | %s\n", i+1, lines[i]))
	}
	return sb.String(), nil
}

// toolReadFunctionWithHierarchy reads a function directly from relFile, or automatically walks the Solidity
// inheritance tree (ancestors) when inherited, and lists sibling contracts implementing the same function.
func (e *Engine) toolReadFunctionWithHierarchy(repoDir, relFile, funcName string, hierarchy *evm.ContractHierarchy) string {
	funcName = strings.TrimSpace(funcName)
	if funcName == "" {
		return "Erro: nome da função vazio (passe {\"file\": \"...\", \"function\": \"nomeDaFuncao\"})."
	}
	direct := e.toolReadFunction(repoDir, relFile, funcName)
	if hierarchy == nil {
		return direct
	}

	resolvedFile, _, inheritedFrom, peers := hierarchy.ResolveFunctionLocation(relFile, funcName)
	out := direct
	if strings.HasPrefix(direct, "Função '") || strings.HasPrefix(direct, "Erro ao ler arquivo:") {
		if resolvedFile != "" {
			inheritedBody := e.toolReadFunction(repoDir, resolvedFile, funcName)
			if inheritedFrom != "" {
				out = fmt.Sprintf("// [HERANÇA RESOLVIDA AUTOMATICAMENTE] %s\n%s", inheritedFrom, inheritedBody)
			} else {
				out = inheritedBody
			}
		} else if len(peers) > 0 {
			var locs []string
			for i, p := range peers {
				if i >= 8 {
					break
				}
				locs = append(locs, fmt.Sprintf("%s.%s (%s:%d)", p.Contract, funcName, p.FilePath, p.Line))
			}
			out = fmt.Sprintf("Função '%s' não está em %s nem em seus ancestrais diretos. Definições encontradas em outros contratos:\n- %s", funcName, relFile, strings.Join(locs, "\n- "))
		}
	}

	if len(peers) > 0 && !strings.HasPrefix(out, "Função '") {
		var pList []string
		for i, p := range peers {
			if i >= 6 {
				break
			}
			pList = append(pList, fmt.Sprintf("%s (%s:%d)", p.Contract, p.FilePath, p.Line))
		}
		out += fmt.Sprintf("\n// [CONTRATOS IRMÃOS/OUTROS COM '%s' — verifique se compartilham o mesmo bug!]: %s\n", funcName, strings.Join(pList, ", "))
	}
	return out
}

// toolResolveExternalDependency helps the Planner resolve external interfaces/contracts (like ISwapManager)
// by inspecting imports, detecting the repository's GitHub organization from .git/config, and listing sibling repos.
func (e *Engine) toolResolveExternalDependency(ctx context.Context, repoDir, symbol string) string {
	symbol = strings.TrimSpace(symbol)
	if symbol == "" {
		return "Erro: passe 'symbol' (ex: SwapManager ou ISwapManager)."
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("RESOLUÇÃO DE DEPENDÊNCIA EXTERNA PARA '%s':\n", symbol))

	files, _ := evm.LoadSolidityFiles(repoDir)
	var importHits []string
	for _, f := range files {
		for idx, line := range f.Lines {
			if strings.Contains(line, symbol) && (strings.Contains(line, "import ") || strings.Contains(line, "interface ") || strings.Contains(line, "contract ")) {
				importHits = append(importHits, fmt.Sprintf("  - %s:%d: %s", f.RelPath, idx+1, strings.TrimSpace(line)))
				if len(importHits) >= 12 {
					break
				}
			}
		}
		if len(importHits) >= 12 {
			break
		}
	}
	if len(importHits) > 0 {
		sb.WriteString("Referências/Interfaces no workspace local:\n" + strings.Join(importHits, "\n") + "\n")
	}

	// Detect GitHub org from .git/config to discover sibling protocol repositories automatically
	gitCfgPath := filepath.Join(repoDir, ".git", "config")
	if b, err := os.ReadFile(gitCfgPath); err == nil {
		txt := string(b)
		if idx := strings.Index(txt, "github.com/"); idx >= 0 {
			rest := txt[idx+len("github.com/"):]
			parts := strings.SplitN(rest, "/", 2)
			if len(parts) >= 1 {
				org := strings.TrimSpace(parts[0])
				if org != "" {
					sb.WriteString(fmt.Sprintf("\nOrganização GitHub detectada via .git/config: '%s'\n", org))
					sb.WriteString(e.toolListGitHubOrgRepos(ctx, org))
					sb.WriteString("\nDica: use 'git_clone_repo' no repositório irmão relevante (ex: commons/swapper/periphery) OU use 'inspect_onchain_contract' + 'test_on_anvil_fork' no endereço deployado na Mainnet.\n")
					return sb.String()
				}
			}
		}
	}
	sb.WriteString("\nDica: use 'search_github' ou 'list_github_org_repos' para localizar o repositório do contrato externo, ou 'inspect_onchain_contract' / 'test_on_anvil_fork' contra o contrato deployado on-chain.\n")
	return sb.String()
}

func (e *Engine) toolSearchSymbol(files []evm.SourceFile, symbol string) string {
	if strings.TrimSpace(symbol) == "" {
		return "Erro: symbol vazio."
	}
	var matches []string
	for _, f := range files {
		for idx, line := range f.Lines {
			if strings.Contains(line, symbol) {
				matches = append(matches, fmt.Sprintf("%s:%d: %s", f.RelPath, idx+1, strings.TrimSpace(line)))
				if len(matches) >= 40 {
					break
				}
			}
		}
	}
	if len(matches) == 0 {
		return fmt.Sprintf("Nenhuma ocorrência encontrada para '%s'.", symbol)
	}
	return strings.Join(matches, "\n")
}

func (e *Engine) toolRunCustomFoundryTest(ctx context.Context, repoDir, testName, solidityCode string) (passed bool, compiled bool, durationMs int64, output string) {
	res := evm.RunAdversarialSandbox(ctx, evm.SandboxExecOptions{
		RepoDir:       repoDir,
		FoundryBinDir: e.cfg.FoundryBinDir,
		TestName:      testName,
		SolidityCode:  solidityCode,
		Mode:          "unit",
	})
	return res.Passed, res.Compiled, res.DurationMs, res.Output
}

func copyDirSandbox(src, dst string) error {
	skip := map[string]bool{".git": true, "out": true, "cache": true, "node_modules": true}
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil || rel == "." {
			return err
		}
		if d.IsDir() && skip[d.Name()] {
			return filepath.SkipDir
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0644)
	})
}

func parsePlannerStepsFromResponse(resp llm.Response) ([]plannerStep, error) {
	if len(resp.ToolCalls) > 0 {
		if len(resp.ToolCalls) > 4 {
			return nil, fmt.Errorf("maximum 4 tool calls per batch; none executed")
		}
		seen := map[string]bool{}
		var steps []plannerStep
		for idx, tc := range resp.ToolCalls {
			if len(steps) >= 4 {
				break
			}
			if tc.ID != "" && seen[tc.ID] {
				return nil, fmt.Errorf("duplicate tool call ID")
			}
			seen[tc.ID] = true
			name := strings.TrimSpace(tc.Name)
			if name == "" {
				return nil, fmt.Errorf("native tool name missing; none executed")
			}
			args := tc.Arguments
			if strings.TrimSpace(tc.RawArgs) != "" {
				if err := json.Unmarshal([]byte(tc.RawArgs), &args); err != nil || args == nil {
					return nil, fmt.Errorf("ferramenta %s: argumentos devem ser um objeto JSON válido; não executar com argumentos vazios", name)
				}
			}
			if err := llm.ValidateToolArguments(name, args); err != nil {
				return nil, err
			}
			if args == nil {
				args = map[string]any{}
			}
			thought := ""
			if idx == 0 {
				thought = strings.TrimSpace(resp.Content)
				if thought == "" {
					thought = strings.TrimSpace(resp.Reasoning)
				}
				if tArg, ok := args["thought"].(string); ok && strings.TrimSpace(tArg) != "" && thought == "" {
					thought = strings.TrimSpace(tArg)
				}
			}
			steps = append(steps, plannerStep{
				CallID:  tc.ID,
				Thought: thought,
				Action:  name,
				Args:    args,
			})
		}
		if len(steps) > 0 {
			return steps, nil
		}
	}
	step, err := parsePlannerStep(resp.Content)
	if err != nil {
		return nil, err
	}
	if len(step.Batch) > 0 {
		var out []plannerStep
		if strings.TrimSpace(step.Action) != "" {
			out = append(out, plannerStep{Thought: step.Thought, Action: step.Action, Args: step.Args})
		}
		for i, sub := range step.Batch {
			if len(out) >= 4 {
				break
			}
			if strings.TrimSpace(sub.Action) == "" {
				continue
			}
			if i == 0 && len(out) == 0 && strings.TrimSpace(sub.Thought) == "" {
				sub.Thought = step.Thought
			}
			out = append(out, sub)
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	return []plannerStep{step}, nil
}

func parsePlannerStepFromResponse(resp llm.Response) (plannerStep, error) {
	steps, err := parsePlannerStepsFromResponse(resp)
	if err != nil || len(steps) == 0 {
		return plannerStep{}, err
	}
	return steps[0], nil
}

func parsePlannerStep(raw string) (plannerStep, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = strings.TrimSpace(s)

	// Extract first JSON object if surrounded by prose
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start >= 0 && end > start {
		s = s[start : end+1]
	}

	var step plannerStep
	if err := json.Unmarshal([]byte(s), &step); err != nil {
		return step, err
	}
	if strings.TrimSpace(step.Action) == "" && len(step.Batch) > 0 {
		step.Action = step.Batch[0].Action
		step.Args = step.Batch[0].Args
		step.Batch = step.Batch[1:]
	}
	if strings.TrimSpace(step.Action) == "" {
		return step, fmt.Errorf("missing action")
	}
	return step, nil
}

func strArg(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key]; ok {
		return strings.TrimSpace(fmt.Sprintf("%v", v))
	}
	return ""
}

func intArg(m map[string]any, key string, def int) int {
	if m == nil {
		return def
	}
	if v, ok := m[key]; ok {
		switch n := v.(type) {
		case float64:
			return int(n)
		case int:
			return n
		}
	}
	return def
}

func sanitizeTestName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "HypothesisCheck"
	}
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "HypothesisCheck"
	}
	return b.String()
}
