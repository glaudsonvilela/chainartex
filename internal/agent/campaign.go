package agent

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"time"

	"chainartex/internal/evm"
	"chainartex/internal/graph"
	"chainartex/internal/llm"
	"github.com/google/uuid"
)

type CampaignView struct {
	Quests     []graph.Quest `json:"quests"`
	Events     []graph.QuestEvent `json:"events"`
	Hypotheses []HypothesisStatus `json:"hypotheses"`
	HistoryMetrics graph.QuestHistoryMetrics `json:"history_metrics"`
	AttemptRecords []graph.QuestAttemptRecord `json:"attempt_records"`
	AttemptMetrics graph.QuestAttemptMetrics `json:"attempt_metrics"`
	AttemptCoverage graph.QuestAttemptCoverage `json:"attempt_coverage"`
	Queued     int           `json:"queued"`
	Active     int           `json:"active"`
	Pending    int           `json:"pending"`
	Deferred   int           `json:"deferred"`
	Candidates int           `json:"candidates"`
	Validated  int           `json:"validated"`
	Refuted    int           `json:"refuted"`
	TeamPoints int           `json:"team_points"`
	Next       string        `json:"next"`
}

func (e *Engine) Campaign(auditID string) (CampaignView, error) {
	snapshot, err := e.store.CampaignSnapshot(context.Background(), auditID, 100)
	if err != nil {
		return CampaignView{}, err
	}
	quests, snap := snapshot.Quests, snapshot.Graph
	v := CampaignView{Quests: quests, Events: snapshot.Events, Hypotheses: hypothesisStatuses(snap, quests), HistoryMetrics: snapshot.Metrics, AttemptRecords: snapshot.Attempts, AttemptMetrics: snapshot.AttemptMetrics, AttemptCoverage: snapshot.AttemptCoverage, Next: "Aguardando a próxima tarefa ou orientação."}
	credited := map[string]bool{}
	// Recompute credit from the latest review, so refutations revoke earlier credit.
	for _, n := range snap.ExplorationNodes {
		if n.Kind != "finding" {
			continue
		}
		if n.Status == "confirmed" && boolFromEvidence(n.Evidence, "judge_available") && boolFromEvidence(n.Evidence, "judge_approved") {
			ok, _, _ := ValidatePoCExecutionBinding(snap, evidenceString(n.Evidence, "poc_run_id"), n.ParentID, evidenceString(n.Evidence, "file"), evidenceString(n.Evidence, "function"), n.Title)
			if ok {
				key := evidenceString(n.Evidence, "poc_run_id")
				if credited[key] {
					continue
				}
				credited[key] = true
				v.Validated++
				continue
			}
		}
		if n.Status == "refuted_by_judge" && boolFromEvidence(n.Evidence, "judge_available") {
			v.Refuted++
		} else {
			v.Candidates++
		}
	}
	v.TeamPoints = v.Validated*10 + v.Refuted*3
	for _, q := range quests {
		switch q.Status {
		case "queued":
			v.Queued++
		case "investigating":
			v.Active++
		case "retryable", "evidence_ready":
			v.Pending++
		case "deferred":
			v.Deferred++
		}
	}
	switch {
	case v.Active > 0:
		v.Next = "Os agentes estão investigando; os resultados ainda precisam de revisão."
	case v.Queued > 0:
		v.Next = "Executar as tarefas que permanecem na fila."
	case v.Pending > 0:
		v.Next = "Revisar evidências ou retomar tarefas inconclusivas."
	case v.Deferred > 0:
		v.Next = "Há tarefas adiadas; a conclusão deve informar essas limitações."
	case v.Validated > 0:
		v.Next = "Revisar as correções propostas e os limites das provas."
	}
	return v, nil
}

