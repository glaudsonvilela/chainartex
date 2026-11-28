package agent

import (
	"chainartex/internal/config"
	"chainartex/internal/graph"
	"testing"
)

func TestHybridRoleRoutingAndCredentialIsolation(t *testing.T) {
	e := NewEngine(config.Config{LLMProvider: "nvidia", LLMBaseURL: "https://integrate.api.nvidia.com/v1", LLMAPIKey: "primary-fixture", FastLLMAPIKey: "explorer-fixture", FastLLMModel: "nvidia/nemotron-3.5-lightning-30b-a3b", ReasoningEffort: "max", FastReasoningEffort: "high", FastReasoningBudget: 16384}, nil)
	sess := graph.AuditSession{ID: "fixture", LLMProvider: "nvidia", LLMModel: "moonshotai/kimi-k3.1-pro"}
	for _, role := range []string{"explorer", "modeler", "experimenter", "reviewer"} {
		c := e.clientForQuest(sess, role)
		if role == "explorer" {
			if c.APIKey != "explorer-fixture" || c.Model != e.cfg.FastLLMModel || c.ReasoningBudget != 16384 {
				t.Fatal("explorer configuration lost")
			}
		} else if c.APIKey != "primary-fixture" || c.Model != sess.LLMModel || c.ReasoningEffort != "max" {
			t.Fatal("deep role configuration changed", role)
		}
	}
	e.sessionKeys[sess.ID] = sessionLLMOverride{APIKey: "session-fixture", BaseURL: "https://other.example/v1"}
	if c := e.clientForQuest(sess, "explorer"); c.APIKey != "session-fixture" {
		t.Fatal("global credential leaked to session endpoint")
	}
	sess.LLMProvider = "openai"
	sess.LLMModel = "other-model"
	if c := e.clientForQuest(sess, "explorer"); c.Model != "other-model" {
		t.Fatal("cross-provider model override")
	}
}
