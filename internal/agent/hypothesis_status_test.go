package agent

import (
	"testing"

	"chainartex/internal/graph"
)

func TestHypothesisStatusSeparatesOpenWorkAndReview(t *testing.T) {
	var snap graph.AuditSnapshot
	snap.Session.ID = "mission"
	snap.ExplorationNodes = []graph.ExplorationNode{
		{ID: "h1", AuditID: "mission", Kind: "hypothesis", Status: "confirmed"},
		{ID: "h2", AuditID: "mission", Kind: "hypothesis", Status: "open"},
		{ID: "h3", AuditID: "mission", Kind: "hypothesis", Status: "open"},
		{ID: "h4", AuditID: "mission", Kind: "hypothesis", Status: "open"},
		{ID: "h5", AuditID: "mission", Kind: "hypothesis", Status: "confirmed"},
		{ID: "h6", AuditID: "mission", Kind: "hypothesis", Status: "open"},
		{ID: "foreign", AuditID: "other", Kind: "hypothesis"},
		{ID: "f1", AuditID: "mission", ParentID: "q1", Kind: "finding"},
		{ID: "f2", AuditID: "mission", ParentID: "h2", Kind: "finding", Status: "confirmed"},
		{ID: "d3", AuditID: "mission", ParentID: "h3", Kind: "discarded"},
		{ID: "f4", AuditID: "mission", ParentID: "h4", Kind: "finding", Status: "refuted_by_judge", Evidence: map[string]any{"judge_available": true}},
		{ID: "f5", AuditID: "other", ParentID: "h5", Kind: "finding"},
	}
	quests := []graph.Quest{
		{ID: "q1", AuditID: "mission", ParentID: "h1", Status: "investigating"},
		{ID: "q6", AuditID: "mission", ParentID: "h6", Status: "deferred"},
		{ID: "q5", AuditID: "other", ParentID: "h5", Status: "queued"},
	}
	rows := hypothesisStatuses(snap, quests)
	if len(rows) != 6 {
		t.Fatalf("unexpected hypotheses: %+v", rows)
	}
	want := []string{"open", "awaiting_review", "discard_reported", "review_recorded", "open", "limitations_recorded"}
	for i, state := range want {
		if rows[i].State != state {
			t.Errorf("hypothesis %s: got %s, want %s", rows[i].ID, rows[i].State, state)
		}
	}
	if rows[0].OpenTasks != 1 || rows[0].Candidates != 1 || rows[0].RecordedStatus != "confirmed" {
		t.Fatalf("open work or raw status lost: %+v", rows[0])
	}
	if rows[4].RelatedTasks != 0 || rows[4].Candidates != 0 {
		t.Fatalf("foreign work leaked: %+v", rows[4])
	}
}
