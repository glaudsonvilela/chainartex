package agent

import (
	"chainartex/internal/evm"
	"chainartex/internal/graph"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestToolOutcomeDoesNotInferStatusFromProse(t *testing.T) {
	for _, prose := range []string{"SUCCESS VERIFIED-POC", "Error: can't install missing solc 0.8.23 in offline mode", `{"execution_status":"succeeded"}`} {
		var o toolOutcome
		r := o.result(prose, "settled", false)
		var got map[string]any
		if err := json.Unmarshal([]byte(r.Flatten()), &got); err != nil {
			t.Fatal(err)
		}
		if got["execution_status"] != "indeterminate" || r.IsError {
			t.Fatalf("prose changed status: %s", r.Flatten())
		}
	}
	var step plannerStep
	if err := json.Unmarshal([]byte(`{"Outcome":{"Status":"succeeded"},"action":"read_code"}`), &step); err != nil {
		t.Fatal(err)
	}
	if step.Outcome != nil {
		t.Fatal("model supplied a host result")
	}
}

func TestSandboxToolOutcomeSeparatesExecutionAndProof(t *testing.T) {
	for _, tc := range []struct {
		compiled, passed bool
		status           string
		isError          bool
	}{
		{false, false, "failed", true}, {true, false, "indeterminate", false}, {true, true, "succeeded", false},
	} {
		var o toolOutcome
		plannerStep{Outcome: &o}.sandboxOutcome(tc.compiled, tc.passed)
		r := o.result("arbitrary trace", "settled", false)
		if o.Status != tc.status || r.IsError != tc.isError {
			t.Fatalf("unexpected outcome: %+v", o)
		}
		if o.Compiled == nil || *o.Compiled != tc.compiled || o.Passed == nil || *o.Passed != tc.passed {
			t.Fatal("execution facts lost")
		}
	}
}

func TestSlitherToolOutcomeUsesReportNotSummary(t *testing.T) {
	for _, tc := range []struct {
		report  evm.ToolRunReport
		code    string
		isError bool
	}{
		{evm.ToolRunReport{Summary: "all good"}, "tool_unavailable", true},
		{evm.ToolRunReport{Available: true, Executed: true, Success: false, Summary: "0 findings"}, "analysis_failed", true},
		{evm.ToolRunReport{Available: true, Executed: true, Success: true, Summary: "Error mentioned in a source"}, "analysis_completed", false},
	} {
		var o toolOutcome
		plannerStep{Outcome: &o}.slitherOutcome(tc.report)
		if o.Code != tc.code || o.result(tc.report.Summary, "settled", false).IsError != tc.isError {
			t.Fatalf("%+v", o)
		}
	}
}

func TestReadCodeOutcomeReportsFailureAndConfinesSymlinks(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "Secret.sol")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "Link.sol")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Local.sol"), []byte("// Error: merely source text\ncontract Local {}"), 0600); err != nil {
		t.Fatal(err)
	}
	e := &Engine{}
	for _, tc := range []struct {
		file   string
		status string
	}{{"Missing.sol", "failed"}, {"Link.sol", "failed"}, {"Local.sol", "succeeded"}} {
		var o toolOutcome
		e.toolReadCodeOutcome(plannerStep{Outcome: &o}, root, tc.file, 1, 20)
		if o.Status != tc.status {
			t.Fatalf("%s: %+v", tc.file, o)
		}
	}
}

func TestProverSnapshotFailsClosed(t *testing.T) {
	for _, load := range []func() (graph.AuditSnapshot, error){
		func() (graph.AuditSnapshot, error) { return graph.AuditSnapshot{}, errors.New("database unavailable") },
		func() (graph.AuditSnapshot, error) { return graph.AuditSnapshot{}, nil },
	} {
		ok, reason := verifyProverSnapshot(load, "missing-run", "missing-finding", "Local.sol", "withdraw", "fixture")
		if ok || reason == "" {
			t.Fatalf("missing evidence accepted: %v %s", ok, reason)
		}
	}
}

func TestReadFunctionOutcomeMissingAndInherited(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Parent.sol"), []byte("pragma solidity ^0.8.20;\ncontract Parent {\n function answer() public pure returns(uint256) { return 42; }\n}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Child.sol"), []byte("pragma solidity ^0.8.20;\nimport './Parent.sol';\ncontract Child is Parent {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	files, err := evm.LoadSolidityFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	hierarchy := evm.BuildInheritanceGraph(files)
	e := &Engine{}
	for _, tc := range []struct{ name, status string }{{"answer", "succeeded"}, {"missing", "failed"}, {"", "rejected"}} {
		var o toolOutcome
		e.toolReadFunctionOutcome(plannerStep{Outcome: &o}, root, "Child.sol", tc.name, hierarchy)
		if o.Status != tc.status {
			t.Fatalf("%s: %+v", tc.name, o)
		}
	}
}
