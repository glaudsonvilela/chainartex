package storage

import (
	"chainartex/internal/graph"
	"context"
	"fmt"
	"path/filepath"
	"testing"
)

func TestExplorationViewFailsOnInvalidEvidence(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "view.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CreateAudit(graph.AuditSession{ID: "fixture"}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertExplorationNode(graph.ExplorationNode{ID: "node", AuditID: "fixture", Evidence: map[string]any{"compiled": false}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExplorationView(context.Background(), "fixture"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE exploration_nodes SET evidence_json='broken json' WHERE id='node'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExplorationView(context.Background(), "fixture"); err == nil {
		t.Fatal("invalid evidence silently omitted")
	}
}

func TestExplorationViewDoesNotDependOnChatTables(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "no-chat.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CreateAudit(graph.AuditSession{ID: "fixture"}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertExplorationNode(graph.ExplorationNode{ID: "node", AuditID: "fixture"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DROP TABLE chat_messages`); err != nil {
		t.Fatal(err)
	}
	view, err := s.ExplorationView(context.Background(), "fixture")
	if err != nil || len(view.Nodes) != 1 {
		t.Fatalf("graph read depended on chat: %v", err)
	}
}

func TestExplorationViewConsistentDuringWrites(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "concurrent.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CreateAudit(graph.AuditSession{ID: "fixture"}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertExplorationNode(graph.ExplorationNode{ID: "node", AuditID: "fixture", Title: "0"}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertExplorationEdge(graph.ExplorationEdge{ID: "edge", AuditID: "fixture", FromID: "node", ToID: "node", Relation: "0"}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		for i := 1; i <= 100; i++ {
			tx, err := s.db.Begin()
			if err != nil {
				done <- err
				return
			}
			if _, err = tx.Exec(`UPDATE exploration_nodes SET title=? WHERE id='node'`, fmt.Sprint(i)); err != nil {
				tx.Rollback()
				done <- err
				return
			}
			if _, err = tx.Exec(`UPDATE exploration_edges SET relation=? WHERE id='edge'`, fmt.Sprint(i)); err != nil {
				tx.Rollback()
				done <- err
				return
			}
			if err = tx.Commit(); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	var readErr error
	for i := 0; i < 100; i++ {
		view, err := s.ExplorationView(context.Background(), "fixture")
		if err != nil {
			readErr = err
			break
		}
		if view.Nodes[0].Title != view.Edges[0].Relation {
			readErr = fmt.Errorf("mixed versions: %s/%s", view.Nodes[0].Title, view.Edges[0].Relation)
			break
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if readErr != nil {
		t.Fatal(readErr)
	}
}

func TestEvidenceSnapshotStrictAndIndependentOfChat(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "evidence.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.EvidenceSnapshot(context.Background(), "missing"); err == nil {
		t.Fatal("missing audit treated as empty successful evidence")
	}
	if err := s.CreateAudit(graph.AuditSession{ID: "fixture"}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertExplorationNode(graph.ExplorationNode{ID: "run", AuditID: "fixture", Evidence: map[string]any{"passed": true}}); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"chat_messages", "events"} {
		if _, err := s.db.Exec("DROP TABLE " + table); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := s.EvidenceSnapshot(context.Background(), "fixture")
	if err != nil || snap.Session.ID != "fixture" || len(snap.ExplorationNodes) != 1 || len(snap.Messages) != 0 || len(snap.Events) != 0 {
		t.Fatalf("graph snapshot depended on chats: %v", err)
	}
	// Valid-looking prefix followed by malformed evidence must not be partially used.
	if _, err := s.db.Exec(`UPDATE exploration_nodes SET evidence_json='{"compiled":true,"passed":true,broken}' WHERE id='run'`); err != nil {
		t.Fatal(err)
	}
	snap, err = s.EvidenceSnapshot(context.Background(), "fixture")
	if err == nil || len(snap.ExplorationNodes) != 0 {
		t.Fatal("partial malformed evidence escaped fail-closed reader")
	}
}
