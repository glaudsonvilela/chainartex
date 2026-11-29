package evm

import (
	"chainartex/internal/graph"
	"testing"
)

func TestCoverageIgnoresNarrativeAndCompile(t *testing.T) {
	contracts := []ContractInfo{{Kind: "contract", Name: "Vault", FilePath: "src/Vault.sol"}, {Kind: "contract", Name: "Vault", FilePath: "other/Vault.sol"}}
	nodes := []graph.ExplorationNode{{Kind: "invariant_run", Title: "Vault src/Vault.sol", Evidence: map[string]any{"compiled": true, "passed": true, "solidity_code": "Vault v = new Vault(); v.deposit(1); assert(v.totalAssets()==1);"}}}
	got := ComputeMultiDimensionalCoverage(contracts, nodes, map[string]bool{"Vault.sol": true})
	if got.StaticReadCount != 0 || got.ExecutedContractsCount != 0 || got.PropertyVerifiedCount != 0 || got.CoveredStateVarsCount != 0 {
		t.Fatal(got)
	}
	got = ComputeMultiDimensionalCoverage(contracts, nodes, map[string]bool{"src/Vault.sol": true, "other/Vault.sol": true})
	if got.StaticReadCount != 2 {
		t.Fatal("same-name contracts collapsed", got)
	}
	for _, group := range ComputeHonestSubsystemCoverage(contracts, nodes, nil) {
		if group.CoveredCount != 0 {
			t.Fatal(group)
		}
	}
}
