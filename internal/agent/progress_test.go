package agent

import (
	"strings"
	"testing"
)

func TestProgressDoesNotPromoteToolOutputToProof(t *testing.T) {
	cases := []struct{ title, body, want string }{
		{"Foundry compiled=false passed=false", "", "não compilou"},
		{"Auto-Fuzz compiled=true passed=false", "Error: can't install missing solc 0.8.23 in offline mode", "não chegou a executar"},
		{"Foundry compiled=true passed=false", "", "não passou"},
		{"Foundry compiled=true passed=true", "", "ainda é necessário"},
		{"VERIFIED-POC", "aprovado", "A saída foi registrada"},
	}
	for _, c := range cases {
		p := explainProgress("tool", "logic", "tool_card", c.title, c.body, nil)
		if !strings.Contains(p.Result, c.want) {
			t.Fatalf("wrong explanation: %+v", p)
		}
	}
	p := explainProgress("tool", "judge", "tool_card", "", "", map[string]any{"review_state": "validated"})
	if !strings.Contains(p.Result, "aprovada") {
		t.Fatal(p)
	}
	p = explainProgress("tool", "worker", "finding_card", "critical exploit", "proved", nil)
	if p.Stage != "Candidato a falha" {
		t.Fatal(p)
	}
}

func TestProgressIncludesTechnicalAndSimpleExplanation(t *testing.T) {
	for _, role := range []string{"assistant", "tool", "system"} {
		p := explainProgress(role, "recon", "tool_card", "ABI call", "Erro: ABI decode failed", map[string]any{"action": "call_view_function"})
		if p.Now == "" || p.Result == "" || p.Next == "" || p.Technical.Method == "" || p.Technical.Evidence == "" {
			t.Fatalf("missing explanation: %+v", p)
		}
		if !strings.Contains(p.Technical.Limit, "não demonstra defeito") {
			t.Fatal(p.Technical)
		}
	}
}
