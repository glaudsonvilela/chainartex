package agent

import (
	"chainartex/internal/config"
	"chainartex/internal/graph"
	"chainartex/internal/storage"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestNormaJournalCrashBlocksMutationAndFinish(t *testing.T) {
	root := t.TempDir()
	db := filepath.Join(t.TempDir(), "journal.sqlite")
	s, err := storage.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sess := graph.AuditSession{ID: "fixture", TargetPath: root, Status: graph.AuditRunning}
	if err := s.CreateAudit(sess); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(config.Config{}, s)
	args := map[string]any{"title": "fixture", "description": "local evidence"}
	// Simulate a process failure after the domain side effect but before durable result.
	dispatched := 0
	func() {
		defer func() {
			if recover() == nil {
				t.Error("expected simulated interruption")
			}
		}()
		e.journalLocalTool(context.Background(), &sess, root, "worker-a", "call-a", "emit_fact", args, "settled", func(context.Context, plannerStep) (string, bool) { dispatched++; panic("simulated crash") })
	}()
	_, _ = s.MarkInterruptedCheckpoints(sess.ID)
	for _, action := range []string{"emit_fact", "finish"} {
		result, done, err := e.journalLocalTool(context.Background(), &sess, root, "new-attempt", "new-call", action, args, "settled", func(context.Context, plannerStep) (string, bool) { dispatched++; return "should not execute", true })
		if err != nil || !result.IsError || done {
			t.Fatalf("action %s: err=%v done=%v result=%s", action, err, done, result.Flatten())
		}
	}
	if dispatched != 1 {
		t.Fatalf("replayed %d times", dispatched)
	}
	if e.RecoverInterruptedAudits(context.Background()) != 1 {
		t.Fatal("mission not recovered conservatively")
	}
	snap, err := s.GetAuditSnapshot(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Session.Status != graph.AuditPaused || e.ActiveMissionCount() != 0 {
		t.Fatal("uncertain mission restarted")
	}
}

func TestNormaJournalPreservesStructuredResult(t *testing.T) {
	root := t.TempDir()
	s, err := storage.Open(filepath.Join(t.TempDir(), "journal.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sess := graph.AuditSession{ID: "fixture", TargetPath: root, Status: graph.AuditRunning}
	if err := s.CreateAudit(sess); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(config.Config{}, s)
	result, _, err := e.journalLocalTool(context.Background(), &sess, root, "prover", "call", "test_hypothesis_foundry", map[string]any{}, "settled", func(_ context.Context, step plannerStep) (string, bool) {
		step.sandboxOutcome(false, false)
		return "compiler unavailable", false
	})
	if err != nil || !result.IsError {
		t.Fatalf("error result lost: %v", err)
	}
	cps, err := s.ListCheckpoints(sess.ID)
	if err != nil || len(cps) != 1 {
		t.Fatal("checkpoint missing")
	}
	var saved map[string]any
	if err := json.Unmarshal([]byte(cps[0].ResultSummary), &saved); err != nil {
		t.Fatal(err)
	}
	if saved["execution_status"] != "failed" || saved["code"] != "compilation_or_preparation_failed" {
		t.Fatalf("%v", saved)
	}
}
