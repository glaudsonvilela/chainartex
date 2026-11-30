package agent

import (
	"chainartex/internal/config"
	"chainartex/internal/llm"
	"chainartex/internal/storage"
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// LocalEvaluation substitutes only inference and the tool boundary in the real
// unified planner loop. It is not exposed by the server or persisted in config.
// Tools are a closed evaluator-owned adapter: no ordinary tool can fall through.
type LocalEvaluation struct {
	Tools  []llm.ToolSpec
	Root   string
	Prompt string
	Infer  func(context.Context, []llm.Message) (llm.Response, error)
	Tool   func(context.Context, string, map[string]any) (observation string, done bool)
}

func NewLocalEvaluationEngine(cfg config.Config, store *storage.Store, profile LocalEvaluation) (*Engine, error) {
	root, err := filepath.Abs(profile.Root)
	if err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("local evaluation requires a directory")
	}
	if root != resolved || profile.Infer == nil || profile.Tool == nil || profile.Prompt == "" {
		return nil, fmt.Errorf("invalid local evaluation profile")
	}
	profile.Root = root
	cfg.AllowTerminal = false
	cfg.FastPlanner = false
	cfg.FastWorkers = false
	cfg.FastLLMModel = ""
	cfg.FallbackProviders = nil
	cfg.DisableModelFallback = true
	cfg.DefaultRPCURL = ""
	cfg.LLMAPIKey = ""
	engine := NewEngine(cfg, store)
	engine.localEvaluation = &profile
	return engine, nil
}
