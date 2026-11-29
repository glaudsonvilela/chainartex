package discoverybench

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

const ledgerProperty = `pragma solidity 0.8.20;
import "../src/Subject.sol";
contract PropertyTest {
 function testProperty() public {
  Subject subject = new Subject();
  subject.record(3);
  subject.record(5);
  require(subject.credits(address(this)) == 8, "sum mismatch");
 }
}`

func TestScopeAndNoOracleLeak(t *testing.T) {
	e := Evaluator{Case: Cases()[0]}
	for _, action := range []string{"run_terminal", "search_web", "test_on_anvil_fork", "spawn_worker_squad"} {
		result, done := e.Tool(context.Background(), action, nil)
		if done || result == "" {
			t.Fatal("scope bypass")
		}
	}
	for _, path := range []string{"../cases.go", "/etc/passwd", "src/../truth.json"} {
		result, _ := e.Tool(context.Background(), "read_code", map[string]any{"file": path})
		if result == e.Case.Source {
			t.Fatal("path bypass")
		}
	}
	got, _ := e.Tool(context.Background(), "read_code", map[string]any{"file": "src/Subject.sol"})
	if got != e.Case.Source {
		t.Fatal("wrong fixture")
	}
}
func TestIncompleteCannotBecomeTrueNegative(t *testing.T) {
	e := Evaluator{Case: Cases()[1], Decision: "no_finding"}
	if e.Grade(context.Background(), false).Class != "unevaluated" {
		t.Fatal("incomplete scored")
	}
	if e.Grade(context.Background(), true).Class != "TN" {
		t.Fatal("completed control not scored")
	}
	e.Decision = "inconclusive"
	if e.Grade(context.Background(), true).Class != "abstention" {
		t.Fatal("abstention counted safe")
	}
}
func TestTextOrMissingProofIsNotDiscovery(t *testing.T) {
	e := Evaluator{Case: Cases()[0], Decision: "finding", ProofID: "invented"}
	if e.Grade(context.Background(), true).Class != "FN" {
		t.Fatal("text accepted")
	}
	e.Case = Cases()[1]
	if e.Grade(context.Background(), true).Class != "FP" {
		t.Fatal("false claim ignored")
	}
}
func TestPrecisionIncludesUnsupportedClaimsAndMissingRuns(t *testing.T) {
	got := Summarize([]Outcome{
		{true, "finding", Score{Class: "TP"}}, {true, "finding", Score{Class: "FN"}},
		{true, "", Score{Class: "unevaluated"}}, {false, "finding", Score{Class: "FP"}},
		{false, "inconclusive", Score{Class: "abstention"}},
	})
	if got.Claims != 3 || got.Unevaluated != 1 || got.Abstentions != 1 || *got.VerifiedClaimPrecision != 1.0/3 || *got.RecallOverAllPositiveAttempts != 1.0/3 {
		t.Fatal(got)
	}
	if Summarize(nil).VerifiedClaimPrecision != nil {
		t.Fatal("undefined precision is not zero")
	}
}
func TestRejectUnsupportedGeneratedCode(t *testing.T) {
	for _, code := range []string{"", ledgerProperty + "\nimport \"forge-std/Test.sol\";", ledgerProperty + "// vm.store", ledgerProperty + "// .codehash", ledgerProperty + "// assembly"} {
		if ValidateTest(code) == nil {
			t.Fatal("accepted unsupported code")
		}
	}
	if err := ValidateTest(ledgerProperty); err != nil {
		t.Fatal(err)
	}
}
func TestSandboxDifferentialLocal(t *testing.T) {
	solc := os.Getenv("CHAINARTEX_TEST_SOLC")
	if solc == "" {
		t.Skip("set CHAINARTEX_TEST_SOLC to run offline sandbox regression")
	}
	forge, err := exec.LookPath("forge")
	if err != nil {
		t.Fatal(err)
	}
	forge, _ = filepath.Abs(forge)
	sandbox := Sandbox{Solc: solc, Forge: forge}
	c := Cases()[2]
	malformed := `pragma solidity 0.8.20; import "../src/Subject.sol"; contract PropertyTest { function testProperty() public { unexpected syntax } }`
	invalid := sandbox.Run(context.Background(), c.Source, malformed)
	if invalid.Status != "Invalid" {
		t.Fatalf("agent compilation error must remain repairable, got %+v", invalid)
	}
	original := sandbox.Run(context.Background(), c.Source, ledgerProperty)
	if original.Status != "Failure" {
		t.Fatalf("original %+v", original)
	}
	control := sandbox.Run(context.Background(), c.Repaired, ledgerProperty)
	if control.Status != "Success" {
		t.Fatalf("control %+v", control)
	}
	e := Evaluator{Case: c, Sandbox: sandbox, Decision: "finding", ProofID: "proof-1", Proofs: []Proof{{ID: "proof-1", Code: ledgerProperty, Original: original}}}
	if e.Grade(context.Background(), true).Class != "TP" {
		t.Fatal("differential proof rejected")
	}
	vacuous := `pragma solidity 0.8.20; import "../src/Subject.sol"; contract PropertyTest {function testProperty() public {require(false,"always");}}`
	failed := sandbox.Run(context.Background(), c.Source, vacuous)
	e.Proofs = []Proof{{ID: "proof-1", Code: vacuous, Original: failed}}
	if e.Grade(context.Background(), true).Class != "FN" {
		t.Fatal("tautology became proof")
	}
}
