package storage

import (
	"context"
	"path/filepath"
	"testing"

	"chainartex/internal/graph"
)

func TestQuestEventsCampaignSnapshot(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "campaign_snapshot.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, audit := range []string{"one", "two"} {
		if err = s.CreateAudit(graph.AuditSession{ID: audit, Name: audit}); err != nil {
			t.Fatal(err)
		}
	}
	id, err := s.EnqueueQuest(graph.Quest{AuditID: "one", TargetDir: "/fixture", Focus: "first"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnqueueQuest(graph.Quest{AuditID: "two", TargetDir: "/fixture", Focus: "second"}); err != nil {
		t.Fatal(err)
	}
	if err = s.UpsertExplorationNode(graph.ExplorationNode{ID: id, AuditID: "one", Kind: "intent", Status: "queued"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ClaimQuest("one", "owner"); err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.CampaignSnapshot(context.Background(), "one", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Quests) != 1 || len(snapshot.Events) != 1 || len(snapshot.Graph.ExplorationNodes) != 1 {
		t.Fatalf("scope or page mismatch: %+v", snapshot)
	}
	q, ev, n := snapshot.Quests[0], snapshot.Events[0], snapshot.Graph.ExplorationNodes[0]
	if q.ID != id || n.ID != id || ev.QuestID != id || q.Status != "investigating" || ev.Status != q.Status || n.Status != "running" {
		t.Fatalf("inconsistent campaign: %+v", snapshot)
	}
	if snapshot.Metrics.Events != 2 || snapshot.Metrics.Claims != 1 {
		t.Fatalf("metrics must include unpaged history: %+v", snapshot.Metrics)
	}
	if _, err = s.CampaignSnapshot(context.Background(), "unknown", 1); err == nil {
		t.Fatal("unknown mission silently treated as empty")
	}
	if _, err = s.db.Exec(`UPDATE exploration_nodes SET evidence_json='invalid json' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if broken, err := s.CampaignSnapshot(context.Background(), "one", 1); err == nil || len(broken.Quests) != 0 {
		t.Fatalf("invalid graph accepted or partial data returned: %+v %v", broken, err)
	}
}
