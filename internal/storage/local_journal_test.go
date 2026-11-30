package storage

import (
	"chainartex/internal/graph"
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

func TestLocalJournalAtomicClaimAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateAudit(graph.AuditSession{ID: "fixture", Status: graph.AuditRunning}); err != nil {
		t.Fatal(err)
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := s.ClaimLocalCheckpoint(context.Background(), "fixture", 1, "record_evidence", string(rune('a'+i)), "same-operation", true)
			if err == nil {
				wins.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("%d admissions, want 1", wins.Load())
	}
	if _, err := s.MarkInterruptedCheckpoints("fixture"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.ClaimLocalCheckpoint(context.Background(), "fixture", 2, "record_evidence", "new-call", "same-operation", true); err == nil {
		t.Fatal("interrupted write replayed")
	}
	if _, err := s.ClaimLocalCheckpoint(context.Background(), "fixture", 2, "read_code", "read-1", "read-identity", false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimLocalCheckpoint(context.Background(), "fixture", 2, "read_code", "read-2", "read-identity", false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimLocalCheckpoint(context.Background(), "fixture", 2, "read_code", "read-2", "read-identity", false); err == nil {
		t.Fatal("duplicate call key admitted")
	}
}
