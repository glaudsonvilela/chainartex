package agent

import (
	"chainartex/internal/config"
	"chainartex/internal/graph"
	"chainartex/internal/llm"
	"chainartex/internal/storage"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGraphPageReassemblesExactUnicodeEvidence(t *testing.T) {
	node := graph.ExplorationNode{ID: "fixture", Description: strings.Repeat("evidência 🧪\n", 300), Evidence: map[string]any{"trace": strings.Repeat("\"error\"\n", 700), "compiled": false, "passed": false}}
	v := graph.ExplorationView{Nodes: []graph.ExplorationNode{node}}
	expected, _ := json.Marshal(node)
	revision, _ := v.Revision()
	offset := 0
	var rebuilt strings.Builder
	for {
		raw, err := graphPage(v, "node", "fixture", revision, offset, 137)
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) > 12000 {
			t.Fatal("page exceeds Norma output cap")
		}
		var page struct {
			Data string `json:"data"`
			Next *int   `json:"next_offset"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			t.Fatal(err)
		}
		rebuilt.WriteString(page.Data)
		if page.Next == nil {
			break
		}
		if *page.Next <= offset {
			t.Fatal("pagination made no progress")
		}
		offset = *page.Next
	}
	if rebuilt.String() != string(expected) {
		t.Fatal("evidence changed during pagination")
	}
	if _, err := graphPage(v, "node", "fixture", "", 1, 10); err == nil {
		t.Fatal("page without revision accepted")
	}
	v.Nodes[0].Status = "refuted"
	if _, err := graphPage(v, "node", "fixture", revision, 0, 10); err == nil {
		t.Fatal("mixed revisions accepted")
	}
}

func TestLocalGraphToolIsolationAndNoWrites(t *testing.T) {
	s, err := storage.Open(filepath.Join(t.TempDir(), "graph.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range []string{"one", "two"} {
		if err := s.CreateAudit(graph.AuditSession{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	n := graph.ExplorationNode{ID: "private-node", AuditID: "two", Kind: "finding", Status: "candidate", Evidence: map[string]any{"compiled": false}}
	if err := s.UpsertExplorationNode(n); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(config.Config{}, s)
	var outcome toolOutcome
	obs := e.readLocalGraph(context.Background(), "one", plannerStep{Outcome: &outcome, Args: map[string]any{"view": "node", "id": "private-node"}})
	if outcome.Status != "failed" || strings.Contains(obs, "candidate") {
		t.Fatal("cross-mission record exposed")
	}
	before, err := s.ExplorationView(context.Background(), "two")
	if err != nil {
		t.Fatal(err)
	}
	revision, _ := before.Revision()
	obs = e.readLocalGraph(context.Background(), "two", plannerStep{Outcome: &outcome, Args: map[string]any{"view": "node", "id": "private-node"}})
	if outcome.Status != "succeeded" || !strings.Contains(obs, "candidate") {
		t.Fatal("stored candidate missing")
	}
	after, err := s.ExplorationView(context.Background(), "two")
	if err != nil {
		t.Fatal(err)
	}
	afterRevision, _ := after.Revision()
	if revision != afterRevision {
		t.Fatal("read tool changed graph")
	}
}

func TestGraphIndexAndEdgesPagination(t *testing.T) {
	v := graph.ExplorationView{Nodes: []graph.ExplorationNode{{ID: "a"}, {ID: "b"}}, Edges: []graph.ExplorationEdge{{ID: "e1", FromID: "a", ToID: "b", Relation: "verifies"}, {ID: "e2", FromID: "b", ToID: "a", Relation: "supports"}}}
	revision, _ := v.Revision()
	for _, kind := range []string{"index", "edges"} {
		raw, err := graphPage(v, kind, "", revision, 0, 1)
		if err != nil {
			t.Fatal(err)
		}
		var page struct {
			Records []json.RawMessage `json:"records"`
			Next    int               `json:"next_offset"`
			Total   int               `json:"total"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			t.Fatal(err)
		}
		if len(page.Records) != 1 || page.Next != 1 || page.Total != 2 {
			t.Fatalf("%s", raw)
		}
		raw, err = graphPage(v, kind, "", revision, 1, 1)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"next_offset":null`) {
			t.Fatal("last page not marked")
		}
	}
}

func TestNormaPlannerRetrievesColdGraphRecord(t *testing.T) {
	root := t.TempDir()
	store, err := storage.Open(filepath.Join(t.TempDir(), "local.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sess := graph.AuditSession{ID: "projection-fixture", TargetPath: root, Status: graph.AuditRunning, MaxTurns: 5, MaxTokenBudget: 10000}
	if err := store.CreateAudit(sess); err != nil {
		t.Fatal(err)
	}
	marker := "SYNTHETIC_EVIDENCE_RETRIEVED"
	if err := store.UpsertExplorationNode(graph.ExplorationNode{ID: "cold-record", AuditID: sess.ID, Kind: "fact", Status: "closed", Title: "Old fixture", Description: marker}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	retrieved := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var req struct {
			Messages []struct{ Role, Content string }
			Tools    []any
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if calls == 1 {
			for _, m := range req.Messages {
				if strings.Contains(m.Content, marker) {
					t.Error("full evidence leaked into compact prompt")
				}
			}
			w.Write([]byte(`{"choices":[{"message":{"tool_calls":[{"id":"retrieve","type":"function","function":{"name":"read_local_graph","arguments":"{\"view\":\"node\",\"id\":\"cold-record\"}"}}]}}],"usage":{"total_tokens":10}}`))
			return
		}
		for _, m := range req.Messages {
			if m.Role == "tool" && strings.Contains(m.Content, marker) {
				retrieved = true
			}
		}
		w.Write([]byte(`{"choices":[{"message":{"tool_calls":[{"id":"finish","type":"function","function":{"name":"finish","arguments":"{\"summary\":\"fixture read only\"}"}}]}}],"usage":{"total_tokens":10}}`))
	}))
	defer server.Close()
	e := NewEngine(config.Config{WorkspaceDir: t.TempDir()}, store)
	result, err := e.runNormaLocalPlanner(context.Background(), &sess, root, llm.NewClient("openai", server.URL, "fixture-key", "fixture-model"), NewExecutionGuard(5, 10000), nil, func(_ context.Context, step plannerStep, _ string) (string, bool) {
		if step.Action != "finish" {
			t.Error("graph lookup fell through domain dispatcher")
		}
		return "done", true
	})
	if err != nil || result.Reason != "completed" || !retrieved || calls != 2 {
		t.Fatalf("err=%v reason=%s retrieved=%v calls=%d", err, result.Reason, retrieved, calls)
	}
}

func TestGraphPagesFitWrappedToolOutput(t *testing.T) {
	view := graph.ExplorationView{}
	for i := 0; i < 30; i++ {
		view.Nodes = append(view.Nodes, graph.ExplorationNode{ID: fmt.Sprint(i), Title: strings.Repeat("\"\\\t", 100), Description: strings.Repeat("🧪\"\\\t", 500)})
	}
	for _, kind := range []string{"index", "node"} {
		raw, err := graphPage(view, kind, "0", "", 0, 1000)
		if err != nil {
			t.Fatal(err)
		}
		envelope := toolOutcome{Status: "succeeded"}.result(string(raw), "mission_settled", false)
		if len(envelope.Flatten()) > 11000 {
			t.Fatalf("%s wrapped response risks truncation: %d bytes", kind, len(envelope.Flatten()))
		}
	}
}

func TestAssetGraphRemainsRetrievable(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "assets.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateAudit(graph.AuditSession{ID: "fixture"}); err != nil {
		t.Fatal(err)
	}
	asset := graph.AssetNode{ID: "contract", AuditID: "fixture", Type: "contract", Name: "LocalFixture", FilePath: "Fixture.sol", Metadata: map[string]any{"compiler": "0.8.20", "abi": strings.Repeat("fixture", 500)}}
	if err := store.UpsertAssetNode(asset); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertAssetEdge(graph.AssetEdge{ID: "asset-link", AuditID: "fixture", SourceID: "contract", TargetID: "contract", Relation: "fixture-relation"}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertExplorationNode(graph.ExplorationNode{ID: "hypothesis", AuditID: "fixture", AnchorAssetID: "contract", Status: "pending"}); err != nil {
		t.Fatal(err)
	}
	view, err := store.ExplorationView(context.Background(), "fixture")
	if err != nil {
		t.Fatal(err)
	}
	projection, err := view.ProjectContext(time.Now(), 12000)
	if err != nil {
		t.Fatal(err)
	}
	if projection.TotalAssets != 1 || projection.TotalAssetEdges != 1 || projection.Nodes[0].AnchorAssetID != "contract" {
		t.Fatal("asset binding disappeared")
	}
	revision, _ := view.Revision()
	offset := 0
	var rebuilt strings.Builder
	for {
		raw, err := graphPage(view, "asset", "contract", revision, offset, 500)
		if err != nil {
			t.Fatal(err)
		}
		var page struct {
			Data string `json:"data"`
			Next *int   `json:"next_offset"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			t.Fatal(err)
		}
		rebuilt.WriteString(page.Data)
		if page.Next == nil {
			break
		}
		offset = *page.Next
	}
	want, _ := json.Marshal(asset)
	if rebuilt.String() != string(want) {
		t.Fatal("asset metadata changed")
	}
	raw, err := graphPage(view, "asset_edges", "contract", revision, 0, 10)
	if err != nil || !strings.Contains(string(raw), "fixture-relation") {
		t.Fatal("asset links unavailable")
	}
	view.AssetNodes[0].Metadata["compiler"] = "changed"
	if _, err := graphPage(view, "asset", "contract", revision, 0, 100); err == nil {
		t.Fatal("asset mutation did not invalidate revision")
	}
}

