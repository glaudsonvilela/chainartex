package config

import "testing"

func TestDefaultProviderIsNVIDIAKimi(t *testing.T) {
	for _, key := range []string{"CHAINARTEX_LLM_PROVIDER", "CHAINARTEX_LLM_MODEL", "CHAINARTEX_LLM_BASE_URL", "CHAINARTEX_LLM_API_KEY", "NVIDIA_API_KEY"} {
		t.Setenv(key, "")
	}
	cfg := Load()
	if cfg.LLMProvider != "nvidia" || cfg.LLMModel != "moonshotai/kimi-k3.1-pro" || cfg.LLMBaseURL != "https://integrate.api.nvidia.com/v1" {
		t.Fatalf("incorrect default: %s / %s / %s", cfg.LLMProvider, cfg.LLMModel, cfg.LLMBaseURL)
	}
	t.Setenv("CHAINARTEX_LLM_MODEL", "custom-model")
	if Load().LLMModel != "custom-model" {
		t.Fatal("explicit model override ignored")
	}
	t.Setenv("CHAINARTEX_LLM_MODEL", "")
	t.Setenv("CHAINARTEX_LLM_PROVIDER", "heuristic")
	if Load().LLMModel != "deterministic-auditor-v1" {
		t.Fatal("explicit offline mode ignored")
	}
}

func TestPrimarySpeedSettings(t *testing.T) {
	t.Setenv("CHAINARTEX_REASONING_BUDGET", "4096")
	t.Setenv("CHAINARTEX_DISABLE_MODEL_FALLBACK", "true")
	cfg := Load()
	if cfg.ReasoningBudget != 4096 || !cfg.DisableModelFallback {
		t.Fatal("speed settings ignored")
	}
}
