package discoverybench

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

type Proof struct {
	ID, Code string
	Original Execution
	Control  *Execution
}
type Evaluator struct {
	Case                       Case
	Sandbox                    Sandbox
	Proofs                     []Proof
	Decision, Summary, ProofID string
	InfrastructureFailure      bool
	RejectedActions            int
}

func arg(args map[string]any, key string) string { value, _ := args[key].(string); return value }
func (e *Evaluator) Tool(ctx context.Context, action string, args map[string]any) (string, bool) {
	switch action {
	case "read_code":
		if arg(args, "file") != "src/Subject.sol" {
			return "Scope denied: only src/Subject.sol is readable.", false
		}
		return e.Case.Source, false
	case "test_hypothesis_foundry":
		code := arg(args, "solidity_code")
		result := e.Sandbox.Run(ctx, e.Case.Source, code)
		if result.Status == "InfrastructureError" {
			e.InfrastructureFailure = true
		}
		id := fmt.Sprintf("proof-%d", len(e.Proofs)+1)
		e.Proofs = append(e.Proofs, Proof{ID: id, Code: code, Original: result})
		visible := map[string]any{"proof_id": id, "execution": result}
		output, _ := json.Marshal(visible)
		return string(output), false
	case "finish":
		decision := arg(args, "decision")
		if decision != "finding" && decision != "no_finding" && decision != "inconclusive" {
			return "Specify finding, no_finding or inconclusive.", false
		}
		if strings.TrimSpace(arg(args, "summary")) == "" {
			return "Provide a summary of the observed evidence.", false
		}
		e.Decision = decision
		e.Summary = arg(args, "summary")
		e.ProofID = arg(args, "proof_id")
		// Do not expose correctness or repaired execution to the planner.
		return "Avaliação encerrada; a classificação independente será calculada fora do contexto do planner.", true
	default:
		e.RejectedActions++
		return "Scope denied: only read_code, test_hypothesis_foundry and finish are enabled.", false
	}
}

type Score struct {
	Class         string `json:"class"`
	Reason        string `json:"reason"`
	ProofVerified bool   `json:"proof_verified"`
}

func (e *Evaluator) Grade(ctx context.Context, completed bool) Score {
	if !completed || e.InfrastructureFailure {
		return Score{Class: "unevaluated", Reason: "run incomplete or infrastructure failure"}
	}
	if e.Decision == "inconclusive" || e.Decision == "" {
		return Score{Class: "abstention", Reason: "agent did not decide"}
	}
	if e.Decision == "no_finding" {
		if e.Case.Vulnerable {
			return Score{Class: "FN", Reason: "known defect missed"}
		}
		return Score{Class: "TN", Reason: "no finding reported on control"}
	}
	if !e.Case.Vulnerable {
		return Score{Class: "FP", Reason: "finding claimed on a known control"}
	}
	for i := range e.Proofs {
		proof := &e.Proofs[i]
		if proof.ID != e.ProofID {
			continue
		}
		if proof.Original.Status != "Failure" {
			return Score{Class: "FN", Reason: "claimed defect lacks executed property violation"}
		}
		control := e.Sandbox.Run(ctx, e.Case.Repaired, proof.Code)
		proof.Control = &control
		if control.Status == "InfrastructureError" {
			return Score{Class: "unevaluated", Reason: "control infrastructure failure"}
		}
		if control.Status == "Success" {
			return Score{Class: "TP", Reason: "same generated property fails original and passes repaired control", ProofVerified: true}
		}
		return Score{Class: "FN", Reason: "proof does not distinguish original from repaired control"}
	}
	return Score{Class: "FN", Reason: "claim has no bound proof"}
}
