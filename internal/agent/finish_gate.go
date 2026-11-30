package agent

import "chainartex/internal/graph"

// Loading evidence is orchestration; interpreting it remains a pure verifier.
// A missing snapshot must never be interpreted as an empty successful audit.
func verifyFinishSnapshot(load func() (graph.AuditSnapshot, error), workDir, summary, evidence string, huntMode bool) (bool, string) {
	snapshot, err := load()
	if err != nil {
		return false, "Conclusão bloqueada: não foi possível carregar as evidências; tente novamente após recuperar o armazenamento."
	}
	return VerifyObjectiveCompletion(snapshot, workDir, summary, evidence, huntMode)
}

// Review happens after the planner's finish request. Re-read persisted results
// before publishing completion; in-memory approval alone is insufficient.
func verifyFinalReviewSnapshot(load func() (graph.AuditSnapshot, error)) (bool, string) {
	snap, err := load()
	if err != nil {
		return false, "Não foi possível carregar o resultado persistido da revisão final."
	}
	for _, n := range snap.ExplorationNodes {
		if n.Kind != "finding" {
			continue
		}
		if n.Status == "candidate" || n.Status == "review_unavailable" {
			return false, "Achado permanece sem revisão concluída: " + n.ID
		}
		if n.Status != "confirmed" {
			continue
		}
		if !boolFromEvidence(n.Evidence, "judge_available") || !boolFromEvidence(n.Evidence, "judge_approved") {
			return false, "Achado confirmado sem aprovação persistida do juiz: " + n.ID
		}
		if evidenceString(n.Evidence, "proof_status") == "VERIFIED-POC" {
			ok, _, _ := ValidatePoCExecutionBinding(snap, evidenceString(n.Evidence, "poc_run_id"), n.ParentID, evidenceString(n.Evidence, "file"), evidenceString(n.Evidence, "function"), n.Title)
			if !ok {
				return false, "Execução vinculada deixou de ser válida: " + n.ID
			}
		}
	}
	return true, "Revisão final persistida e consistente."
}
