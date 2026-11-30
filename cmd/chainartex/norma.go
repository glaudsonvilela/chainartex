package main

import (
	"chainartex/internal/config"
	"chainartex/internal/normaruntime"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	normallm "github.com/Autumn-27/norma/llm"
	"os"
	"time"
)

func runNormaReview(cfg config.Config, args []string) error {
	flags := flag.NewFlagSet("norma-review", flag.ContinueOnError)
	target := flags.String("target", "", "Local Solidity fixture directory")
	objective := flags.String("objective", "Describe the local contracts and identify assumptions requiring tests; do not assert vulnerabilities.", "Local source review objective")
	state := flags.String("state", "", "Optional private transcript directory")
	resume := flags.String("resume", "", "Explicit session ID to resume")
	turns := flags.Int("turns", 12, "Maximum model turns (1-50)")
	timeout := flags.Duration("timeout", 2*time.Minute, "Total deadline")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *target == "" || *turns < 1 || *turns > 50 || *timeout <= 0 {
		return fmt.Errorf("valid --target, --turns and --timeout required")
	}
	if cfg.LLMBaseURL == "" || cfg.LLMModel == "" || cfg.LLMProvider == "heuristic" {
		return fmt.Errorf("configure the LLM endpoint and model explicitly")
	}
	format := normallm.FormatOpenAI
	if cfg.LLMProvider == "anthropic" {
		format = normallm.FormatAnthropic
	}
	provider, err := normallm.NewProvider(normallm.Config{Format: format, BaseURL: cfg.LLMBaseURL, APIKey: cfg.LLMAPIKey, Model: cfg.LLMModel, MaxRetries: 1, EmptyResponseRetries: -1})
	if err != nil {
		return err
	}
	result, err := normaruntime.Run(context.Background(), normaruntime.Options{Provider: provider, Root: *target, StateDir: *state, ResumeID: *resume, MaxTurns: *turns, Timeout: *timeout}, *objective)
	if encodeErr := json.NewEncoder(os.Stdout).Encode(result); encodeErr != nil {
		return encodeErr
	}
	if err != nil {
		return err
	}
	if result.Reason != "completed" {
		return fmt.Errorf("review incomplete: %s", result.Reason)
	}
	return nil
}
