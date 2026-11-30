package agent

import (
	"context"
	"fmt"

	"chainartex/internal/graph"
	"chainartex/internal/llm"
)

func (e *Engine) finishRun(ctx context.Context, auditID string) {
	e.lifecycleMu.Lock()
	defer e.lifecycleMu.Unlock()
	g := e.getActiveGuard(auditID)
	e.mu.Lock()
	delete(e.approvals, auditID)
	delete(e.activeGuards, auditID)
	delete(e.activeCancels, auditID)
	e.mu.Unlock()
	restarting := false
	defer func() {
		if !restarting {
			e.mu.Lock()
			delete(e.activeRuns, auditID)
			e.mu.Unlock()
		}
	}()
	// Messages arriving during final verification must start a follow-up, not
	// disappear with the guard. They are already saved in the conversation.
	if g == nil || g.StopRequested() || ctx.Err() != nil || len(g.DrainUserHints()) == 0 {
		return
	}
	sess, err := e.store.GetAudit(auditID)
	if err != nil || sess.Status == graph.AuditFailed {
		return
	}
	sess.Status = graph.AuditRunning
	if sess.HuntMode {
		sess.MaxTurns, sess.MaxTokenBudget = 0, 0
	} else {
		sess.MaxTurns = max(sess.MaxTurns, sess.CurrentTurn+max(1, e.cfg.MaxTurns))
		sess.MaxTokenBudget = max(sess.MaxTokenBudget, sess.TokensUsed+max(10000, e.cfg.MaxTokenBudget))
	}
	if e.store.UpdateAudit(sess) != nil {
		return
	}
	restarting = true
	go e.runClosedLoop(context.Background(), sess)
}

// Restore actual conversation turns, not the old runner's synthetic copies of
// the entire objective. Keep deliberate repeated requests from the operator.
func savedConversation(messages []graph.ChatMessage, objective string) []llm.Message {
	var history []llm.Message
	hasUser := false
	for _, message := range messages {
		switch {
		case message.Role == "user":
			generated := false
			for _, key := range []string{"target", "target_path", "address", "tx_hash"} {
				if _, ok := message.Metadata[key]; ok {
					generated = true
				}
			}
			if hasUser && generated {
				continue
			}
			history = append(history, llm.Message{Role: "user", Content: message.Content, Operator: true})
			hasUser = true
		case message.Role == "assistant" && message.Kind == "summary":
			history = append(history, llm.Message{Role: "assistant", Content: message.Content})
		}
	}
	if !hasUser {
		history = append([]llm.Message{{Role: "user", Content: objective, Operator: true}}, history...)
	}
	return history
}

// The snapshot/guard handoff is atomic with SendChatMessage: an arriving message
// is either included in this snapshot or queued for a later turn, never both.
func (e *Engine) prepareAutonomousHistory(sess graph.AuditSession, guard *ExecutionGuard, workDir, initialContext string) ([]llm.Message, error) {
	e.lifecycleMu.Lock()
	saved, err := e.store.GetAuditSnapshot(sess.ID)
	if err == nil {
		e.registerActiveGuard(sess.ID, guard)
	}
	e.lifecycleMu.Unlock()
	if err != nil {
		return nil, err
	}

	history := []llm.Message{
		{Role: "system", Content: autonomousSystemPrompt},
		{Role: "user", Content: initialContext},
	}
	if sess.CurrentTurn > 0 || sess.TokensUsed > 0 {
		turnsLeft, tokensLeft := guard.BudgetRemaining()
		localProjection := e.localEvaluation == nil && useNormaLocalWorker(sess, workDir)
		context := "[CONTEXTO SALVO DA MISSÃO]\nUse os fatos, resultados e arquivos existentes como contexto. Não repita tarefas já concluídas. Uma ação interrompida precisa ser conferida antes de ser considerada concluída. As mensagens da conversa abaixo estão em ordem cronológica; atenda ao pedido mais recente.\n"
		if !localProjection {
			context += buildPlannerGraphOverview(saved, nil, turnsLeft, tokensLeft)
		} else {
			context += fmt.Sprintf("Orçamento restante: %d turnos e %d tokens.\n", turnsLeft, tokensLeft)
			context += "O grafo local é apresentado em projeção limitada; consulte read_local_graph para recuperar registros completos e respeite os contadores de omissão."
		}
		history = append(history, llm.Message{Role: "user", Content: observationForHistory(workDir, context)})
		if evidence := savedResearchEvidence(saved); evidence != "" {
			history = append(history, llm.Message{Role: "user", Content: observationForHistory(workDir, evidence)})
		}
	}
	history = append(history, savedConversation(saved.Messages, sess.Objective)...)
	if history[len(history)-1].Role == "assistant" {
		history = append(history, llm.Message{Role: "user", Content: "Continue a missão a partir dos resultados salvos. Não repita a resposta anterior; investigue os próximos passos que ainda forem necessários ao pedido."})
	}
	return history, nil
}

func appendLiveUserHints(history []llm.Message, hints []string) []llm.Message {
	for _, hint := range hints {
		history = append(history, llm.Message{Role: "user", Content: hint, Operator: true})
	}
	return history
}
