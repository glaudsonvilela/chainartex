package storage

import (
	"chainartex/internal/graph"
	"database/sql"
	"path/filepath"
	"sync"
	"testing"
)

func TestQuestQueueConcurrentRecoveryAndDeferral(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quests.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.CreateAudit(graph.AuditSession{ID: "mission", Name: "test"}); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for i := 0; i < 9; i++ {
		q := graph.Quest{AuditID: "mission", TargetDir: "/repo", Focus: string(rune('A' + i)), Title: "investigate"}
		id, err := s.EnqueueQuest(q)
		if err != nil {
			t.Fatal(err)
		}
		ids[id] = true
		id2, err := s.EnqueueQuest(q)
		if err != nil || id != id2 {
			t.Fatal("deduplication failed")
		}
	}
	var mu sync.Mutex
	seen := map[string]bool{}
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				q, err := s.ClaimQuest("mission", "run1")
				if err == sql.ErrNoRows {
					return
				}
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				if seen[q.ID] {
					t.Error("double claim")
				}
				seen[q.ID] = true
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(seen) != 9 {
		t.Fatalf("lost queued work: %d", len(seen))
	}
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.RecoverQuests("mission"); err != nil {
		t.Fatal(err)
	}
	q, err := s.ClaimQuest("mission", "run2")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.FinishQuest(q.ID, "run1", "refuted", "stale result"); err == nil {
		t.Fatal("stale owner accepted")
	}
	if err = s.FinishQuest(q.ID, "run2", "retryable", "missing dependency"); err != nil {
		t.Fatal(err)
	}
	if err = s.ResolveQuest("mission", q.ID, "defer", ""); err == nil {
		t.Fatal("silent deferral accepted")
	}
	if err = s.ResolveQuest("mission", q.ID, "defer", "RPC unavailable; coverage incomplete"); err != nil {
		t.Fatal(err)
	}
	if err = s.ResolveQuest("mission", q.ID, "retry", "RPC restored; repeat exact test"); err != nil {
		t.Fatal(err)
	}
	qs, err := s.ListQuests("mission")
	if err != nil || len(qs) != 9 {
		t.Fatal("recovery lost work")
	}
}
