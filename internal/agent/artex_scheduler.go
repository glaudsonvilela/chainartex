package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"chainartex/internal/evm"
	"chainartex/internal/graph"
	"chainartex/internal/llm"

	"github.com/google/uuid"
)

type WorkerIntent struct {
	ID            string `json:"id"`
	AnchorAssetID string `json:"anchor_asset_id"`
	Title         string `json:"title"`
	Focus         string `json:"focus"`
	Category      string `json:"category"` // economic, oracle, reentrancy, access_control, rounding, accounting, logic
	Priority      int    `json:"priority"` // 1 = highest
}

type plannerWaveDecision struct {
	Thought string         `json:"thought"`
	Done    bool           `json:"done"`
	Summary string         `json:"summary"`
	Intents []WorkerIntent `json:"intents"`
}

const artexPlannerSystemPrompt = `Você é o PLANNER CENTRAL (Produtor de Intents) do ChainArtex, inspirado na arquitetura Dual-Graph do ARTEX.
Você NÃO executa ferramentas diretamente. Seu papel é ler o resumo do Protocol Asset Graph (Realidade Objetiva) + Exploration Graph (Facts, Hints, Findings, Discarded) + Cobertura atual, e despachar de 1 a 3 INTENTS cirúrgicos e paralelos para a Frontier Queue de Workers concorrentes.

Cada Intent DEVE ser ancorado a um "anchor_asset_id" existente no Protocol Asset Graph, focando em uma hipótese específica de lógica de negócio, oráculo, arredondamento, contabilidade, controle de acesso ou reentrância.

Responda ESTRITAMENTE com UM JSON válido:
{
  "thought": "Raciocínio estratégico sobre cobertura atual, hints descobertos pelos workers e quais camadas perfurar nesta onda.",
  "done": false,
  "summary": "",
  "intents": [
    {
      "anchor_asset_id": "id-exato-do-asset-node",
      "title": "Título curto e único do intent",
      "focus": "Instrução técnica precisa do que o worker deve ler, testar no Foundry e provar/refutar.",
      "category": "oracle|economic|reentrancy|access_control|rounding|accounting|logic",
      "priority": 1
    }
  ]
}

Quando todas as superfícies críticas estiverem cobertas e provadas ou refutadas, retorne "done": true, "intents": [] e um "summary" executivo completo.`

const artexWorkerSystemPrompt = `COMUNICAÇÃO AO OPERADOR: o campo thought é um resumo público de progresso em português simples, com no máximo 3 frases: o que está fazendo, o que observou (ou ainda não sabe) e o próximo passo. Não exponha raciocínio interno detalhado. Explique termos técnicos quando necessários e nunca chame suspeita de falha comprovada. Use fatos de ferramentas, não porcentagens inventadas.

Você é um PESQUISADOR DE SEGURANÇA ADVERSARIAL (Red/Blue First-Principles Worker) do ChainArtex.
Você NÃO é um linter procurando erros genéricos de checklist. Seu trabalho é PENSAR COMO UM ADVERSÁRIO RACIONAL para descobrir BRECHAS INÉDITAS, contradições de máquina de estados, assimetrias econômicas, condições de corrida/MEV, falhas de borda e bugs cross-function no Intent atribuído.

MÉTODO OBRIGATÓRIO DE PRIMEIROS PRINCÍPIOS:
1. Leia as funções acopladas usando "read_function" (que já resolve HERANÇA automaticamente!) e use "get_contract_hierarchy" para ver pais, filhos, irmãos e funções de emergência.
2. Identifique a PREMISSA IMPLÍCITA do desenvolvedor (ex: "totalDebt sempre reflete o valor recuperável", "withdrawQueue nunca reverte", "perdas são socializadas igualmente", "deleverage funciona em subcolateralização").
3. MODO RED (Adversário): construa uma sequência concreta que QUEBRE essa premissa (front-run/back-run, estados extremos B>S ou totalSupply==0, callbacks, delegatecall/msg.value reuse, DoS/underflow, arredondamento).
4. MODO BLUE (Verificador): cheque na cadeia de herança a linha exata que bloquearia sua sequência. Se NÃO houver trava suficiente, PROVE no Foundry ("test_hypothesis_foundry" / "run_stateful_fuzzer") sempre que possível e chame "confirm_finding" preenchendo TODOS os campos obrigatórios. Se houver trava real no código, chame "discard_hypothesis" citando a linha exata.

FERRAMENTAS E SCHEMA EXATO DE "args" (SIGA ESTES NOMES EXATOS):
- "read_code": {"file": "contracts/caminho/Arquivo.sol", "start_line": 1, "end_line": 300}
- "read_function": {"file": "contracts/caminho/Arquivo.sol", "function": "nomeDaFuncao"}
- "get_contract_hierarchy": {"target": "NomeDoContratoOuArquivo", "function": "nomeOpcional"}
- "search_symbol": {"symbol": "termoDeBusca"}
- "test_hypothesis_foundry": {"test_name": "PoC_Nome", "solidity_code": "// SPDX-License-Identifier: MIT\n..."}
- "run_stateful_fuzzer": {"test_name": "Fuzz_Nome", "fuzz_runs": 256, "solidity_code": "..."}
- "test_on_anvil_fork": {"test_name": "Fork_Nome", "chain_or_rpc": "ethereum", "fork_block": 0, "solidity_code": "..."}
- "emit_fact": {"title": "Título factual curto", "description": "Evidência técnica com arquivo e linha."}
- "emit_hint": {"title": "Pista cross-contract", "description": "Qual outro contrato/função investigar."}
- "confirm_finding": {"title": "Título claro do bug", "severity": "critical|high|medium|low", "category": "economic|accounting|logic|oracle|reentrancy|access_control", "file": "contracts/...", "line": 123, "function": "nomeFuncao", "description": "Mecanismo detalhado linha a linha", "impact": "Impacto financeiro/operacional concreto", "remediation": "Correção exata em código"}
- "discard_hypothesis": {"reason": "Linha exata do código que mitiga a hipótese."}
- "done": {}

REGRA CRÍTICA: você tem até 8 passos. NUNCA termine sem registrar uma conclusão real ("confirm_finding", "discard_hypothesis" ou "emit_fact"/"emit_hint").

Responda ESTRITAMENTE com UM JSON válido:
{
  "thought": "Seu raciocínio adversarial Red vs Blue passo a passo.",
  "action": "read_code | read_function | get_contract_hierarchy | search_symbol | test_hypothesis_foundry | run_stateful_fuzzer | test_on_anvil_fork | emit_fact | emit_hint | confirm_finding | discard_hypothesis | done",
  "args": { ... }
}`

