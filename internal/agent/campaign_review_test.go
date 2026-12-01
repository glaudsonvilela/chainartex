package agent

import (
	"testing"

	"chainartex/internal/graph"
)

func TestQuestReviewStatusRequiresEveryFindingToSettle(t *testing.T) {
	const q = "quest"
	run := graph.ExplorationNode{ID: "run", ParentID: q, Kind: "invariant_run", Evidence: map[string]any{
		"compiled": true, "passed": true,
		"solidity_code": "contract TestVault { function testCheck() public { Vault v = new Vault(); assertEq(v.balance(), 0); } }",
	}}
	approved := graph.ExplorationNode{ID: "a", ParentID: q, Kind: "finding", Status: "confirmed", Evidence: map[string]any{
		"judge_available": true, "judge_approved": true, "poc_run_id": "run", "file": "Vault.sol",
	}}
	pending := graph.ExplorationNode{ID: "b", ParentID: q, Kind: "finding", Status: "candidate"}
	snap := graph.AuditSnapshot{ExplorationNodes: []graph.ExplorationNode{run, approved, pending}}
	check := func(want string) {
		t.Helper()
		if got := questReviewStatus(snap, q); got != want {
			t.Fatalf("quest review status: got %q, want %q", got, want)
		}
	}
	check("evidence_ready")
	snap.ExplorationNodes[2].Status = "refuted_by_judge"
	check("evidence_ready")
	snap.ExplorationNodes[2].Evidence = map[string]any{"judge_available": true}
	check("validated")
	snap.ExplorationNodes[0].Evidence["passed"] = false
	check("evidence_ready")
	snap.ExplorationNodes[1].Status = "refuted_by_judge"
	check("refuted")
}
