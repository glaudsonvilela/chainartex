package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

type Config struct {
	ListenAddr           string
	DBPath               string
	WorkspaceDir         string
	LLMProvider          string // openai | anthropic | nvidia | ollama | lmstudio | heuristic
	LLMBaseURL           string
	LLMAPIKey            string
	LLMModel             string
	ReasoningBudget      int    // primary-model reasoning budget, independent of fast workers
	DisableModelFallback bool   // disable built-in NVIDIA model substitutions
	ReasoningEffort      string // low | high | max (medium mapped cleanly for NVIDIA compatibility)
	FastLLMModel         string // optional faster model for parallel Workers & Creative Mutator (Hybrid Mode)
	FastReasoningEffort  string // default "high" for explorers
	FastLLMAPIKey        string // optional separate credential, never persisted in audit metadata
	FastWorkers          bool   // use fast model for routine modeling and experiments
	FastPlanner          bool   // route orchestration through the fast model; verification stays primary
	FastMaxOutputTokens  int    // bounded fast responses, independent of deep verification
	FastReasoningBudget  int    // explicit Nemotron reasoning budget
	FallbackProviders    []FallbackProviderConfig
	CompactionWindow     int    // working context window tokens (default 200000)
	MaxOutputTokens      int    // per-completion output limit (default 8192)
	APIToken             string // optional Bearer / X-ChainArtex-Token API authentication secret
	SandboxMode          string // strict | compat (strict enforces unshare --net + prlimit)
	MaxTurns             int
	MaxTokenBudget       int
	RequireApproval      bool
	AllowTerminal        bool
	FoundryBinDir        string
	SlitherBin           string
	AderynBin            string
	HeimdallBin          string
	HalmosBin            string
	DefaultRPCURL        string
	EtherscanAPIKey      string
}

type FallbackProviderConfig struct {
	Provider string
	BaseURL  string
	APIKey   string
	Model    string
}

func Load() Config {
	provider := strings.ToLower(envOr("CHAINARTEX_LLM_PROVIDER", "nvidia"))
	baseURL := envOr("CHAINARTEX_LLM_BASE_URL", DefaultBaseURL(provider))
	model := envOr("CHAINARTEX_LLM_MODEL", DefaultModel(provider))
	apiKey := os.Getenv("CHAINARTEX_LLM_API_KEY")
	if apiKey == "" {
		apiKey = ProviderAPIKey(provider)
	}

	home := os.Getenv("HOME")
	return Config{
		ListenAddr:           envOr("CHAINARTEX_LISTEN", "127.0.0.1:8090"),
		DBPath:               envOr("CHAINARTEX_DB", filepath.Join(".", "chainartex.db")),
		WorkspaceDir:         envOr("CHAINARTEX_WORKSPACES", filepath.Join(".", "workspaces")),
		LLMProvider:          provider,
		LLMBaseURL:           baseURL,
		LLMAPIKey:            apiKey,
		LLMModel:             model,
		ReasoningBudget:      envInt("CHAINARTEX_REASONING_BUDGET", 0),
		DisableModelFallback: envBool("CHAINARTEX_DISABLE_MODEL_FALLBACK", false),
		ReasoningEffort:      NormalizeReasoningEffort(provider, envOr("CHAINARTEX_REASONING_EFFORT", "max")),
		FastLLMModel:         strings.TrimSpace(os.Getenv("CHAINARTEX_FAST_LLM_MODEL")),
		FastReasoningEffort:  NormalizeReasoningEffort(provider, envOr("CHAINARTEX_FAST_REASONING_EFFORT", "high")),
		FastLLMAPIKey:        strings.TrimSpace(os.Getenv("CHAINARTEX_FAST_LLM_API_KEY")),
		FastWorkers:          envBool("CHAINARTEX_FAST_WORKERS", false),
		FastPlanner:          envBool("CHAINARTEX_FAST_PLANNER", false),
		FastMaxOutputTokens:  envInt("CHAINARTEX_FAST_MAX_OUTPUT_TOKENS", 8192),
		FastReasoningBudget:  envInt("CHAINARTEX_FAST_REASONING_BUDGET", 16384),
		FallbackProviders:    detectFallbackProviders(provider),
		CompactionWindow:     envInt("CHAINARTEX_COMPACTION_WINDOW", 200000),
		MaxOutputTokens:      envInt("CHAINARTEX_MAX_OUTPUT_TOKENS", 8192),
		APIToken:             strings.TrimSpace(os.Getenv("CHAINARTEX_API_TOKEN")),
		SandboxMode:          strings.ToLower(envOr("CHAINARTEX_SANDBOX_MODE", "strict")),
		MaxTurns:             envInt("CHAINARTEX_MAX_TURNS", 50),
		MaxTokenBudget:       envInt("CHAINARTEX_MAX_TOKENS", 1000000),
		RequireApproval:      envBool("CHAINARTEX_REQUIRE_APPROVAL", false),
		AllowTerminal:        envBool("CHAINARTEX_ALLOW_TERMINAL", false),
		FoundryBinDir:        envOr("CHAINARTEX_FOUNDRY_BIN", detectFoundryBin()),
		SlitherBin:           envOr("CHAINARTEX_SLITHER_BIN", detectBinary("slither", []string{"/opt/chainartex/tools/venv/bin/slither", filepath.Join(home, ".venv", "bin", "slither"), filepath.Join(home, ".local", "bin", "slither")})),
		AderynBin:            envOr("CHAINARTEX_ADERYN_BIN", detectBinary("aderyn", []string{"/opt/chainartex/tools/bin/aderyn", filepath.Join(home, ".cyfrin", "bin", "aderyn"), filepath.Join(home, ".cargo", "bin", "aderyn")})),
		HeimdallBin:          envOr("CHAINARTEX_HEIMDALL_BIN", detectBinary("heimdall", []string{"/opt/chainartex/tools/bin/heimdall", filepath.Join(home, ".bifrost", "bin", "heimdall"), filepath.Join(home, ".cargo", "bin", "heimdall")})),
		HalmosBin:            envOr("CHAINARTEX_HALMOS_BIN", detectBinary("halmos", []string{"/opt/chainartex/tools/venv/bin/halmos", filepath.Join(home, ".venv", "bin", "halmos"), filepath.Join(home, ".local", "bin", "halmos")})),
		DefaultRPCURL:        envOr("CHAINARTEX_RPC_URL", "https://eth.llamarpc.com"),
		EtherscanAPIKey:      os.Getenv("ETHERSCAN_API_KEY"),
	}
}

