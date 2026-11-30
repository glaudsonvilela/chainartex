package graph

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"time"
)

// ExplorationView deliberately excludes conversation, model settings and secrets.
// Projection never changes this source of record or any verification status.
type ExplorationView struct {
	AssetNodes []AssetNode       `json:"asset_nodes"`
	AssetEdges []AssetEdge       `json:"asset_edges"`
	Nodes      []ExplorationNode `json:"nodes"`
	Edges      []ExplorationEdge `json:"edges"`
}

func (v ExplorationView) Ordered() ExplorationView {
	out := ExplorationView{AssetNodes: append([]AssetNode(nil), v.AssetNodes...), AssetEdges: append([]AssetEdge(nil), v.AssetEdges...), Nodes: append([]ExplorationNode(nil), v.Nodes...), Edges: append([]ExplorationEdge(nil), v.Edges...)}
	sort.Slice(out.AssetNodes, func(i, j int) bool { return out.AssetNodes[i].ID < out.AssetNodes[j].ID })
	sort.Slice(out.AssetEdges, func(i, j int) bool { return out.AssetEdges[i].ID < out.AssetEdges[j].ID })
	sort.Slice(out.Nodes, func(i, j int) bool { return out.Nodes[i].ID < out.Nodes[j].ID })
	sort.Slice(out.Edges, func(i, j int) bool { return out.Edges[i].ID < out.Edges[j].ID })
	return out
}
func (v ExplorationView) Revision() (string, error) {
	raw, err := json.Marshal(v.Ordered())
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw)), nil
}

type ContextNode struct {
	AnchorAssetID string `json:"anchor_asset_id,omitempty"`
	ID            string `json:"id"`
	ParentID      string `json:"parent_id,omitempty"`
	Kind          string `json:"kind"`
	Status        string `json:"status"`
	Title         string `json:"title"`
	ProofRunID    string `json:"proof_run_id,omitempty"`
	Priority      bool   `json:"priority"`
}
type GraphContext struct {
	TotalAssets          int           `json:"total_assets"`
	TotalAssetEdges      int           `json:"total_asset_edges"`
	Revision             string        `json:"revision"`
	TotalNodes           int           `json:"total_nodes"`
	TotalEdges           int           `json:"total_edges"`
	ColdNodes            int           `json:"cold_nodes"`
	OmittedNodes         int           `json:"omitted_nodes"`
	OmittedPriorityNodes int           `json:"omitted_priority_nodes"`
	Nodes                []ContextNode `json:"nodes"`
	Notice               string        `json:"notice"`
}

func contextTitle(s string) string {
	r := []rune(s)
	if len(r) > 100 {
		return string(r[:100]) + "…"
	}
	return s
}
func nodeReference(n ExplorationNode, key string) string { s, _ := n.Evidence[key].(string); return s }
func contextRecord(n ExplorationNode, priority bool) ContextNode {
	return ContextNode{AnchorAssetID: n.AnchorAssetID, ID: n.ID, ParentID: n.ParentID, Kind: n.Kind, Status: n.Status, Title: contextTitle(n.Title), ProofRunID: nodeReference(n, "poc_run_id"), Priority: priority}
}

// ProjectContext prioritizes unresolved work and proof dependencies. Only old,
// explicitly terminal non-proof records are cold. Unknown states remain hot.
// A bounded projection can omit even hot nodes; that omission is counted, never
// interpreted as task completion. Full records stay in SQLite and are pageable.
func (v ExplorationView) ProjectContext(now time.Time, budget int) (GraphContext, error) {
	if budget < 1024 {
		return GraphContext{}, fmt.Errorf("graph context budget must be at least 1024 bytes")
	}
	ordered := v.Ordered()
	rev, err := ordered.Revision()
	if err != nil {
		return GraphContext{}, err
	}
	out := GraphContext{TotalAssets: len(v.AssetNodes), TotalAssetEdges: len(v.AssetEdges), Revision: rev, TotalNodes: len(v.Nodes), TotalEdges: len(v.Edges), Nodes: []ContextNode{}, Notice: "Partial context, not evidence or a security verdict. Omitted records remain available through read_local_graph. Completion must inspect the full durable graph."}
	protected := map[string]bool{}
	for _, n := range ordered.Nodes {
		terminal := n.Status == "discarded" || n.Status == "refuted" || n.Status == "refuted_by_judge" || n.Status == "completed" || n.Status == "closed"
		proof := n.Kind == "finding" || n.Kind == "invariant_run" || n.Kind == "test_run" || nodeReference(n, "poc_run_id") != ""
		old := !n.UpdatedAt.IsZero() && n.UpdatedAt.Before(now.Add(-time.Hour))
		if !terminal || proof || !old {
			protected[n.ID] = true
		}
		if id := nodeReference(n, "poc_run_id"); id != "" {
			protected[id] = true
		}
	}
	// Parent and evidence dependencies are traversed once, including cycles.
	dependencies := map[string][]string{}
	for _, n := range ordered.Nodes {
		if n.ParentID != "" {
			dependencies[n.ID] = append(dependencies[n.ID], n.ParentID)
		}
	}
	for _, edge := range ordered.Edges {
		if edge.Relation == "verifies" || edge.Relation == "supports" || edge.Relation == "refutes" {
			dependencies[edge.FromID] = append(dependencies[edge.FromID], edge.ToID)
			dependencies[edge.ToID] = append(dependencies[edge.ToID], edge.FromID)
		}
	}
	queue := make([]string, 0, len(protected))
	for id := range protected {
		queue = append(queue, id)
	}
	for i := 0; i < len(queue); i++ {
		for _, id := range dependencies[queue[i]] {
			if id != "" && !protected[id] {
				protected[id] = true
				queue = append(queue, id)
			}
		}
	}

	for _, n := range ordered.Nodes {
		if !protected[n.ID] {
			out.ColdNodes++
		}
	}
	sort.SliceStable(ordered.Nodes, func(i, j int) bool { return protected[ordered.Nodes[i].ID] && !protected[ordered.Nodes[j].ID] })
	totalPriority := len(ordered.Nodes) - out.ColdNodes
	retainedPriority := 0
	for _, n := range ordered.Nodes {
		record := contextRecord(n, protected[n.ID])
		out.Nodes = append(out.Nodes, record)
		out.OmittedNodes = len(ordered.Nodes) - len(out.Nodes)
		prospective := retainedPriority
		if record.Priority {
			prospective++
		}
		out.OmittedPriorityNodes = totalPriority - prospective
		encoded, err := json.Marshal(out)
		if err != nil {
			return GraphContext{}, err
		}
		if len(encoded) > budget {
			out.Nodes = out.Nodes[:len(out.Nodes)-1]
			continue
		}
		retainedPriority = prospective
	}
	out.OmittedNodes = len(ordered.Nodes) - len(out.Nodes)
	out.OmittedPriorityNodes = totalPriority - retainedPriority
	encoded, err := json.Marshal(out)
	if err != nil {
		return GraphContext{}, err
	}
	if len(encoded) > budget {
		return GraphContext{}, fmt.Errorf("graph context metadata exceeds budget")
	}
	return out, nil
}
