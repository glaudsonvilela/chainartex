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