func TestLocalGraphProjectionComparedWithPreviousOverview(t *testing.T) {
	now := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	view := graph.ExplorationView{}
	for i := 0; i < 1000; i++ {
		view.Nodes = append(view.Nodes, graph.ExplorationNode{ID: fmt.Sprintf("fixture-%04d", i), Kind: "fact", Status: "closed", Title: "Completed fixture observation", Description: strings.Repeat("fixture detail ", 200), UpdatedAt: now.Add(-24 * time.Hour)})
	}
	for i := 0; i < 5; i++ {
		view.Nodes = append(view.Nodes, graph.ExplorationNode{ID: fmt.Sprintf("pending-%d", i), Kind: "hypothesis", Status: "pending", Title: "Pending local check"})
	}
	old := buildPlannerGraphOverview(graph.AuditSnapshot{ExplorationNodes: view.Nodes}, nil, 10, 10000)
	projection, err := view.ProjectContext(now, 12000)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(projection)
	if len(raw) >= len(old) || projection.OmittedPriorityNodes != 0 {
		t.Fatal("large fixture did not retain pending context within budget")
	}
	t.Logf("synthetic_same_graph: previous_overview_bytes=%d projected_json_bytes=%d nodes=%d omitted=%d omitted_priority=%d", len(old), len(raw), len(view.Nodes), projection.OmittedNodes, projection.OmittedPriorityNodes)
}