func (e *Engine) questBrief(auditID string) string {
	qs, err := e.store.ListQuests(auditID)
	if err != nil || len(qs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\nQUADRO COOPERATIVO PERSISTIDO (não perca pendências):\n")
	for _, q := range qs {
		fmt.Fprintf(&b, "- id=%s [%s/%s] %s; tentativas=%d; resultado=%s\n", q.ID, q.Role, q.Status, q.Title, q.Attempts, truncateText(q.Result, 200))
	}
	b.WriteString("Use resume_worker_quests para executar a fila; retry_quest com quest_id/reason para retomar inconclusivas; defer_quest com quest_id/reason para adiar explicitamente e relatar a limitação. Evidência pronta será revisada independentemente no fechamento.\n")
	return b.String()
}

func (e *Engine) enqueueSquad(sess graph.AuditSession, goalID, dir string, args map[string]any) error {
	raw, ok := args["intents"].([]any)
	if !ok || len(raw) == 0 {
		return fmt.Errorf("informe intents com title, file e focus")
	}
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			return fmt.Errorf("intent inválido")
		}
		title, focus, file := strArg(m, "title"), strArg(m, "focus"), strArg(m, "file")
		if title == "" || focus == "" {
			return fmt.Errorf("cada tarefa precisa de title e focus")
		}
		if file != "" {
			if _, err := ValidateReadPath(dir, file); err != nil {
				return err
			}
		}
		role := strArg(m, "role")
		switch role {
		case "explorer", "modeler", "experimenter":
		default:
			role = "experimenter"
		}
		category := strArg(m, "category")
		if category == "" {
			category = "logic"
		}
		parent := strArg(m, "parent_id")
		if parent == "" {
			parent = goalID
		}
		if _, err := e.store.EnqueueQuest(graph.Quest{AuditID: sess.ID, ParentID: parent, TargetDir: dir, File: file, Title: title, Focus: focus, Category: category, Role: role}); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) runPendingQuests(ctx context.Context, sess *graph.AuditSession, guard *ExecutionGuard) (string, int, int) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	candidates, discarded := 0, 0
	var lines []string
	baseSession := *sess
	// Pool size is a concurrency limit, never a limit on how many quests survive.
	for i := 1; i <= 3; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			owner := uuid.NewString()
			for {
				steps, tokens := guard.WorkerBudgetRemaining()
				if ctx.Err() != nil || guard.StopRequested() || steps <= 0 || tokens <= 0 {
					return
				}
				q, err := e.store.ClaimQuest(baseSession.ID, owner)
				if err == sql.ErrNoRows {
					return
				}
				if err != nil {
					mu.Lock()
					lines = append(lines, "Fila indisponível: "+err.Error())
					mu.Unlock()
					return
				}
				files, err := evm.LoadSolidityFiles(q.TargetDir)
				if err != nil || len(files) == 0 {
					_ = e.store.FinishQuest(q.ID, owner, "retryable", "Código Solidity indisponível; recuperar fontes antes de repetir.")
					continue
				}
				contracts, nodes, edges := evm.BuildProtocolGraph(baseSession.ID, files)
				byID := map[string]graph.AssetNode{}
				anchor := ""
				for _, n := range nodes {
					byID[n.ID] = n
					_ = e.store.UpsertAssetNode(n)
					if n.FilePath == q.File && (anchor == "" || n.Type == "contract") {
						anchor = n.ID
					}
				}
				for _, edge := range edges {
					_ = e.store.UpsertAssetEdge(edge)
				}
				worker := fmt.Sprintf("%s-%d", q.Role, index)
				questClient := e.clientForQuest(baseSession, q.Role)
				intent := WorkerIntent{ID: q.ID, AnchorAssetID: anchor, Title: q.Title, Focus: fmt.Sprintf("Papel cooperativo: %s. Arquivo: %s. %s\nTentativa %d. Resultado anterior: %s", q.Role, q.File, q.Focus, q.Attempts, q.Result), Category: q.Category}
				_ = e.store.UpsertExplorationNode(graph.ExplorationNode{ID: q.ID, AuditID: q.AuditID, ParentID: q.ParentID, AnchorAssetID: anchor, Worker: worker, Kind: "intent", Title: q.Title, Description: intent.Focus, Status: "running", Category: q.Category})
				_ = e.store.UpsertExplorationEdge(graph.ExplorationEdge{ID: uuid.NewString(), AuditID: q.AuditID, FromID: q.ParentID, ToID: q.ID, Relation: "spawns"})
				_, _ = e.postChat(q.AuditID, "assistant", worker, "progress", "Investigação iniciada", fmt.Sprintf("Agora: %s.\nModelo: %s. Papel: %s.\nObjetivo: %s\nPróximo: registrar evidências e repassar o resultado para revisão.", q.Title, questClient.Model, q.Role, q.Focus), map[string]any{"quest_id": q.ID, "state": "investigating"})
				local := baseSession
				started := time.Now()
				st := e.runAnchoredWorker(ctx, &local, q.TargetDir, questClient, guard, worker, intent, byID, files, contracts)
				observation := graph.QuestAttemptObservation{
					Attempt: q.Attempts,
					Steps: st.stepsUsed,
					DurationMS: time.Since(started).Milliseconds(),
					TerminalReason: st.terminalReason,
				}
				state := "retryable"
				result := "Investigação inconclusiva; é necessário retomar ou adiar com justificativa."
				if st.confirmed > 0 {
					state = "evidence_ready"
					result = "Candidato registrado; aguarda revisão independente."
				} else if st.discarded > 0 {
					state = "refuted"
					result = "Hipótese descartada pelo investigador; sem pontos de prova independente."
				}

				handoffCommitted := false
				if st.confirmed == 0 && st.discarded == 0 && (st.facts > 0 || st.hints > 0) && (q.Role == "explorer" || q.Role == "modeler") {
					nextRole := "modeler"
					if q.Role == "modeler" {
						nextRole = "experimenter"
					}
					handoff := q.Focus
					hasEvidence := false
					if snap, err := e.store.GetAuditSnapshot(q.AuditID); err == nil {
						for _, n := range snap.ExplorationNodes {
							if n.ParentID == q.ID && (n.Kind == "fact" || n.Kind == "hint") && !strings.HasPrefix(n.Title, "[REDISTRIBUIR]") {
								hasEvidence = true
								handoff += fmt.Sprintf("\nFonte: nó %s, tarefa %s, agente %s. Relato a verificar, não prova: %s: %s", n.ID, q.ID, n.Worker, n.Title, truncateText(n.Description, 500))
							}
						}
					}
					child := graph.Quest{AuditID: q.AuditID, ParentID: q.ID, TargetDir: q.TargetDir, File: q.File, Title: "Aprofundar: " + q.Title, Focus: truncateText(handoff, 5000), Category: q.Category, Role: nextRole}
					if hasEvidence {
						handoffResult := "Pistas preservadas e repassadas ao papel " + nextRole + "; ainda não são provas."
						if handoffErr := e.store.FinishQuestWithHandoff(q.ID, owner, handoffResult, child, observation); handoffErr == nil {
							state = "handed_off"
							result = handoffResult
							handoffCommitted = true
						} else {
							result = "Repasse não persistido; evidências preservadas para retomada: " + handoffErr.Error()
						}
					}
				}
				if !handoffCommitted {
					if err = e.store.FinishQuest(q.ID, owner, state, result, observation); err != nil {
						result = "Falha ao persistir resultado: " + err.Error()
						state = "persistence_error"
					}
				}
				_, _ = e.postChat(q.AuditID, "assistant", worker, "progress", "Resultado da tarefa", fmt.Sprintf("Resultado: %s\nPróximo: o coordenador verificará as evidências e as pendências.", result), map[string]any{"quest_id": q.ID, "state": state})
				mu.Lock()
				candidates += st.confirmed
				discarded += st.discarded
				lines = append(lines, q.ID+": "+result)
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	sess.TokensUsed = guard.TokensUsed()
	_ = e.store.UpdateAudit(*sess)
	return strings.Join(lines, "\n") + e.questBrief(sess.ID), candidates, discarded
}