func ProviderAPIKey(provider string) string {
	switch strings.ToLower(provider) {
	case "openai":
		return os.Getenv("OPENAI_API_KEY")
	case "anthropic":
		return os.Getenv("ANTHROPIC_API_KEY")
	case "nvidia":
		return os.Getenv("NVIDIA_API_KEY")
	default:
		return ""
	}
}

func DefaultBaseURL(provider string) string {
	switch strings.ToLower(provider) {
	case "openai":
		return "https://api.openai.com/v1"
	case "anthropic":
		return "https://api.anthropic.com/v1"
	case "nvidia":
		return "https://integrate.api.nvidia.com/v1"
	case "ollama":
		return "http://127.0.0.1:11434/v1"
	case "lmstudio":
		return "http://127.0.0.1:1234/v1"
	default:
		return ""
	}
}

func DefaultModel(provider string) string {
	switch strings.ToLower(provider) {
	case "openai":
		return "gpt-4.1"
	case "anthropic":
		return "claude-sonnet-4-20250514"
	case "nvidia":
		return "moonshotai/kimi-k3.1-pro"
	case "ollama":
		return "qwen2.5-coder:14b"
	case "lmstudio":
		return "local-model"
	default:
		return "deterministic-auditor-v1"
	}
}

func detectFoundryBin() string {
	candidates := []string{
		"/opt/chainartex/tools/bin",
		filepath.Join(os.Getenv("HOME"), ".foundry", "bin"),
	}
	for _, dir := range candidates {
		if _, err := os.Stat(filepath.Join(dir, "forge")); err == nil {
			return dir
		}
	}
	if p, err := exec.LookPath("forge"); err == nil {
		return filepath.Dir(p)
	}
	return ""
}

func detectBinary(name string, candidates []string) string {
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return ""
}

func envOr(k, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return fallback
}

func envInt(k string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return fallback
}

func envBool(k string, fallback bool) bool {
	if v := strings.TrimSpace(strings.ToLower(os.Getenv(k))); v != "" {
		return v == "1" || v == "true" || v == "yes"
	}
	return fallback
}

// NormalizeReasoningEffort enforces provider-compatible reasoning tiers.
// NVIDIA NIM documents low, high, and max (without medium); medium is mapped to high.
func NormalizeReasoningEffort(provider, effort string) string {
	e := strings.ToLower(strings.TrimSpace(effort))
	if e == "" {
		return ""
	}
	if strings.ToLower(strings.TrimSpace(provider)) == "nvidia" {
		switch e {
		case "low", "high", "max":
			return e
		case "medium":
			return "high"
		default:
			return "high"
		}
	}
	return e
}

// detectFallbackProviders builds independent backup provider targets from configured
// credentials or explicit CHAINARTEX_FALLBACK_PROVIDERS list (e.g. "openai,anthropic,ollama").
func detectFallbackProviders(primary string) []FallbackProviderConfig {
	order := []string{"openai", "anthropic", "ollama", "lmstudio", "nvidia"}
	if raw := strings.TrimSpace(os.Getenv("CHAINARTEX_FALLBACK_PROVIDERS")); raw != "" {
		order = strings.Split(strings.ToLower(raw), ",")
	}
	var out []FallbackProviderConfig
	// Support secondary NVIDIA NIM API keys (CHAINARTEX_LLM_API_KEY_2 / NVIDIA_API_KEY_2) for instant 429 failover
	for _, envKey := range []string{"CHAINARTEX_LLM_API_KEY_2", "NVIDIA_API_KEY_2", "CHAINARTEX_LLM_API_KEY_3"} {
		if extraKey := strings.TrimSpace(os.Getenv(envKey)); extraKey != "" {
			out = append(out, FallbackProviderConfig{
				Provider: "nvidia",
				BaseURL:  DefaultBaseURL("nvidia"),
				APIKey:   extraKey,
				Model:    DefaultModel("nvidia"),
			})
		}
	}
	seen := map[string]bool{strings.ToLower(primary): true}
	for _, p := range order {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		key := ProviderAPIKey(p)
		if (p == "openai" || p == "anthropic" || p == "nvidia") && key == "" {
			continue
		}
		if p == "ollama" && strings.TrimSpace(os.Getenv("CHAINARTEX_OLLAMA_FALLBACK")) != "true" {
			continue
		}
		if p == "lmstudio" && strings.TrimSpace(os.Getenv("CHAINARTEX_LMSTUDIO_FALLBACK")) != "true" {
			continue
		}
		model := DefaultModel(p)
		if p == "ollama" {
			model = envOr("CHAINARTEX_OLLAMA_MODEL", model)
		}
		out = append(out, FallbackProviderConfig{
			Provider: p,
			BaseURL:  DefaultBaseURL(p),
			APIKey:   key,
			Model:    model,
		})
	}
	return out
}
