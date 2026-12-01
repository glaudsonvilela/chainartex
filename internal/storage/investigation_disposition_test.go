package storage

import (
	"path/filepath"
	"testing"

	"chainartex/internal/graph"
)

func TestQuestDispositionAndRecoveryStayInSync(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "disposition.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.CreateAudit(graph.AuditSession{ID: "mission", Name: "fixture"}); err != nil {
		t.Fatal(err)
	}
	id, err := s.EnqueueQuest(graph.Quest{AuditID: "mission", TargetDir: "/fixture", Focus: "review"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ClaimQuest("mission", "first"); err != nil {
		t.Fatal(err)
	}
	if err = s.UpsertExplorationNode(graph.ExplorationNode{ID: id, AuditID: "mission", Kind: "intent", Status: "running", Evidence: map[string]any{"terminal_reason": "fixture"}}); err != nil {
		t.Fatal(err)
	}
	check := func(questStatus, intentStatus string) {
		t.Helper()
		qs, qerr := s.ListQuests("mission")
		if qerr != nil || len(qs) != 1 || qs[0].Status != questStatus {
			t.Fatalf("queue: %+v %v; want %s", qs, qerr, questStatus)
		}
		snap, serr := s.GetAuditSnapshot("mission")
		if serr != nil {
			t.Fatal(serr)
		}
		for _, n := range snap.ExplorationNodes {
			if n.ID == id {
				if n.Status != intentStatus || n.Evidence["terminal_reason"] != "fixture" {
					t.Fatalf("graph state/evidence: %+v; want %s", n, intentStatus)
				}
				return
			}
		}
		t.Fatal("intent missing")
	}
	if err = s.RecoverQuests("mission"); err != nil {
		t.Fatal(err)
	}
	check("queued", "queued")
	if _, err = s.ClaimQuest("mission", "second"); err != nil {
		t.Fatal(err)
	}
	if err = s.FinishQuest(id, "first", "refuted", "stale"); err == nil {
		t.Fatal("stale owner accepted")
	}
	check("investigating", "running")
	if err = s.FinishQuest(id, "second", "retryable", "interrupted"); err != nil {
		t.Fatal(err)
	}
	check("retryable", "unfinished_needs_reallocation")
	if err = s.ResolveQuest("mission", id, "retry", "operator requested review"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ClaimQuest("mission", "third"); err != nil {
		t.Fatal(err)
	}
	if err = s.FinishQuest(id, "third", "evidence_ready", "candidate awaiting review"); err != nil {
		t.Fatal(err)
	}
	check("evidence_ready", "evidence_ready")
	if err = s.ReviewQuest("mission", id, "validated"); err != nil {
		t.Fatal(err)
	}
	check("validated", "validated")
	if err = s.ReviewQuest("mission", id, "evidence_ready"); err != nil {
		t.Fatal(err)
	}
	check("evidence_ready", "evidence_ready")
	if err = s.ReviewQuest("other", id, "validated"); err == nil {
		t.Fatal("cross-mission review accepted")
	}
	check("evidence_ready", "evidence_ready")
	if err = s.ReviewQuest("mission", id, "invalid"); err == nil {
		t.Fatal("invalid review status accepted")
	}
	check("evidence_ready", "evidence_ready")
}