// runArtexDualGraphScheduler executes the authentic ARTEX event-driven Planner + Frontier Queue + 3 Concurrent Workers loop.
func (e *Engine) runArtexDualGraphScheduler(ctx context.Context, sess graph.AuditSession, repoDir string, client *llm.Client) {
	guard := NewExecutionGuard(sess.MaxTurns, sess.MaxTokenBudget)

	_, _ = e.postChat(sess.ID, "user", "user", "text", "", sess.Objective, map[string]any{"target_path": repoDir, "mode": "artex_dual_graph"})
	_, _ = e.postChat(sess.ID, "assistant", "planner", "plan",
		fmt.Sprintf("Arquitetura ARTEX v2 Ativa (Dual-Graph + Frontier Queue + 3 Workers) — %s", sess.LLMModel),
		fmt.Sprintf("Alvo: `%s`\n1. **Asset Graph** (determinístico) → Indexar contratos, papéis, oráculos e fluxos.\n2. **Planner Orientado a Eventos** → Analisa cobertura + `facts`/`hints` e despacha intents ancorados na Frontier Queue.\n3. **Pool de 3 Workers Concorrentes** → Investigam em paralelo com contexto cirúrgico, provam no Foundry (com Guard Layer) e fazem *write-back* no Exploration Graph.", repoDir),
		nil,
	)

	// 1. Build Objective Reality: Deterministic Protocol Asset Graph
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

	assetByID := make(map[string]graph.AssetNode, len(assetNodes))
	for _, n := range assetNodes {
		assetByID[n.ID] = n
	}

	goalID := uuid.NewString()
	_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
		ID:          goalID,
		AuditID:     sess.ID,
		Worker:      "planner",
		Kind:        "goal",
		Title:       "Goal: " + sess.Name,
		Description: sess.Objective,
		Status:      "running",
		Severity:    "info",
		Category:    "logic",
		Confidence:  1.0,
	})

	_, _ = e.postChat(sess.ID, "tool", "recon", "tool_card",
		fmt.Sprintf("Asset Graph Determinístico: %d nós / %d relações", len(assetNodes), len(assetEdges)),
		fmt.Sprintf("Contratos indexados: %d em %d arquivo(s). Acordando Planner Central...", len(contracts), len(files)),
		nil,
	)

	// 2. Event-Driven Planner Waves + 5-Worker Concurrent Pool
	const numWorkers = 5
	maxWaves := 5
	if sess.MaxTurns < 6 {
		maxWaves = 2
	}

	finalSummary := ""
	var statsMu sync.Mutex
	confirmedTotal := 0
	discardedTotal := 0
	factsTotal := 0
	hintsTotal := 0
	foundryRunsTotal := 0

	for wave := 1; wave <= maxWaves; wave++ {
		turnsLeft, tokensLeft := guard.BudgetRemaining()
		if turnsLeft <= 0 || tokensLeft <= 0 {
			_, _ = e.postChat(sess.ID, "system", "planner", "tool_card", "Budget Guard", "Orçamento de turnos ou tokens atingido; consolidando resultados.", nil)
			break
		}

		// Build compact Dual-Graph overview + coverage metrics for Planner
		snap, err := e.store.GetAuditSnapshot(sess.ID)
		if err != nil {
			break
		}
		overview := buildPlannerGraphOverview(snap, contracts, turnsLeft, tokensLeft)

		resp, err := client.ChatHistory(ctx, []llm.Message{
			{Role: "system", Content: artexPlannerSystemPrompt},
			{Role: "user", Content: overview},
		})
		if err != nil {
			_, _ = e.postChat(sess.ID, "system", "planner", "tool_card", fmt.Sprintf("Erro Planner (Onda %d)", wave), err.Error(), nil)
			sess.Status = graph.AuditFailed
			sess.Summary = "Erro no Planner: " + err.Error()
			_ = e.store.UpdateAudit(sess)
			return
		}

		curTurns, curTokens, okBudget := guard.Consume(1, resp.TokensUsed)
		sess.CurrentTurn = curTurns
		sess.TokensUsed = curTokens
		_ = e.store.UpdateAudit(sess)
		if !okBudget {
			break
		}

		decision, err := parsePlannerWaveDecision(resp.Content)
		if err != nil {
			_, _ = e.postChat(sess.ID, "system", "planner", "tool_card", fmt.Sprintf("Planner JSON Parse Warning (Onda %d)", wave), truncateText(resp.Content, 600), nil)
			break
		}

		if strings.TrimSpace(decision.Thought) != "" {
			_, _ = e.postChat(sess.ID, "assistant", "planner", "text",
				fmt.Sprintf("Planner Onda %d/%d — Despachando %d Intent(s)", wave, maxWaves, len(decision.Intents)),
				decision.Thought,
				map[string]any{"wave": wave, "intents": len(decision.Intents)},
			)
		}

		if decision.Done || len(decision.Intents) == 0 {
			finalSummary = decision.Summary
			break
		}

		// Enqueue deduplicated anchored intents into Frontier Queue
		queue := make(chan WorkerIntent, len(decision.Intents))
		dispatched := 0
		for _, intent := range decision.Intents {
			if dispatched >= numWorkers {
				break
			}
			if intent.AnchorAssetID == "" && len(assetNodes) > 0 {
				intent.AnchorAssetID = assetNodes[0].ID
			}
			if !guard.RegisterIntent(intent.AnchorAssetID, intent.Title) {
				continue
			}
			intent.ID = uuid.NewString()
			if intent.Category == "" {
				intent.Category = "logic"
			}
			_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
				ID:            intent.ID,
				AuditID:       sess.ID,
				ParentID:      goalID,
				AnchorAssetID: intent.AnchorAssetID,
				Worker:        "planner",
				Kind:          "intent",
				Title:         intent.Title,
				Description:   intent.Focus,
				Status:        "running",
				Severity:      "info",
				Category:      intent.Category,
				Confidence:    0.7,
			})
			_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{
				ID:       uuid.NewString(),
				AuditID:  sess.ID,
				FromID:   goalID,
				ToID:     intent.ID,
				Relation: "spawns",
			})
			queue <- intent
			dispatched++
		}
		close(queue)

		if dispatched == 0 {
			break
		}

		// Spawn concurrent Worker Pool (up to 3 workers executing in parallel)
		var wg sync.WaitGroup
		workerCount := dispatched
		if workerCount > numWorkers {
			workerCount = numWorkers
		}

		for wIdx := 1; wIdx <= workerCount; wIdx++ {
			workerName := fmt.Sprintf("worker-%d", wIdx)
			wg.Add(1)
			go func(wName string) {
				defer wg.Done()
				for intent := range queue {
					wStats := e.runAnchoredWorker(ctx, &sess, repoDir, client, guard, wName, intent, assetByID, files, contracts)
					statsMu.Lock()
					confirmedTotal += wStats.confirmed
					discardedTotal += wStats.discarded
					factsTotal += wStats.facts
					hintsTotal += wStats.hints
					foundryRunsTotal += wStats.foundryRuns
					statsMu.Unlock()
				}
			}(workerName)
		}
		wg.Wait()
		sess.TokensUsed = guard.TokensUsed()
		_ = e.store.UpdateAudit(sess)
	}

	// Final Consolidation
	if finalSummary == "" {
		finalSummary = fmt.Sprintf(
			"Ciclo ARTEX Dual-Graph concluído (%d turnos, %d tokens): %d candidatos registrados (sujeitos à revisão), %d hipóteses descartadas, %d facts, %d hints cross-contract, %d provas Foundry.",
			sess.CurrentTurn, sess.TokensUsed, confirmedTotal, discardedTotal, factsTotal, hintsTotal, foundryRunsTotal,
		)
	}

	_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
		ID:          goalID,
		AuditID:     sess.ID,
		Worker:      "planner",
		Kind:        "goal",
		Title:       "Goal: " + sess.Name,
		Description: finalSummary,
		Status:      "confirmed",
		Severity:    "info",
		Category:    "logic",
		Confidence:  1.0,
		Evidence: map[string]any{
			"confirmed_findings":   confirmedTotal,
			"discarded_hypotheses": discardedTotal,
			"facts":                factsTotal,
			"hints":                hintsTotal,
			"foundry_proofs":       foundryRunsTotal,
		},
	})

	sess.Status = graph.AuditCompleted
	sess.Summary = finalSummary
	_ = e.store.UpdateAudit(sess)

	_, _ = e.postChat(sess.ID, "assistant", "remediation", "summary",
		fmt.Sprintf("Auditoria ARTEX Concluída (%d candidatos registrados | %d descartados)", confirmedTotal, discardedTotal),
		finalSummary, nil)
}

