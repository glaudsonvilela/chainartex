package agent

import (
	"chainartex/internal/evm"
	"chainartex/internal/graph"
	"testing"
)

func TestAuditUnfinishedQuestMustBlockCompletion(t *testing.T) {
	snap := graph.AuditSnapshot{ExplorationNodes: []graph.ExplorationNode{{ID: "quest", Kind: "intent", Status: "unfinished_needs_reallocation"}}}
	if ok, reason := VerifyObjectiveCompletion(snap, "", "Investigação concluída", "Analisei o protocolo", true); ok {
		t.Fatalf("unfinished quest accepted: %s", reason)
	}
}
func TestAuditProofLabelMustHaveExecution(t *testing.T) {
	snap := graph.AuditSnapshot{ExplorationNodes: []graph.ExplorationNode{{ID: "finding", Kind: "finding", Status: "confirmed", Evidence: map[string]any{"proof_status": "VERIFIED-POC"}}}}
	if ok, reason := VerifyObjectiveCompletion(snap, "", "VERIFIED-POC", "Prova confirmada", true); ok {
		t.Fatalf("proof label without execution accepted: %s", reason)
	}
}
func TestAuditMentionAndTrivialAssertAreNotProof(t *testing.T) {
	snap := graph.AuditSnapshot{ExplorationNodes: []graph.ExplorationNode{{ID: "run", ParentID: "quest", Kind: "invariant_run", Evidence: map[string]any{"compiled": true, "passed": true, "solidity_code": "contract DummyTest { /* Vault withdraw */ function testNothing() public { assert(1 == 1); } }"}}}}
	if ok, reason, _ := ValidatePoCExecutionBinding(snap, "run", "quest", "src/Vault.sol", "withdraw", "Vault drain"); ok {
		t.Fatalf("comment and tautology accepted as proof: %s", reason)
	}
}
func TestAuditFailedTestMustNotVerifyProperty(t *testing.T) {
	contracts := []evm.ContractInfo{{Name: "Vault", FilePath: "src/Vault.sol", Kind: "contract"}}
	nodes := []graph.ExplorationNode{{Kind: "invariant_run", Evidence: map[string]any{"compiled": true, "passed": false, "solidity_code": "contract VaultTest { function testFailure() public { assert(false); } }"}}}
	mc := evm.ComputeMultiDimensionalCoverage(contracts, nodes, nil)
	if mc.PropertyVerifiedCount != 0 {
		t.Fatalf("failed test credited verified property: %+v", mc)
	}
}
