package agent

import (
	"chainartex/internal/evm"
	"encoding/json"
	"github.com/Autumn-27/norma/tool"
)

// toolOutcome is populated only by host-side execution, never by model arguments
// or by parsing prose. It describes the operation, not a security verdict.
// Each Norma invocation owns a fresh instance; legacy callers can omit it.
type toolOutcome struct {
	Status     string `json:"execution_status"`
	Code       string `json:"code,omitempty"`
	Compiled   *bool  `json:"compiled,omitempty"`
	Passed     *bool  `json:"passed,omitempty"`
	NextAction string `json:"next_action,omitempty"`
}

func (s plannerStep) outcome(status, code, next string) {
	if s.Outcome != nil {
		*s.Outcome = toolOutcome{Status: status, Code: code, NextAction: next}
	}
}

func (s plannerStep) sandboxOutcome(compiled, passed bool) {
	if s.Outcome == nil {
		return
	}
	o := toolOutcome{Status: "indeterminate", Code: "execution_inconclusive", Compiled: &compiled, Passed: &passed,
		NextAction: "Inspect the execution diagnostics; a failed or incomplete run is not a confirmed vulnerability."}
	if !compiled {
		o.Status = "failed"
		o.Code = "compilation_or_preparation_failed"
		o.NextAction = "Inspect compiler and dependency diagnostics. Do not repeat unchanged inputs or infer a counterexample."
	} else if passed {
		o.Status = "succeeded"
		o.Code = "test_passed"
		o.NextAction = "Validate methodology and bind the execution to the local property before claiming proof."
	}
	*s.Outcome = o
}

func (s plannerStep) slitherOutcome(r evm.ToolRunReport) {
	if !r.Available {
		s.outcome("failed", "tool_unavailable", "Configure the local Slither executable before retrying.")
	} else if !r.Executed || !r.Success {
		s.outcome("failed", "analysis_failed", "Inspect Slither diagnostics; no absence of findings can be inferred.")
	} else {
		s.outcome("succeeded", "analysis_completed", "Treat static findings as candidates requiring independent evidence.")
	}
}

func (o toolOutcome) result(observation, settlementKey string, settled bool) tool.Result {
	if o.Status == "" {
		o.Status = "indeterminate"
	}
	data, _ := json.Marshal(o)
	var envelope map[string]any
	_ = json.Unmarshal(data, &envelope)
	envelope["observation"] = observation
	envelope[settlementKey] = settled
	envelope["security_verdict"] = "not_assessed_by_tool_status"
	data, _ = json.Marshal(envelope)
	result := tool.Text(string(data))
	result.IsError = o.Status == "failed" || o.Status == "rejected"
	return result
}