type workerRunStats struct {
	confirmed       int
	discarded       int
	facts           int
	hints           int
	foundryRuns     int
	foundryVerified int
	stepsUsed       int
	terminalReason  string
}

func (e *Engine) runAnchoredWorker(
	ctx context.Context,
	sess *graph.AuditSession,
	repoDir string,
	client *llm.Client,
	guard *ExecutionGuard,
	workerName string,
	intent WorkerIntent,
	assetByID map[string]graph.AssetNode,
	files []evm.SourceFile,
	contracts []evm.ContractInfo,
) workerRunStats {
	// Each concurrent worker owns its mutable session snapshot; budget totals are
	// synchronized by ExecutionGuard and reconciled by the planner after the wave.
	workerSession := *sess
	sess = &workerSession
	var st workerRunStats
	anchor := assetByID[intent.AnchorAssetID]
	hierarchy := evm.BuildInheritanceGraph(files)

	// Surgical anchored context: only the target asset + its file path + intent focus
	var prompt strings.Builder
	prompt.WriteString(fmt.Sprintf("INTENT ATRIBUÍDO (%s):\n", workerName))
	prompt.WriteString("PAPÉIS: explorer mapeia fronteiras e emite fatos/pistas; modeler formula hipótese e experimento falsificável; experimenter executa testes. Preserve dúvidas; um resultado sem prova independente continua candidato.\n")
	if snap, err := e.store.GetAuditSnapshot(sess.ID); err == nil {
		count := 0
		parentID := ""
		for _, n := range snap.ExplorationNodes {
			if n.ID == intent.ID {
				parentID = n.ParentID
			}
		}
		for i := len(snap.ExplorationNodes) - 1; i >= 0 && count < 12; i-- {
			n := snap.ExplorationNodes[i]
			if n.ID == intent.ID || n.ParentID == intent.ID || (parentID != "" && n.ParentID == parentID) || (n.AnchorAssetID != "" && n.AnchorAssetID == intent.AnchorAssetID) {
				if n.Kind == "hint" || n.Kind == "fact" || n.Kind == "discarded" {
					fmt.Fprintf(&prompt, "Evidência compartilhada [%s/%s] %s: %s\n", n.Kind, n.Status, n.Title, truncateText(n.Description, 400))
					count++
				}
			}
		}
	}

	prompt.WriteString(fmt.Sprintf("- Título: %s\n- Categoria: %s\n- Foco: %s\n", intent.Title, intent.Category, intent.Focus))
	if anchor.ID != "" {
		prompt.WriteString(fmt.Sprintf("- Anchor Asset: %s (%s) em %s:%d\n", anchor.Name, anchor.Type, anchor.FilePath, anchor.Line))
	}
	prompt.WriteString("\nArquivos disponíveis no repositório:\n")
	for _, f := range files {
		prompt.WriteString(fmt.Sprintf("- %s (%d linhas)\n", f.RelPath, len(f.Lines)))
	}
	workerRepoDir := resolveSolidityProjectDir(repoDir, anchor.FilePath)
	if workerRepoDir == repoDir && strings.Contains(intent.Focus, ".sol") {
		for _, tok := range strings.Fields(intent.Focus) {
			tok = strings.Trim(tok, ".,:;()[]{}\"'`")
			if strings.HasSuffix(tok, ".sol") {
				workerRepoDir = resolveSolidityProjectDir(repoDir, tok)
				break
			}
		}
	}
	if digest := guard.FormatSharedDigest(16); digest != "" {
		prompt.WriteString("\n" + digest)
	}
	if harness := evm.ExtractFoundryHarnessContext(workerRepoDir, files); harness != "" {
		prompt.WriteString("\n" + truncateText(harness, 1800) + "\n")
	}
	prompt.WriteString("\nExecute sua investigação cirúrgica (até 12 passos): use read_function / get_contract_hierarchy sem reler arquivos já resumidos acima, valide no Foundry usando os construtores do Harness acima e faça write-back completo no Exploration Graph.")

	executeStep := func(ctx context.Context, step plannerStep) (obs string, finishedIntent bool) {

		switch strings.ToLower(strings.TrimSpace(step.Action)) {
		case "read_code":
			fileArg := strArgAny(step.Args, "file", "path", "file_path", "filePath", "filepath")
			if fileArg == "" && anchor.FilePath != "" {
				fileArg = anchor.FilePath
			}
			if _, err := ValidateReadPath(repoDir, fileArg); err != nil {
				step.outcome("rejected", "invalid_request", "Correct the rejected input before retrying.")
				obs = err.Error()
			} else {
				startLine := intArgAny(step.Args, 1, "start_line", "startLine", "from")
				endLine := intArgAny(step.Args, startLine+300, "end_line", "endLine", "to")
				obs = e.toolReadCodeOutcome(step, repoDir, fileArg, startLine, endLine)
				if !strings.HasPrefix(obs, "Erro") {
					readCount := guard.RecordFileRead(fileArg)
					guard.RecordCodeDigest(fileArg, BuildCompactCodeDigest(fileArg, obs))
					if readCount > 4 {
						obs += "\n// [DICA DE EFICIÊNCIA]: este arquivo já foi lido várias vezes nesta campanha — prefira testar sua hipótese direto no Foundry (test_hypothesis_foundry / run_stateful_fuzzer)!"
					}
				}
			}
			_, _ = e.postChat(sess.ID, "tool", workerName, "tool_card", fmt.Sprintf("%s → read_code(%s)", workerName, fileArg), truncateText(obs, 700), nil)

		case "read_function":
			fileArg := strArgAny(step.Args, "file", "path", "file_path", "filePath", "filepath")
			if fileArg == "" && anchor.FilePath != "" {
				fileArg = anchor.FilePath
			}
			fnArg := strArgAny(step.Args, "function", "fn", "function_name", "method", "name")
			obs = e.toolReadFunctionOutcome(step, repoDir, fileArg, fnArg, hierarchy)
			if !strings.HasPrefix(obs, "Erro") && !strings.HasPrefix(obs, "guard:") {
				guard.RecordFileRead(fileArg)
			}
			_, _ = e.postChat(sess.ID, "tool", workerName, "tool_card", fmt.Sprintf("%s → read_function(%s::%s)", workerName, fileArg, fnArg), truncateText(obs, 700), nil)

		case "get_contract_hierarchy":
			targetArg := strArgAny(step.Args, "target", "contract", "file", "path", "file_path")
			if targetArg == "" && anchor.FilePath != "" {
				targetArg = anchor.FilePath
			}
			fnArg := strArgAny(step.Args, "function", "fn", "symbol")
			obs = hierarchy.FormatContractHierarchy(targetArg, fnArg, files)
			_, _ = e.postChat(sess.ID, "tool", workerName, "tool_card", fmt.Sprintf("%s → hierarchy(%s)", workerName, targetArg), truncateText(obs, 800), nil)

		case "search_symbol":
			sym := strArgAny(step.Args, "symbol", "query", "pattern", "term", "name")
			obs = e.toolSearchSymbol(files, sym)
			_, _ = e.postChat(sess.ID, "tool", workerName, "tool_card", fmt.Sprintf("%s → search_symbol(%s)", workerName, sym), truncateText(obs, 600), nil)

		case "run_slither":
			sFindings, sRep := evm.RunSlither(ctx, repoDir, e.cfg.SlitherBin, e.cfg.FoundryBinDir)
			step.slitherOutcome(sRep)
			var sb strings.Builder
			sb.WriteString(sRep.Summary + "\n")
			for _, f := range sFindings {
				sb.WriteString(fmt.Sprintf("- [%s] %s (%s:%d)\n", f.Severity, f.Title, f.FilePath, f.Line))
			}
			obs = sb.String()
			_, _ = e.postChat(sess.ID, "tool", workerName, "tool_card", fmt.Sprintf("%s → run_slither (%d)", workerName, len(sFindings)), truncateText(obs, 700), nil)

		case "test_hypothesis_foundry":
			testName := sanitizeTestName(strArgAny(step.Args, "test_name", "name", "testName"))
			solCode := strArgAny(step.Args, "solidity_code", "code", "solidity", "test_code")
			if err := ValidateFoundryCode(solCode); err != nil {
				step.outcome("rejected", "invalid_request", "Correct the rejected input before retrying.")
				obs = err.Error()
			} else if strings.TrimSpace(solCode) == "" {
				step.outcome("rejected", "empty_source", "Provide Solidity source before retrying.")
				obs = "Erro: solidity_code vazio."
			} else {
				st.foundryRuns++
				passed, compiled, durationMs, traceOut := e.toolRunCustomFoundryTest(ctx, workerRepoDir, testName, solCode)
				step.sandboxOutcome(compiled, passed)
				if compiled && passed {
					st.foundryVerified++
				}
				tID := uuid.NewString()
				_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
					ID:            tID,
					AuditID:       sess.ID,
					ParentID:      intent.ID,
					AnchorAssetID: intent.AnchorAssetID,
					Worker:        workerName,
					Kind:          "invariant_run",
					Title:         fmt.Sprintf("%s Foundry [%s] (compiled=%v, passed=%v)", workerName, testName, compiled, passed),
					Description:   fmt.Sprintf("Executado em %dms (FOUNDRY_OFFLINE=true).", durationMs),
					Status:        "confirmed",
					Severity:      "info",
					Category:      "invariant",
					Confidence:    0.95,
					Evidence:      map[string]any{"compiled": compiled, "passed": passed, "solidity_code": solCode, "output": traceOut},
				})
				_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: intent.ID, ToID: tID, Relation: "yields"})
				obs = fmt.Sprintf("Foundry (compiled=%v, passed=%v, %dms):\n%s", compiled, passed, durationMs, traceOut)
				_, _ = e.postChat(sess.ID, "tool", workerName, "tool_card",
					fmt.Sprintf("%s → Foundry(%s) compiled=%v passed=%v", workerName, testName, compiled, passed),
					"```text\n"+truncateText(traceOut, 1200)+"\n```", nil)
			}

		case "emit_fact":
			title := strArgAny(step.Args, "title", "summary", "name", "fact")
			desc := strArgAny(step.Args, "description", "details", "content", "evidence")
			if title == "" || desc == "" {
				obs = "Erro emit_fact: preencha 'title' e 'description' (ex: {\"title\": \"...\", \"description\": \"...\"})."
				break
			}
			st.facts++
			if strings.HasPrefix(workerName, "explorer-") || strings.HasPrefix(workerName, "modeler-") {
				finishedIntent = true
			}
			fID := uuid.NewString()
			_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
				ID:            fID,
				AuditID:       sess.ID,
				ParentID:      intent.ID,
				AnchorAssetID: intent.AnchorAssetID,
				Worker:        workerName,
				Kind:          "fact",
				Title:         title,
				Description:   desc,
				Status:        "confirmed",
				Severity:      "info",
				Category:      intent.Category,
				Confidence:    0.9,
			})
			_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: intent.ID, ToID: fID, Relation: "yields"})
			obs = "Fact gravado no Exploration Graph."
			_, _ = e.postChat(sess.ID, "tool", workerName, "tool_card", fmt.Sprintf("%s → Fact: %s", workerName, title), desc, nil)

		case "emit_hint":
			title := strArgAny(step.Args, "title", "summary", "name", "hint")
			desc := strArgAny(step.Args, "description", "details", "content", "focus")
			if title == "" || desc == "" {
				obs = "Erro emit_hint: preencha 'title' e 'description'."
				break
			}
			st.hints++
			if strings.HasPrefix(workerName, "explorer-") || strings.HasPrefix(workerName, "modeler-") {
				finishedIntent = true
			}
			hID := uuid.NewString()
			_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
				ID:            hID,
				AuditID:       sess.ID,
				ParentID:      intent.ID,
				AnchorAssetID: intent.AnchorAssetID,
				Worker:        workerName,
				Kind:          "hint",
				Title:         title,
				Description:   desc,
				Status:        "confirmed",
				Severity:      "info",
				Category:      intent.Category,
				Confidence:    0.75,
			})
			_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: intent.ID, ToID: hID, Relation: "yields"})
			obs = "Hint cross-contract gravado para o Planner na próxima onda."
			_, _ = e.postChat(sess.ID, "tool", workerName, "tool_card", fmt.Sprintf("%s → Hint: %s", workerName, title), desc, nil)

		case "run_stateful_fuzzer":
			testName := sanitizeTestName(strArgAny(step.Args, "test_name", "name", "testName"))
			solCode := strArgAny(step.Args, "solidity_code", "code", "solidity")
			fuzzRuns := intArgAny(step.Args, 512, "fuzz_runs", "runs")
			if err := ValidateFoundryCode(solCode); err != nil {
				step.outcome("rejected", "invalid_request", "Correct the rejected input before retrying.")
				obs = err.Error()
			} else {
				st.foundryRuns++
				res := evm.RunAdversarialSandbox(ctx, evm.SandboxExecOptions{
					RepoDir: workerRepoDir, FoundryBinDir: e.cfg.FoundryBinDir, TestName: testName,
					SolidityCode: solCode, Mode: "fuzz_stateful", FuzzRuns: fuzzRuns,
				})
				step.sandboxOutcome(res.Compiled, res.Passed)
				if res.Compiled && res.Passed {
					st.foundryVerified++
				}
				obs = fmt.Sprintf("Stateful Fuzzer (compiled=%v, passed=%v, runs=%d, %dms):\n%s", res.Compiled, res.Passed, fuzzRuns, res.DurationMs, res.Output)
				_, _ = e.postChat(sess.ID, "tool", workerName, "tool_card", fmt.Sprintf("%s → Fuzz(%s) compiled=%v passed=%v", workerName, testName, res.Compiled, res.Passed), "```text\n"+truncateText(res.Output, 1200)+"\n```", nil)
			}

		case "test_on_anvil_fork":
			testName := sanitizeTestName(strArgAny(step.Args, "test_name", "name", "testName"))
			solCode := strArgAny(step.Args, "solidity_code", "code", "solidity")
			forkURL, _ := evm.ResolveChainRPC(strArgAny(step.Args, "chain_or_rpc", "chain", "rpc_url"), e.cfg.DefaultRPCURL)
			forkBlock := int64(intArgAny(step.Args, 0, "fork_block", "block"))
			if err := ValidateFoundryCode(solCode); err != nil {
				step.outcome("rejected", "invalid_request", "Correct the rejected input before retrying.")
				obs = err.Error()
			} else {
				st.foundryRuns++
				res := evm.RunAdversarialSandbox(ctx, evm.SandboxExecOptions{
					RepoDir: workerRepoDir, FoundryBinDir: e.cfg.FoundryBinDir, TestName: testName,
					SolidityCode: solCode, Mode: "anvil_fork", ForkURL: forkURL, ForkBlock: forkBlock,
				})
				step.sandboxOutcome(res.Compiled, res.Passed)
				if res.Compiled && res.Passed {
					st.foundryVerified++
				}
				obs = fmt.Sprintf("Anvil Fork Proof (compiled=%v, passed=%v, %dms):\n%s", res.Compiled, res.Passed, res.DurationMs, res.Output)
				_, _ = e.postChat(sess.ID, "tool", workerName, "tool_card", fmt.Sprintf("%s → ForkProof(%s) compiled=%v passed=%v", workerName, testName, res.Compiled, res.Passed), "```text\n"+truncateText(res.Output, 1200)+"\n```", nil)
			}

		case "confirm_finding":
			title := strArgAny(step.Args, "title", "summary", "name")
			sev := strings.ToLower(strArgAny(step.Args, "severity"))
			if sev == "" {
				sev = "high"
			}
			cat := strArgAny(step.Args, "category")
			if cat == "" {
				cat = intent.Category
			}
			desc := strArgAny(step.Args, "description", "details", "content")
			impact := strArgAny(step.Args, "impact", "risk")
			rem := strArgAny(step.Args, "remediation", "fix", "mitigation")
			file := strArgAny(step.Args, "file", "path", "file_path", "filePath")
			if file == "" && anchor.FilePath != "" {
				file = anchor.FilePath
			}
			line := intArgAny(step.Args, 0, "line", "line_number")
			fn := strArgAny(step.Args, "function", "fn", "function_name", "method")

			if err := ValidateFindingFields(title, file, desc, impact, rem); err != nil {
				step.outcome("rejected", "invalid_request", "Correct the rejected input before retrying.")
				obs = err.Error()
				break
			}
			if snap, err := e.store.GetAuditSnapshot(sess.ID); err == nil {
				if dup, isDup := FindSemanticDuplicate(snap.ExplorationNodes, title, file, fn, desc); isDup {
					obs = fmt.Sprintf("DUPLICADO BLOQUEADO: achado semelhante já confirmado ('%s'). NÃO repita; investigue outra brecha distinta ou encerre com done/emit_hint.", dup.Title)
					_, _ = e.postChat(sess.ID, "tool", workerName, "tool_card", fmt.Sprintf("%s → Duplicado Evitado", workerName), obs, nil)
					finishedIntent = true
					break
				}
			}

			st.confirmed++
			fID := uuid.NewString()
			pocRunID := strArgAny(step.Args, "poc_run_id", "run_id")
			hasCompiledPoC := false
			var bindMeta map[string]any
			if snap, sErr := e.store.GetAuditSnapshot(sess.ID); sErr == nil {
				okBind, _, meta := ValidatePoCExecutionBinding(snap, pocRunID, intent.ID, file, fn, title)
				hasCompiledPoC = okBind
				bindMeta = meta
			}
			verdict := EvaluateFindingDeterministic(sev, cat, desc, impact, hasCompiledPoC)
			evMap := map[string]any{
				"rule_id":              "ARTEX-WORKER-PROVEN",
				"proof_status":         verdict.ProofStatus,
				"economic_feasibility": verdict.EconomicFeasibility,
				"judge_critique":       verdict.Critique,
				"file":                 file,
				"line":                 line,
				"function":             fn,
				"impact":               impact,
			}
			for k, v := range bindMeta {
				evMap[k] = v
			}
			node := graph.ExplorationNode{
				ID:            fID,
				AuditID:       sess.ID,
				ParentID:      intent.ID,
				AnchorAssetID: intent.AnchorAssetID,
				Worker:        workerName,
				Kind:          "finding",
				Title:         title,
				Description:   desc,
				Status:        "candidate",
				Severity:      verdict.CalibratedSeverity,
				Category:      cat,
				Confidence:    verdict.Confidence,
				Remediation:   rem,
				Evidence:      evMap,
			}
			_ = e.store.UpsertExplorationNode(node)
			_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: intent.ID, ToID: fID, Relation: "supports"})

			// ChainArtex v5 Inline PoC-Prover: immediately prove Critical/High findings using the heavy model + dedicated Verification Reserve!
			if !hasCompiledPoC && (sev == "critical" || sev == "high") && guard.VerificationBudgetRemaining() >= 25000 && len(files) > 0 && !guard.StopRequested() {
				node.Evidence["poc_attempted"] = true
				pocRes := e.RunPoCProverWorker(ctx, sess, repoDir, e.clientForSession(*sess), guard, node, files, hierarchy)
				if pocRes.Verified {
					hasCompiledPoC = true
					st.foundryVerified++
					verdict = EvaluateFindingDeterministic(sev, cat, desc, impact, true)
					node.Severity = verdict.CalibratedSeverity
					node.Confidence = verdict.Confidence
					node.Evidence["proof_status"] = "VERIFIED-POC"
					node.Evidence["poc_run_id"] = pocRes.RunID
					node.Evidence["poc_test_name"] = pocRes.TestName
					node.Evidence["poc_code"] = pocRes.SolidityCode
					node.Evidence["poc_output"] = truncateText(pocRes.Output, 2000)
					_ = e.store.UpsertExplorationNode(node)
					if verdict.CalibratedSeverity == "critical" {
						guard.MarkVerifiedCritical()
					}
				} else {
					node.Evidence["poc_diagnostic"] = pocRes.Summary
					_ = e.store.UpsertExplorationNode(node)
				}
			} else if hasCompiledPoC && verdict.CalibratedSeverity == "critical" {
				guard.MarkVerifiedCritical()
			}

			_, _ = e.postChat(sess.ID, "tool", workerName, "finding_card",
				fmt.Sprintf("[%s | %s] %s (%s)", strings.ToUpper(verdict.CalibratedSeverity), verdict.ProofStatus, title, workerName),
				fmt.Sprintf("**Local:** `%s:%d` (`%s`)\n\n%s\n\n**Impacto:** %s\n\n**Juiz Econômico:** %s\n\n**Remediação:** %s", file, line, fn, desc, impact, verdict.EconomicFeasibility, rem), nil)
			finishedIntent = true

		case "discard_hypothesis":
			st.discarded++
			dID := uuid.NewString()
			reason := strArg(step.Args, "reason")
			_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
				ID:            dID,
				AuditID:       sess.ID,
				ParentID:      intent.ID,
				AnchorAssetID: intent.AnchorAssetID,
				Worker:        workerName,
				Kind:          "discarded",
				Title:         "Descartado: " + intent.Title,
				Description:   reason,
				Status:        "discarded",
				Severity:      "info",
				Category:      intent.Category,
				Confidence:    1.0,
			})
			_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: intent.ID, ToID: dID, Relation: "refutes"})
			_, _ = e.postChat(sess.ID, "tool", workerName, "tool_card", fmt.Sprintf("%s → Hipótese Refutada", workerName), reason, nil)
			finishedIntent = true

		case "done":
			finishedIntent = true

		default:
			obs = "Ação desconhecida: " + step.Action
		}

		return obs, finishedIntent
	}

	const maxWorkerSteps = 12
	if useNormaLocalWorker(*sess, repoDir) {
		st.terminalReason, st.stepsUsed = e.runNormaAnchoredWorker(ctx, sess, repoDir, client, guard, workerName, intent, prompt.String(), executeStep)
	} else {
		client = client.WithoutTools().WithConversation()
		history := []llm.Message{
			{Role: "system", Content: artexWorkerSystemPrompt},
			{Role: "user", Content: prompt.String()},
		}

		st.terminalReason = "worker_step_limit"
		for stepIdx := 1; stepIdx <= maxWorkerSteps; stepIdx++ {
			stepsLeft, tokensLeft := guard.WorkerBudgetRemaining()
			if stepsLeft <= 0 || tokensLeft <= 0 {
				st.terminalReason = "worker_budget_exhausted"
				if guard.StopRequested() {
					st.terminalReason = "paused"
				}
				break
			}

			// Keep the original history; the client handles context compaction.
			compressed := append([]llm.Message(nil), history...)
			if stepIdx == maxWorkerSteps {
				compressed = append(compressed, llm.Message{
					Role:    "user",
					Content: "ÚLTIMO PASSO DESTE WORKER: agora você DEVE concluir obrigatoriamente chamando 'confirm_finding' (com TODOS os campos: title, severity, category, file, line, function, description, impact, remediation), 'discard_hypothesis' (citando a linha exata que protege), ou 'emit_hint' (com title e description).",
				})
			}

			st.stepsUsed++
			resp, err := client.ChatHistory(ctx, compressed)
			if err != nil {
				st.terminalReason = "model_error"
				if ctx.Err() != nil {
					st.terminalReason = "context_interrupted"
				}
				if resp.TokensUsed > 0 {
					_, sess.TokensUsed, _ = guard.Consume(0, resp.TokensUsed)
					_ = e.store.UpdateAudit(*sess)
				}
				_, _ = e.postChat(sess.ID, "system", workerName, "tool_card", fmt.Sprintf("%s Erro LLM", workerName), err.Error(), nil)
				break
			}
			_, curTokens, okBudget := guard.ConsumeWorkerStep(resp.TokensUsed)
			sess.TokensUsed = curTokens
			_ = e.store.UpdateAudit(*sess)
			if !okBudget {
				st.terminalReason = "worker_budget_exhausted"
				break
			}

			step, parseErr := parsePlannerStep(resp.Content)
			if parseErr != nil {
				history = append(history,
					llm.Message{Role: "assistant", Content: resp.Content},
					llm.Message{Role: "user", Content: plannerToolRepairFeedback(parseErr)},
				)
				continue
			}
			history = append(history, llm.Message{Role: "assistant", Content: resp.Content})

			// Publish worker adversarial reasoning thought live into Auto-Chat
			if strings.TrimSpace(step.Thought) != "" {
				_, _ = e.postChat(sess.ID, "assistant", workerName, "text",
					fmt.Sprintf("%s · %s (Passo %d/%d) — Ação → %s", workerName, resp.ModelUsed, stepIdx, maxWorkerSteps, step.Action),
					step.Thought,
					map[string]any{"worker": workerName, "step": stepIdx, "action": step.Action, "provider": resp.ProviderUsed, "model": resp.ModelUsed},
				)
			}

			obs, finishedIntent := executeStep(ctx, step)

			if finishedIntent {
				switch {
				case st.confirmed > 0:
					st.terminalReason = "candidate_registered"
				case st.discarded > 0:
					st.terminalReason = "investigator_discarded"
				case strings.EqualFold(strings.TrimSpace(step.Action), "done"):
					st.terminalReason = "done_without_disposition"
				default:
					st.terminalReason = "tool_finished"
				}
				break
			}
			history = append(history, llm.Message{Role: "user", Content: observationForHistory(repoDir, obs)})
		}

	}

	intentStatus := "confirmed"
	intentEvidence := map[string]any{
		"steps_used":      st.stepsUsed,
		"terminal_reason": st.terminalReason,
		"foundry_runs":    st.foundryRuns,
	}
	if st.confirmed == 0 && st.discarded == 0 {
		intentStatus = "unfinished_needs_reallocation"
		intentEvidence["worker_status"] = "unfinished_needs_reallocation"
		intentEvidence["needs_follow_up"] = true
		st.hints++
		fID := uuid.NewString()
		_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
			ID:            fID,
			AuditID:       sess.ID,
			ParentID:      intent.ID,
			AnchorAssetID: intent.AnchorAssetID,
			Worker:        workerName,
			Kind:          "hint",
			Title:         "[REDISTRIBUIR] Investigação inconclusiva: " + truncateText(intent.Title, 70),
			Description:   fmt.Sprintf("Worker %s encerrou com motivo %s após %d passos, sem registrar candidato nem descartar hipótese (foundryRuns=%d, facts=%d). A investigação permanece inconclusiva.", workerName, st.terminalReason, st.stepsUsed, st.foundryRuns, st.facts),
			Status:        "confirmed",
			Severity:      "info",
			Category:      intent.Category,
			Confidence:    0.65,
			Evidence:      intentEvidence,
		})
		_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: sess.ID, FromID: intent.ID, ToID: fID, Relation: "yields"})
	}

	parentID := ""
	if snap, err := e.store.GetAuditSnapshot(sess.ID); err == nil {
		for _, n := range snap.ExplorationNodes {
			if n.ID == intent.ID {
				parentID = n.ParentID
				break
			}
		}
	}
	// Mark intent completed or needing reallocation
	_ = e.store.UpsertExplorationNode(graph.ExplorationNode{
		ID:            intent.ID,
		AuditID:       sess.ID,
		ParentID:      parentID,
		AnchorAssetID: intent.AnchorAssetID,
		Worker:        workerName,
		Kind:          "intent",
		Title:         intent.Title,
		Description:   intent.Focus,
		Status:        intentStatus,
		Severity:      "info",
		Category:      intent.Category,
		Confidence:    0.9,
		Evidence:      intentEvidence,
		UpdatedAt:     time.Now().UTC(),
	})

	return st
}

