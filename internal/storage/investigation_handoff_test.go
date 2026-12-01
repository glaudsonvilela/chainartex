package storage

import (
	"path/filepath"
	"testing"

	"chainartex/internal/graph"
)

func TestQuestHandoffTransaction(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "handoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range []string{"mission", "other"} {
		if err = s.CreateAudit(graph.AuditSession{ID: id, Name: id}); err != nil {
			t.Fatal(err)
		}
	}
	parentID, err := s.EnqueueQuest(graph.Quest{AuditID: "mission", TargetDir: "/repo", File: "A.sol", Focus: "parent", Role: "explorer"})
	if err != nil {
		t.Fatal(err)
	}
	parent, err := s.ClaimQuest("mission", "owner")
	if err != nil || parent.ID != parentID {
		t.Fatalf("claim: %+v %v", parent, err)
	}
	if err = s.UpsertExplorationNode(graph.ExplorationNode{ID: parentID, AuditID: "mission", Kind: "intent", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	child := graph.Quest{AuditID: "mission", TargetDir: "/repo", File: "A.sol", ParentID: parentID, Focus: "child", Role: "modeler"}
	foreign := child
	foreign.AuditID = "other"
	if err = s.FinishQuestWithHandoff(parentID, "owner", "foreign", foreign); err == nil {
		t.Fatal("foreign handoff accepted")
	}
	if err = s.FinishQuestWithHandoff(parentID, "stale-owner", "stale", child); err == nil {
		t.Fatal("stale owner accepted")
	}
	if qs, qerr := s.ListQuests("mission"); qerr != nil || len(qs) != 1 || qs[0].Status != "investigating" {
		t.Fatalf("failed handoff changed state: %+v %v", qs, qerr)
	}
	if err = s.FinishQuestWithHandoff(parentID, "owner", "handoff complete", child); err != nil {
		t.Fatal(err)
	}
	if err = s.FinishQuestWithHandoff(parentID, "owner", "replay", child); err == nil {
		t.Fatal("completed owner replay accepted")
	}
	qs, err := s.ListQuests("mission")
	if err != nil || len(qs) != 2 {
		t.Fatalf("expected exactly two tasks: %+v %v", qs, err)
	}
	for _, q := range qs {
		if q.ID == parentID && (q.Status != "handed_off" || q.Owner != "" || q.Result != "handoff complete") {
			t.Fatalf("bad parent: %+v", q)
		}
		if q.ID != parentID && (q.Status != "queued" || q.ParentID != parentID) {
			t.Fatalf("bad successor: %+v", q)
		}
	}
	snap, err := s.GetAuditSnapshot("mission")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range snap.ExplorationNodes {
		if n.ID == parentID && n.Status == "handed_off" {
			return
		}
	}
	t.Fatal("intent disposition not committed with handoff")
}

func TestQuestHandoffCollisionRollsBack(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "collision.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.CreateAudit(graph.AuditSession{ID: "mission", Name: "test"}); err != nil {
		t.Fatal(err)
	}
	parentID, err := s.EnqueueQuest(graph.Quest{AuditID: "mission", TargetDir: "/repo", Focus: "parent"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ClaimQuest("mission", "owner"); err != nil {
		t.Fatal(err)
	}
	child := graph.Quest{AuditID: "mission", TargetDir: "/repo", ParentID: parentID, Focus: "collision", Role: "modeler"}
	unrelated := child
	unrelated.ParentID = "other-parent"
	if _, err = s.EnqueueQuest(unrelated); err != nil {
		t.Fatal(err)
	}
	if err = s.FinishQuestWithHandoff(parentID, "owner", "handoff", child); err == nil {
		t.Fatal("unrelated successor accepted")
	}
	qs, err := s.ListQuests("mission")
	if err != nil || len(qs) != 2 {
		t.Fatalf("unexpected tasks: %+v %v", qs, err)
	}
	for _, q := range qs {
		if q.ID == parentID && (q.Status != "investigating" || q.Owner != "owner") {
			t.Fatalf("parent lost ownership: %+v", q)
		}
	}
}
