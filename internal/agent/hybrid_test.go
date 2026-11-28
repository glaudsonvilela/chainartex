package agent

import (
	"chainartex/internal/config"
	"chainartex/internal/graph"
	"chainartex/internal/llm"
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

func TestFastPlannerPreservesDeepClient(t *testing.T) {
	e := NewEngine(config.Config{LLMProvider: "nvidia", LLMAPIKey: "primary-fixture", FastLLMAPIKey: "fast-fixture", FastLLMModel: "nvidia/nemotron-3.5-lightning-30b-a3b", ReasoningEffort: "max", FastReasoningEffort: "low", FastReasoningBudget: 2048}, nil)
	sess := graph.AuditSession{ID: "planner", LLMProvider: "nvidia", LLMModel: "moonshotai/kimi-k3.1-pro"}
	primary := e.clientForSession(sess)
	if e.clientForPlanning(sess, primary) != primary {
		t.Fatal("fast planning must be opt-in")
	}
	e.cfg.FastPlanner = true
	fast := e.clientForPlanning(sess, primary)
	if fast.Model != e.cfg.FastLLMModel || fast.APIKey != "fast-fixture" || fast.ReasoningBudget != 2048 {
		t.Fatal("fast planner routing lost")
	}
	if primary.Model != sess.LLMModel || primary.APIKey != "primary-fixture" || primary.ReasoningEffort != "max" {
		t.Fatal("proof/review client was mutated")
	}
	for _, role := range []string{"modeler", "experimenter", "reviewer"} {
		c := e.clientForQuest(sess, role)
		if c.Model != primary.Model || c.ReasoningEffort != "max" {
			t.Fatal("deep role changed", role)
		}
	}
	e.cfg.FastLLMModel = ""
	if c := e.clientForPlanning(sess, primary); c.Model != primary.Model {
		t.Fatal("missing fast model must retain primary")
	}
}

func TestFastWorkersKeepProofAndReviewPrimary(t *testing.T) {
	e := NewEngine(config.Config{LLMProvider: "nvidia", LLMAPIKey: "primary", FastLLMAPIKey: "fast", FastLLMModel: "lightning-fixture", FastWorkers: true, ReasoningEffort: "max", FastReasoningBudget: 2048}, nil)
	sess := graph.AuditSession{ID: "fast-workers", LLMProvider: "nvidia", LLMModel: "kimi-fixture"}
	for _, role := range []string{"explorer", "modeler", "experimenter"} {
		c := e.clientForQuest(sess, role)
		if c.Model != "lightning-fixture" || c.APIKey != "fast" || c.ReasoningBudget != 2048 {
			t.Fatal("routine routing failed", role)
		}
	}
	for _, c := range []*llm.Client{e.clientForSession(sess), e.clientForQuest(sess, "reviewer"), e.clientForQuest(sess, "prover"), e.clientForQuest(sess, "unknown")} {
		if c.Model != "kimi-fixture" || c.APIKey != "primary" || c.ReasoningEffort != "max" {
			t.Fatal("verification routing changed")
		}
	}
	e.sessionKeys[sess.ID] = sessionLLMOverride{APIKey: "session", BaseURL: "https://other.example/v1"}
	if c := e.clientForQuest(sess, "experimenter"); c.APIKey != "session" {
		t.Fatal("global credential leaked")
	}
	sess.LLMProvider = "openai"
	if c := e.clientForQuest(sess, "experimenter"); c.Model != sess.LLMModel {
		t.Fatal("cross-provider override")
	}
}

func TestPrimaryReplacementDoesNotReintroduceKimi(t *testing.T) {
	e := NewEngine(config.Config{LLMProvider: "nvidia", LLMModel: "lightning-fixture", LLMAPIKey: "primary", ReasoningBudget: 4096, FastLLMModel: "lightning-fixture", FastReasoningBudget: 2048, DisableModelFallback: true, FastWorkers: true}, nil)
	sess := graph.AuditSession{ID: "replacement", LLMProvider: "nvidia"}
	for _, c := range []*llm.Client{e.clientForSession(sess), e.clientForQuest(sess, "reviewer"), e.clientForQuest(sess, "experimenter")} {
		if c.Model != "lightning-fixture" || len(c.FallbackModels) != 0 {
			t.Fatal("replacement or fallback policy ignored")
		}
	}
	if e.clientForSession(sess).ReasoningBudget != 4096 || e.clientForQuest(sess, "experimenter").ReasoningBudget != 2048 {
		t.Fatal("primary/fast reasoning budgets conflated")
	}
	sess.LLMModel = "explicit-fixture"
	if e.clientForSession(sess).Model != sess.LLMModel {
		t.Fatal("explicit session model lost")
	}
	sess.LLMProvider = "openai"
	sess.LLMModel = ""
	if e.clientForSession(sess).Model != config.DefaultModel("openai") {
		t.Fatal("configured model leaked across providers")
	}
}
