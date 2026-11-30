package agent

import (
	"chainartex/internal/graph"
	"fmt"
	"github.com/google/uuid"
)

// Opcode presence is an observation; no execution or access-control proof exists.
func sensitiveOpcodeCandidate(auditID, parentID, address, opcode string) graph.ExplorationNode {
	return graph.ExplorationNode{ID: uuid.NewString(), AuditID: auditID, ParentID: parentID, Worker: "static", Kind: "finding",
		Title:       fmt.Sprintf("Sensitive Opcode %s in Unverified Bytecode — requires validation", opcode),
		Description: fmt.Sprintf("O bytecode em %s contém %s. Presença isolada não comprova vulnerabilidade; fluxo e permissões não foram validados.", address, opcode),
		Status:      "candidate", Severity: "info", Category: "logic", Confidence: 0,
		Evidence:    map[string]any{"opcode": opcode, "evidence_kind": "static_observation", "vulnerability_verified": false},
		Remediation: "Revisar fluxo e controles de acesso antes de classificar risco ou confirmar vulnerabilidade."}
}
