package graph

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestGraphContextPreservesProofDependenciesAndSource(t *testing.T) {
	now := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	old := now.Add(-24 * time.Hour)
	view := ExplorationView{}
	for i := 0; i < 1000; i++ {
		view.Nodes = append(view.Nodes, ExplorationNode{ID: fmt.Sprintf("cold-%04d", i), Kind: "fact", Status: "closed", Title: "Completed fixture observation", Description: strings.Repeat("fixture detail ", 200), UpdatedAt: old})
	}
	view.Nodes = append(view.Nodes, ExplorationNode{ID: "pending", Kind: "hypothesis", Status: "unfinished_needs_reallocation", ParentID: "parent", UpdatedAt: old}, ExplorationNode{ID: "finding", Kind: "finding", Status: "refuted_by_judge", Evidence: map[string]any{"poc_run_id": "proof"}, UpdatedAt: old}, ExplorationNode{ID: "proof", Kind: "fact", Status: "closed", UpdatedAt: old}, ExplorationNode{ID: "parent", Kind: "intent", Status: "closed", UpdatedAt: old}, ExplorationNode{ID: "support", Kind: "fact", Status: "closed", UpdatedAt: old})
	view.Edges = []ExplorationEdge{{ID: "link", FromID: "support", ToID: "finding", Relation: "supports"}}
	before, _ := json.Marshal(view)
	compact, err := view.ProjectContext(now, 12000)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(compact)
	after, _ := json.Marshal(view)
	if string(before) != string(after) {
		t.Fatal("projection changed original evidence")
	}
	if len(encoded) > 12000 || compact.OmittedNodes == 0 || compact.ColdNodes != 1000 || compact.OmittedPriorityNodes != 0 {
		t.Fatalf("unexpected counts: %+v", compact)
	}
	have := map[string]bool{}
	for _, n := range compact.Nodes {
		if n.Priority {
			have[n.ID] = true
		}
	}
	for _, id := range []string{"pending", "finding", "proof", "parent", "support"} {
		if !have[id] {
			t.Fatalf("lost dependency %s", id)
		}
	}
	t.Logf("synthetic graph: source_json_bytes=%d projected_json_bytes=%d nodes=%d omitted=%d", len(before), len(encoded), len(view.Nodes), compact.OmittedNodes)
}

func TestGraphContextReportsOverflowAndStableRevision(t *testing.T) {
	now := time.Now()
	v := ExplorationView{}
	for i := 0; i < 100; i++ {
		v.Nodes = append(v.Nodes, ExplorationNode{ID: fmt.Sprint(i), Kind: "hypothesis", Status: "unknown-new-state", Title: strings.Repeat("ç", 100)})
	}
	c, err := v.ProjectContext(now, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if c.OmittedPriorityNodes == 0 || c.OmittedNodes != c.OmittedPriorityNodes {
		t.Fatal("priority overflow was hidden")
	}
	original, _ := v.Revision()
	for i, j := 0, len(v.Nodes)-1; i < j; i, j = i+1, j-1 {
		v.Nodes[i], v.Nodes[j] = v.Nodes[j], v.Nodes[i]
	}
	reversed, _ := v.Revision()
	if original != reversed {
		t.Fatal("revision depends on query order")
	}
	v.Nodes[0].Status = "discarded"
	changed, _ := v.Revision()
	if changed == original {
		t.Fatal("revision missed evidence change")
	}
}

func TestGraphContextCyclesAndFreshTerminalNodes(t *testing.T) {
	now := time.Now()
	v := ExplorationView{Nodes: []ExplorationNode{{ID: "a", ParentID: "b", Status: "running"}, {ID: "b", ParentID: "a", Status: "closed", UpdatedAt: now.Add(-2 * time.Hour)}, {ID: "fresh", Status: "closed", UpdatedAt: now}}}
	c, err := v.ProjectContext(now, 12000)
	if err != nil {
		t.Fatal(err)
	}
	if c.ColdNodes != 0 || len(c.Nodes) != 3 {
		t.Fatal("dependency cycle/fresh terminal record lost")
	}
}
