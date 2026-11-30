package agent

import (
	"chainartex/internal/graph"
	"errors"
	"testing"
)

func TestFinishSnapshotFailureClosed(t *testing.T) {
	for _, hunt := range []bool{false, true} {
		ok, reason := verifyFinishSnapshot(func() (graph.AuditSnapshot, error) { return graph.AuditSnapshot{}, errors.New("unavailable") }, "", "done", "evidence", hunt)
		if ok || reason == "" {
			t.Fatal("snapshot failure accepted")
		}
	}
}
func TestFinishSnapshotStillVerifies(t *testing.T) {
	ok, _ := verifyFinishSnapshot(func() (graph.AuditSnapshot, error) { return graph.AuditSnapshot{}, nil }, "", "", "", false)
	if ok {
		t.Fatal("empty summary accepted")
	}
}
