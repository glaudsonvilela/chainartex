package evm

import (
	"encoding/json"
	"testing"
)

func TestCompilerModelRejectsMissingAndFailedArtifacts(t *testing.T) {
	for _, raw := range []string{`{}`, `not json`, `{"errors":[{"severity":"error","message":"bad source"}]}`, `{"sources":{"src/A.sol":{"ast":{"nodeType":"SourceUnit","nodes":[{"nodeType":"ContractDefinition","name":"A"}]}}}}`} {
		if _, err := ParseCompilerModel([]byte(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}
func TestCompilerModelQualifiedIdentityAndOverloads(t *testing.T) {
	raw := []byte(`{"sources":{"src/A.sol":{"ast":{"nodeType":"SourceUnit","nodes":[{"nodeType":"ContractDefinition","id":7,"name":"Vault","linearizedBaseContracts":[7,1],"nodes":[{"nodeType":"FunctionDefinition","id":2,"name":"deposit","src":"0:1:0","body":{"referencedDeclaration":99}},{"nodeType":"FunctionDefinition","id":3,"name":"deposit","src":"2:1:0"}]}]}},"other/A.sol":{"ast":{"nodeType":"SourceUnit","nodes":[{"nodeType":"ContractDefinition","id":8,"name":"Vault"}]}}},"contracts":{"src/A.sol":{"Vault":{"storageLayout":{"storage":[]},"evm":{"methodIdentifiers":{"deposit(uint256)":"12345678","deposit(address)":"87654321"}}}},"other/A.sol":{"Vault":{}}}}`)
	model, err := ParseCompilerModel(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(model.Contracts) != 2 || model.Contracts[0].Identity == model.Contracts[1].Identity {
		t.Fatal(model)
	}
	c := model.Contracts[1]
	if len(c.Functions) != 2 || c.Functions[0].ID == c.Functions[1].ID || c.Functions[0].References[0] != 99 || len(c.LinearizedBases) != 2 || len(c.Selectors) != 2 {
		t.Fatal(c)
	}
}
func TestLocalCoverageUsesHitsNotMentions(t *testing.T) {
	sources := map[string]string{"src/A.sol": "a\nb\nc\n"}
	result, err := ParseLocalLCOV("SF:src/A.sol\nDA:1,1\nDA:2,0\nDA:1,0\nend_of_record\nSF:external.sol\nDA:1,5\nend_of_record", sources)
	if err != nil || len(result) != 1 || result[0].Hit != 1 || result[0].Lines != 2 {
		t.Fatal(result, err)
	}
	for _, raw := range []string{"mentioned src/A.sol", "SF:src/A.sol\nDA:99,1", "SF:src/A.sol\nDA:1,-1"} {
		if _, err := ParseLocalLCOV(raw, sources); err == nil {
			t.Fatalf("invalid instrumentation accepted: %s", raw)
		}
	}
}
func TestBenchmarkFailsOnMissingSkippedAndInfrastructureErrors(t *testing.T) {
	base := map[string]any{"test/Properties.t.sol:PropertiesTest": map[string]any{"test_results": map[string]any{
		"testSafeAuthorization()": map[string]any{"status": "Success"}, "testSafeAccounting()": map[string]any{"status": "Success"},
		"testUnsafeAuthorization()": map[string]any{"status": "Failure", "reason": "unauthorized write accepted"}, "testUnsafeAccounting()": map[string]any{"status": "Failure", "reason": "deposit overwrites balance"},
	}}}
	raw, _ := json.Marshal(base)
	got, err := InterpretLocalBenchmark(raw)
	if err != nil || got.TruePositive != 2 || got.TrueNegative != 2 {
		t.Fatal(got, err)
	}
	tests := base["test/Properties.t.sol:PropertiesTest"].(map[string]any)["test_results"].(map[string]any)
	for _, bad := range []map[string]any{{"status": "Skipped"}, {"status": "Failure", "reason": "compiler crash"}} {
		tests["testUnsafeAuthorization()"] = bad
		raw, _ = json.Marshal(base)
		if _, err := InterpretLocalBenchmark(raw); err == nil {
			t.Fatal("unexecuted case counted")
		}
	}
	delete(tests, "testUnsafeAuthorization()")
	raw, _ = json.Marshal(base)
	if _, err := InterpretLocalBenchmark(raw); err == nil {
		t.Fatal("missing test counted")
	}
}
