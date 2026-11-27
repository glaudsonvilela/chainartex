package storage

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"chainartex/internal/graph"
)

func TestDeleteAuditCascadesAndPersists(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")
	target := filepath.Join(dir, "contract.sol")
	if err := os.WriteFile(target, []byte("contract Example {}"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	for _, id := range []string{"remove", "keep"} {
		if err := s.CreateAudit(graph.AuditSession{ID: id, Name: id, TargetPath: target, Status: graph.AuditCompleted}); err != nil {
			t.Fatal(err)
		}
		for _, err := range []error{
			s.UpsertAssetNode(graph.AssetNode{ID: id + "-asset", AuditID: id}),
			s.UpsertAssetEdge(graph.AssetEdge{ID: id + "-asset-edge", AuditID: id}),
			s.UpsertExplorationNode(graph.ExplorationNode{ID: id + "-finding", AuditID: id}),
			s.UpsertExplorationEdge(graph.ExplorationEdge{ID: id + "-exploration-edge", AuditID: id}),
		} {
			if err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.AppendChatMessage(graph.ChatMessage{AuditID: id, Content: "history"}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.AppendEvent(graph.AuditEvent{AuditID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeleteAudit("remove"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteAudit("remove"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("repeat delete: %v", err)
	}
	for _, table := range []string{"asset_nodes", "asset_edges", "exploration_nodes", "exploration_edges", "chat_messages", "events"} {
		var removed, kept int
		if err := s.db.QueryRow("SELECT count(*) FROM "+table+" WHERE audit_id = ?", "remove").Scan(&removed); err != nil {
			t.Fatal(err)
		}
		if err := s.db.QueryRow("SELECT count(*) FROM "+table+" WHERE audit_id = ?", "keep").Scan(&kept); err != nil {
			t.Fatal(err)
		}
		if removed != 0 || kept != 1 {
			t.Fatalf("%s: removed=%d kept=%d", table, removed, kept)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.ListAudits()
	if err != nil || len(list) != 1 || list[0].ID != "keep" {
		t.Fatalf("persisted list: %+v, %v", list, err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("target was removed: %v", err)
	}
}
