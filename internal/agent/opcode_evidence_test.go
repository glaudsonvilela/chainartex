package agent

import "testing"

func TestSensitiveOpcodesNeverConfirmVulnerability(t *testing.T) {
	for _, opcode := range []string{"DELEGATECALL", "SELFDESTRUCT", "CALL"} {
		n := sensitiveOpcodeCandidate("fixture", "root", "local-bytecode", opcode)
		if n.Status != "candidate" || n.Confidence != 0 || n.Severity != "info" || n.Evidence["vulnerability_verified"] != false {
			t.Fatalf("unproved vulnerability: %+v", n)
		}
	}
}
