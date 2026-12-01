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
	defer func() {
		if s != nil {
			_ = s.Close()
		}
	}()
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

func TestQuestEventsLegacyMigrationRecordsBaselineOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if s != nil {
			_ = s.Close()
		}
	}()
	if err = s.CreateAudit(graph.AuditSession{ID: "legacy", Name: "legacy"}); err != nil {
		t.Fatal(err)
	}
	id, err := s.EnqueueQuest(graph.Quest{AuditID: "legacy", TargetDir: "/fixture", Focus: "legacy state"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ClaimQuest("legacy", "old-owner"); err != nil {
		t.Fatal(err)
	}
	if err = s.FinishQuest(id, "old-owner", "retryable", "stored result"); err != nil {
		t.Fatal(err)
	}
	// Simulate a database that predates the history table.
	if _, err = s.db.Exec(`DROP TRIGGER campaign_quest_created; DROP TRIGGER campaign_quest_transition; DROP TABLE campaign_quest_events;`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err = s.Close(); err != nil {
			t.Fatal(err)
		}
		s, err = Open(path)
		if err != nil {
			t.Fatal(err)
		}
		events, err := s.ListQuestEvents("legacy", 100)
		if err != nil || len(events) != 1 {
			t.Fatalf("migration history: %+v %v", events, err)
		}
		e := events[0]
		if e.Kind != "baseline" || e.PreviousStatus != "" || e.Status != "retryable" || e.QuestID != id || e.Result != "stored result" {
			t.Fatalf("baseline invented or lost state: %+v", e)
		}
	}
}

func TestQuestEventsMetricsDoNotInferUnobservedClaims(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, audit := range []string{"a", "b"} {
		if err = s.CreateAudit(graph.AuditSession{ID: audit, Name: audit}); err != nil {
			t.Fatal(err)
		}
	}
	id, err := s.EnqueueQuest(graph.Quest{AuditID: "a", TargetDir: "/fixture", Focus: "one"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnqueueQuest(graph.Quest{AuditID: "b", TargetDir: "/fixture", Focus: "two"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ClaimQuest("a", "first"); err != nil {
		t.Fatal(err)
	}
	if err = s.RecoverQuests("a"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ClaimQuest("a", "second"); err != nil {
		t.Fatal(err)
	}
	if err = s.FinishQuest(id, "second", "retryable", "paused"); err != nil {
		t.Fatal(err)
	}
	if err = s.ResolveQuest("a", id, "retry", "operator requested retry"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ClaimQuest("a", "third"); err != nil {
		t.Fatal(err)
	}
	if err = s.FinishQuest(id, "third", "evidence_ready", "awaiting review"); err != nil {
		t.Fatal(err)
	}
	if err = s.ReviewQuest("a", id, "validated"); err != nil {
		t.Fatal(err)
	}
	if err = s.ReviewQuest("a", id, "evidence_ready"); err != nil {
		t.Fatal(err)
	}
	metrics, err := s.QuestHistoryMetrics("a")
	if err != nil {
		t.Fatal(err)
	}
	want := graph.QuestHistoryMetrics{Events: 10, Created: 1, Claims: 3, Released: 2, Recovered: 1, ReturnedIncomplete: 1, ReviewRevocations: 1}
	if metrics != want {
		t.Fatalf("metrics: got %+v want %+v", metrics, want)
	}
	other, err := s.QuestHistoryMetrics("b")
	if err != nil || other.Events != 1 || other.Created != 1 || other.Claims != 0 {
		t.Fatalf("mission scope: %+v %v", other, err)
	}
	if _, err = s.db.Exec(`UPDATE campaign_quest_events SET event_kind='baseline' WHERE quest_id=? AND event_kind='created'`, id); err != nil {
		t.Fatal(err)
	}
	metrics, err = s.QuestHistoryMetrics("a")
	if err != nil || metrics.Created != 0 || metrics.LegacyBaselines != 1 || metrics.Claims != 3 {
		t.Fatalf("baseline accounting: %+v %v", metrics, err)
	}
}