func buildPlannerGraphOverview(snap graph.AuditSnapshot, contracts []evm.ContractInfo, turnsLeft, tokensLeft int) string {
	covered := map[string]int{}
	for _, n := range snap.ExplorationNodes {
		if n.AnchorAssetID != "" && n.Kind != "goal" {
			covered[n.AnchorAssetID]++
		}
	}

	var sb strings.Builder
	if snap.Session.HuntMode && turnsLeft == unlimitedBudget {
		sb.WriteString("CONTEXTO DA MISSÃO: veja os pedidos na conversa.\nEXECUÇÃO CONTÍNUA: sem limite acumulado de turnos ou tokens.\n\n")
	} else {
		sb.WriteString(fmt.Sprintf("OBJETIVO INICIAL (CONTEXTO): %s\nORÇAMENTO RESTANTE: %d turnos | %d tokens\n\n", snap.Session.Objective, turnsLeft, tokensLeft))
	}
	sb.WriteString("PROTOCOL ASSET GRAPH (Realidade Objetiva + Cobertura):\n")
	for _, a := range snap.AssetNodes {
		sb.WriteString(fmt.Sprintf("- id=%q | type=%s | name=%s | file=%s:%d | exploration_hits=%d\n",
			a.ID, a.Type, a.Name, a.FilePath, a.Line, covered[a.ID]))
	}

	sb.WriteString("\nEXPLORATION GRAPH ATUAL (Facts, Hints, Findings, Discarded):\n")
	if len(snap.ExplorationNodes) <= 1 {
		sb.WriteString("(Nenhuma exploração concluída ainda — despache a primeira onda de intents paralelos cobrindo as superfícies críticas!)\n")
	} else {
		for _, n := range snap.ExplorationNodes {
			if n.Kind == "goal" {
				continue
			}
			sb.WriteString(fmt.Sprintf("- [%s|%s] (%s) anchor=%q: %s — %s\n",
				n.Kind, n.Status, n.Worker, n.AnchorAssetID, n.Title, truncateText(n.Description, 140)))
		}
	}
	return sb.String()
}

func parsePlannerWaveDecision(raw string) (plannerWaveDecision, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = strings.TrimSpace(s)

	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start >= 0 && end > start {
		s = s[start : end+1]
	}

	var d plannerWaveDecision
	if err := json.Unmarshal([]byte(s), &d); err != nil {
		return d, err
	}
	return d, nil
}