func (e *Engine) syncQuestReviews(auditID string) {
	snap, err := e.store.GetAuditSnapshot(auditID)
	if err != nil {
		return
	}
	qs, err := e.store.ListQuests(auditID)
	if err != nil {
		return
	}
	for _, q := range qs {
		if q.Status != "evidence_ready" && q.Status != "validated" {
			continue
		}
		status := questReviewStatus(snap, q.ID)
		_ = e.store.ReviewQuest(auditID, q.ID, status)
	}
}

// A task is settled only when every direct finding has a valid terminal
// independent review. One approved finding cannot hide an outstanding sibling.
func questReviewStatus(snap graph.AuditSnapshot, questID string) string {
	total, validated, refuted := 0, 0, 0
	for _, n := range snap.ExplorationNodes {
		if n.Kind != "finding" || n.ParentID != questID {
			continue
		}
		total++
		if n.Status == "refuted_by_judge" && boolFromEvidence(n.Evidence, "judge_available") {
			refuted++
			continue
		}
		if n.Status == "confirmed" && boolFromEvidence(n.Evidence, "judge_available") && boolFromEvidence(n.Evidence, "judge_approved") {
			ok, _, _ := ValidatePoCExecutionBinding(snap, evidenceString(n.Evidence, "poc_run_id"), n.ParentID, evidenceString(n.Evidence, "file"), evidenceString(n.Evidence, "function"), n.Title)
			if ok {
				validated++
			}
		}
	}
	switch {
	case total == 0 || validated+refuted != total:
		return "evidence_ready"
	case validated > 0:
		return "validated"
	default:
		return "refuted"
	}
}

// Keep the existing tool signature so callers and saved conversations remain compatible.
func (e *Engine) toolSpawnWorkerSquad(ctx context.Context, sess *graph.AuditSession, goalID, dir string, args map[string]any, client *llm.Client, guard *ExecutionGuard) (string, int, int) {
	if err := e.enqueueSquad(*sess, goalID, dir, args); err != nil {
		return "Não foi possível criar tarefas: " + err.Error(), 0, 0
	}
	return e.runPendingQuests(ctx, sess, guard)
}
