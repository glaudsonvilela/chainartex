package agent

import (
	"errors"
	"path/filepath"
	"testing"

	"chainartex/internal/config"
	"chainartex/internal/graph"
	"chainartex/internal/storage"
)

func TestDeleteAuditProtectsActiveRunAndAllowsStaleSession(t *testing.T) {
	s, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	e := NewEngine(config.Config{}, s)
	if err := s.CreateAudit(graph.AuditSession{ID: "active", Status: graph.AuditCompleted}); err != nil {
		t.Fatal(err)
	}
	// The status may already be completed while the run still writes its final events.
	e.activeRuns["active"] = true
	if err := e.DeleteAudit("active"); !errors.Is(err, ErrAuditActive) {
		t.Fatalf("active deletion: %v", err)
	}
	if _, err := s.GetAudit("active"); err != nil {
		t.Fatalf("active session removed: %v", err)
	}
	// A saved running status does not mean a process survived a server restart.
	if err := s.CreateAudit(graph.AuditSession{ID: "stale", Status: graph.AuditRunning}); err != nil {
		t.Fatal(err)
	}
	if err := e.DeleteAudit("stale"); err != nil {
		t.Fatalf("stale deletion: %v", err)
	}
}
