package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"chainartex/internal/config"
	"chainartex/internal/graph"
	"chainartex/internal/llm"
	"chainartex/internal/storage"
)

func TestConcurrentRequestActivityIsIndependent(t *testing.T) {
	e := NewEngine(config.Config{}, nil)
	var wg sync.WaitGroup
	for _, id := range []string{"worker-a", "worker-b", "planner"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				e.recordLLMStatus("audit", llm.RequestStatus{ID: id, Stage: "receiving"})
				_ = e.LLMActivity("audit")
			}
		}(id)
	}
	wg.Wait()
	if len(e.LLMActivity("audit").Requests) != 3 {
		t.Fatal("workers overwrite each other")
	}
	e.recordLLMStatus("audit", llm.RequestStatus{ID: "worker-a", Stage: "succeeded"})
	e.recordLLMStatus("audit", llm.RequestStatus{ID: "worker-b", Stage: "cancelled"})
	e.recordLLMStatus("audit", llm.RequestStatus{ID: "planner", Stage: "failed", Reason: "idle_timeout"})
	a := e.LLMActivity("audit")
	if len(a.Requests) != 0 || a.LastFailure == nil || a.LastFailure.Reason != "idle_timeout" {
		t.Fatalf("terminal statuses not cleaned up: %+v", a)
	}
	if len(e.LLMActivity("another-audit").Requests) != 0 {
		t.Fatal("cross-audit activity")
	}
}

func TestPlannerDoesNotRestartExhaustedLLMAttempts(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "synthetic unavailability", 503)
	}))
	defer server.Close()
	store, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	target := t.TempDir()
	cfg := config.Config{LLMProvider: "openai", LLMModel: "fixture", LLMAPIKey: "fixture-key", LLMBaseURL: server.URL, WorkspaceDir: target}
	e := NewEngine(cfg, store)
	snap, err := e.RunAuditSync(context.Background(), StartAuditRequest{
		TargetPath: target, Objective: "Synthetic empty repository fixture", MaxTurns: 2, MaxTokenBudget: 10000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != llm.MaxAttempts || snap.Session.Status != graph.AuditFailed {
		t.Fatalf("unbounded outer retry / false completion: calls=%d status=%s", calls.Load(), snap.Session.Status)
	}
	activity := e.LLMActivity(snap.Session.ID)
	if activity.Active || len(activity.Requests) != 0 || activity.LastFailure == nil {
		t.Fatalf("stale activity after failure: %+v", activity)
	}
}

func TestResumedGuardPreservesUsageAndRemainingBudget(t *testing.T) {
	g := newExecutionGuardWithUsage(80, 1500000, 8, 143849)
	turns, before := g.BudgetRemaining()
	if turns != 72 || g.TokensUsed() != 143849 {
		t.Fatal("lost saved usage")
	}
	turn, tokens, ok := g.Consume(1, 100)
	if !ok || turn != 9 || tokens != 143949 {
		t.Fatalf("turn=%d tokens=%d ok=%v", turn, tokens, ok)
	}
	g.ConsumeWorkerStep(200)
	g.ConsumeVerificationTokens(300)
	if g.TokensUsed() != 144449 {
		t.Fatal("worker/verification usage lost")
	}
	remainingTurns, remainingExplore := g.BudgetRemaining()
	if remainingTurns != 71 || remainingExplore != before-300 || remainingExplore+g.VerificationBudgetRemaining()+g.TokensUsed() != 1500000 {
		t.Fatal("resume replenished or miscounted budget")
	}
	g = newExecutionGuardWithUsage(8, 100, 8, 100)
	turns, tokens = g.BudgetRemaining()
	if turns != 0 || tokens != 0 || g.VerificationBudgetRemaining() != 0 {
		t.Fatal("exhausted budget restored")
	}
}

func TestResumedMissionUsesSavedGraphAndSteering(t *testing.T) {
	var restored bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []llm.Message `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		context := fmt.Sprint(req.Messages)
		restored = strings.Contains(context, "SAVED_FACT_FIXTURE") && strings.Contains(context, "SAVED_HINT_FIXTURE")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"thought":"fixture","action":"finish","args":{"summary":"Fixture completed"}}`}}}, "usage": map[string]int{"total_tokens": 25}})
	}))
	defer server.Close()
	store, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	target := t.TempDir()
	cfg := config.Config{LLMProvider: "openai", LLMModel: "fixture", LLMAPIKey: "fixture-key", LLMBaseURL: server.URL, WorkspaceDir: target}
	e := NewEngine(cfg, store)
	sess := graph.AuditSession{ID: "resume-fixture", Objective: "Synthetic scope", TargetPath: target, Status: graph.AuditRunning, CurrentTurn: 10, TokensUsed: 159237, MaxTurns: 80, MaxTokenBudget: 1500000, LLMProvider: "openai", LLMModel: "fixture"}
	if err := store.CreateAudit(sess); err != nil {
		t.Fatal(err)
	}
	store.UpsertExplorationNode(graph.ExplorationNode{ID: "saved-node", AuditID: sess.ID, Kind: "fact", Title: "SAVED_FACT_FIXTURE"})
	store.AppendChatMessage(graph.ChatMessage{AuditID: sess.ID, Role: "user", Content: "SAVED_HINT_FIXTURE"})
	e.huntModes[sess.ID] = false
	e.runClosedLoop(context.Background(), sess)
	saved, err := store.GetAudit(sess.ID)
	if err != nil || !restored || saved.CurrentTurn != 11 || saved.TokensUsed != 159262 || saved.MaxTurns != 80 || saved.MaxTokenBudget != 1500000 {
		t.Fatalf("resume lost context/budget: restored=%v turn=%d tokens=%d err=%v", restored, saved.CurrentTurn, saved.TokensUsed, err)
	}
}
