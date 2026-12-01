package storage

import (
	"path/filepath"
	"testing"

	"chainartex/internal/graph"
)

func TestQuestEventsPersistAndRemainMissionScoped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	for _, audit := range []string{"first", "second"} {
		if err = s.CreateAudit(graph.AuditSession{ID: audit, Name: audit}); err != nil {
			t.Fatal(err)
		}
	}
	q := graph.Quest{AuditID: "first", TargetDir: "/fixture", Focus: "review"}
	id, err := s.EnqueueQuest(q)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnqueueQuest(q); err != nil {
		t.Fatal(err)
	}
	q.AuditID = "second"
	if _, err = s.EnqueueQuest(q); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ClaimQuest("first", "worker"); err != nil {
		t.Fatal(err)
	}
	if err = s.FinishQuest(id, "stale", "refuted", "must not appear"); err == nil {
		t.Fatal("stale owner accepted")
	}
	if err = s.FinishQuest(id, "worker", "evidence_ready", "awaiting review"); err != nil {
		t.Fatal(err)
	}
	if err = s.ReviewQuest("first", id, "validated"); err != nil {
		t.Fatal(err)
	}
	if err = s.ReviewQuest("first", id, "validated"); err != nil {
		t.Fatal(err)
	}
	if err = s.ReviewQuest("first", id, "evidence_ready"); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	events, err := s.ListQuestEvents("first", 100)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"evidence_ready", "validated", "evidence_ready", "investigating", "queued"}
	if len(events) != len(want) {
		t.Fatalf("history length: got %d want %d: %+v", len(events), len(want), events)
	}
	for i, e := range events {
		if e.QuestID != id || e.Status != want[i] || e.RecordedAt == "" {
			t.Fatalf("unexpected event: %+v", e)
		}
		if i+1 < len(events) && (e.Sequence <= events[i+1].Sequence || e.PreviousStatus != events[i+1].Status) {
			t.Fatalf("history order or predecessor mismatch: %+v", events)
		}
	}
	if events[0].Kind != "transition" || events[len(events)-1].Kind != "created" {
		t.Fatalf("incorrect event kinds: %+v", events)
	}
	other, err := s.ListQuestEvents("second", 100)
	if err != nil || len(other) != 1 || other[0].QuestID == id {
		t.Fatalf("history scope failure: %+v %v", other, err)
	}
	limited, err := s.ListQuestEvents("first", 2)
	if err != nil || len(limited) != 2 || limited[0].Sequence != events[0].Sequence {
		t.Fatalf("bounded history failure: %+v %v", limited, err)
	}
}
