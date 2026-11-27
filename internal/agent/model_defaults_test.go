package agent

import (
	"testing"

	"chainartex/internal/config"
	"chainartex/internal/graph"
)

func TestKimiDefaultAndProviderCredentialIsolation(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "openai-only")
	cfg := config.Config{LLMProvider: "nvidia", LLMBaseURL: config.DefaultBaseURL("nvidia"), LLMModel: config.DefaultModel("nvidia"), LLMAPIKey: "nvidia-only"}
	engine := NewEngine(cfg, nil)
	session, err := engine.buildSession(StartAuditRequest{TargetPath: "/local-fixture"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if session.LLMProvider != "nvidia" || session.LLMModel != "moonshotai/kimi-k3.1-pro" {
		t.Fatalf("wrong mission default: %s / %s", session.LLMProvider, session.LLMModel)
	}
	client := engine.clientForSession(session)
	if client.APIKey != "nvidia-only" {
		t.Fatal("configured NVIDIA key not used")
	}
	other := engine.clientForSession(graph.AuditSession{LLMProvider: "openai"})
	if other.APIKey != "openai-only" {
		t.Fatal("provider received another provider's credential")
	}
}
