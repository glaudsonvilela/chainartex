package agent

import (
	"strings"
	"testing"
)

func TestProgressDoesNotPromoteToolOutputToProof(t *testing.T) {
	cases := []struct{ title, body, want string }{
		{"Foundry compiled=false passed=false", "", "não compilou"},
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
