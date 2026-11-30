package agent

import (
	"chainartex/internal/config"
	"chainartex/internal/graph"
	"chainartex/internal/llm"
	"chainartex/internal/storage"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestLocalEvaluationUsesUnifiedLoopWithoutProductionTools(t *testing.T) {
	root := t.TempDir()
	store, err := storage.Open(filepath.Join(root, "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	calls, toolCalls := 0, 0
	profile := LocalEvaluation{Root: root, Prompt: "only local evaluation", Infer: func(ctx context.Context, history []llm.Message) (llm.Response, error) {
		if history[0].Content != "only local evaluation" {
			t.Fatal("production prompt leaked")
		}
		calls++
		action := "search_web"
		if calls == 2 {
			action = "finish"
		}
		raw, _ := json.Marshal(map[string]any{"thought": "local test", "action": action, "args": map[string]any{}})
		return llm.Response{Content: string(raw), TokensUsed: 10}, nil
	}, Tool: func(ctx context.Context, action string, args map[string]any) (string, bool) {
		toolCalls++
		return "local evaluator response", action == "finish"
	}}
	engine, err := NewLocalEvaluationEngine(config.Config{MaxTurns: 3, MaxTokenBudget: 10000, WorkspaceDir: root}, store, profile)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := engine.RunAuditSync(context.Background(), StartAuditRequest{Name: "case", TargetPath: root, Objective: "local"})
	if err != nil || snap.Session.Status != graph.AuditCompleted || calls != 2 || toolCalls != 2 {
		t.Fatal(snap.Session, err, calls, toolCalls)
	}
	if snap.Session.HuntMode {
		t.Fatal("unbounded hunt enabled")
	}
	if _, err := engine.RunAuditSync(context.Background(), StartAuditRequest{TargetPath: "0x1111111111111111111111111111111111111111"}); err == nil {
		t.Fatal("external target accepted")
	}
}
func TestLocalEvaluationBudgetCannotBecomeCompletion(t *testing.T) {
	root := t.TempDir()
	store, err := storage.Open(filepath.Join(root, "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	engine, err := NewLocalEvaluationEngine(config.Config{MaxTurns: 1, MaxTokenBudget: 10000, WorkspaceDir: root}, store, LocalEvaluation{Root: root, Prompt: "local", Infer: func(context.Context, []llm.Message) (llm.Response, error) {
		return llm.Response{Content: `{"thought":"","action":"read_code","args":{}}`, TokensUsed: 10}, nil
	}, Tool: func(context.Context, string, map[string]any) (string, bool) { return "not done", false }})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := engine.RunAuditSync(context.Background(), StartAuditRequest{TargetPath: root, Objective: "local"})
	if err != nil || snap.Session.Status != graph.AuditPaused {
		t.Fatal(snap.Session, err)
	}
}
