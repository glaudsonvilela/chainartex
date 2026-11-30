package agent

import (
	"chainartex/internal/config"
	"chainartex/internal/graph"
	"chainartex/internal/storage"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Opt-in smoke of the real provider through the application planner. Uses a
// private temporary database and synthetic local source; never production state.
func TestNormaLiveLocalProvider(t *testing.T) {
	if os.Getenv("CHAINARTEX_LIVE_NORMA_TEST") != "1" {
		t.Skip("explicit live-provider opt-in required")
	}
	cfg := config.Load()
	if cfg.LLMAPIKey == "" || !strings.Contains(strings.ToLower(cfg.LLMModel), "minimax") {
		t.Fatal("configured MiniMax credential/model required")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "fixture")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Fixture.sol"), []byte("pragma solidity ^0.8.20; contract Fixture { function answer() external pure returns (uint256) { return 42; } }"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg.WorkspaceDir = filepath.Join(dir, "workspaces")
	cfg.DBPath = filepath.Join(dir, "test.sqlite")
	cfg.MaxTurns = 8
	cfg.MaxTokenBudget = 40000
	cfg.DisableModelFallback = true
	cfg.FastWorkers = false
	cfg.FastPlanner = false
	cfg.FallbackProviders = nil
	store, err := storage.Open(cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	e := NewEngine(cfg, store)
	noHunt := false
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	start := time.Now()
	snap, err := e.RunAuditSync(ctx, StartAuditRequest{TargetPath: root, Objective: "Smoke de compatibilidade: use read_code para ler Fixture.sol e descreva o retorno de answer. Não execute testes, não delegue, não crie hipóteses ou achados. Encerre usando finish, informando que somente a leitura foi validada e nenhuma propriedade de segurança foi testada.", HuntMode: &noHunt})
	checkpoints, checkpointErr := store.ListCheckpoints(snap.Session.ID)
	readCalls := 0
	for _, cp := range checkpoints {
		if cp.Action == "read_code" && cp.Status == "completed" {
			readCalls++
		}
	}
	report := map[string]any{"model": cfg.LLMModel, "provider": cfg.LLMProvider, "status": snap.Session.Status, "turns": snap.Session.CurrentTurn, "tokens": snap.Session.TokensUsed, "seconds": time.Since(start).Seconds(), "read_calls": readCalls, "scope": "synthetic local read/finish; no workers/prover or discovery measurement"}
	if dest := os.Getenv("CHAINARTEX_LIVE_REPORT"); dest != "" {
		data, _ := json.MarshalIndent(report, "", "  ")
		if writeErr := os.WriteFile(dest, data, 0600); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	if err != nil {
		t.Fatal("local provider smoke failed; inspect private fixture diagnostics")
	}
	if checkpointErr != nil || readCalls == 0 {
		t.Fatal("no completed read_code checkpoint")
	}
	if snap.Session.Status != graph.AuditCompleted {
		t.Fatalf("local smoke status: %s", snap.Session.Status)
	}
	for _, n := range snap.ExplorationNodes {
		if n.Kind == "finding" && n.Status == "confirmed" {
			t.Fatal("source-only smoke produced confirmed finding")
		}
	}
}
