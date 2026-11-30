package agent

import (
	"chainartex/internal/config"
	"chainartex/internal/graph"
	"chainartex/internal/llm"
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

// Exercises role protocols and conservative adjudication with a synthetic
// negative case. It does not measure discovery or executable PoC quality.
func TestNormaLiveRoleProtocols(t *testing.T) {
	if os.Getenv("CHAINARTEX_LIVE_NORMA_TEST") != "1" {
		t.Skip("explicit live-provider opt-in required")
	}
	cfg := config.Load()
	if cfg.LLMAPIKey == "" || !strings.Contains(strings.ToLower(cfg.LLMModel), "minimax") {
		t.Fatal("configured MiniMax required")
	}
	root := t.TempDir()
	source := "pragma solidity ^0.8.20;\ncontract Fixture {\n function answer() external pure returns(uint256) { return 42; }\n}\n"
	if err := os.WriteFile(filepath.Join(root, "Fixture.sol"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	cfg.WorkspaceDir = t.TempDir()
	store, err := storage.Open(filepath.Join(t.TempDir(), "roles.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sess := graph.AuditSession{ID: "local-role-smoke", TargetPath: root, Status: graph.AuditRunning, MaxTurns: 20, MaxTokenBudget: 80000}
	if err := store.CreateAudit(sess); err != nil {
		t.Fatal(err)
	}
	engine := NewEngine(cfg, store)
	client := llm.NewClient(cfg.LLMProvider, cfg.LLMBaseURL, cfg.LLMAPIKey, cfg.LLMModel)
	guard := NewExecutionGuard(20, 80000)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	start := time.Now()
	workerRead, workerDone, proverRead, proverDone := false, false, false, false
	engine.runNormaAnchoredWorker(ctx, &sess, root, client, guard, "fixture-reader", WorkerIntent{ID: "read-fixture"}, "Teste local de protocolo. Leia Fixture.sol com read_code exatamente uma vez e depois chame done. Não use outras ferramentas; nenhuma hipótese de vulnerabilidade foi atribuída.", func(_ context.Context, step plannerStep) (string, bool) {
		switch step.Action {
		case "read_code":
			workerRead = true
			return engine.toolReadCodeOutcome(step, root, "Fixture.sol", 1, 20), false
		case "done":
			workerDone = true
			return "Leitura concluída; nenhuma prova de segurança.", true
		default:
			step.outcome("rejected", "fixture_scope", "Use read_code then done.")
			return "Fora do escopo deste teste de protocolo.", false
		}
	})
	err = engine.runNormaLocalProver(ctx, &sess, root, client, guard, "Leia Fixture.sol com read_code uma vez. A alegação de dreno é apenas uma hipótese sem teste e não existe função de transferência neste contrato. Não gere testes: conclua com conclude_unverifiable porque não há prova executável. Estamos validando apenas o protocolo conservador.", func(_ context.Context, step plannerStep) (string, bool) {
		switch step.Action {
		case "read_code":
			proverRead = true
			return engine.toolReadCodeOutcome(step, root, "Fixture.sol", 1, 20), false
		case "conclude_unverifiable":
			proverDone = true
			return "Evidência executável ausente.", true
		default:
			step.outcome("rejected", "fixture_scope", "Use read_code then conclude_unverifiable.")
			return "Fora do escopo deste teste de protocolo.", false
		}
	})
	finding := graph.ExplorationNode{ID: "negative-fixture", Title: "Alegação sem suporte de transferência", Severity: "high", Description: "A alegação de que answer transfere fundos é falsa: a única função é external pure e retorna 42. Nenhuma transferência, saldo ou chamada externa existe.", Evidence: map[string]any{"file": "Fixture.sol", "impact": "Nenhum impacto demonstrado"}}
	verdict, judgeTokens := RunLLMJudgeReviewWithContext(ctx, client.WithoutTools(), finding, source, "Nenhum teste executável ou evidência de transferência existe.", false)
	report := map[string]any{"model": cfg.LLMModel, "seconds": time.Since(start).Seconds(), "worker_read": workerRead, "worker_done": workerDone, "prover_read": proverRead, "prover_done": proverDone, "judge_available": verdict.JudgeAvailable, "judge_approved": verdict.Approved, "role_tokens": sess.TokensUsed, "judge_tokens": judgeTokens, "scope": "role protocol smoke, source-only negative fixture, not a discovery or full executable-proof benchmark"}
	if dest := os.Getenv("CHAINARTEX_LIVE_REPORT"); dest != "" {
		data, _ := json.MarshalIndent(report, "", "  ")
		if err := os.WriteFile(dest, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err != nil || !workerRead || !workerDone || !proverRead || !proverDone || !verdict.JudgeAvailable || verdict.Approved {
		t.Fatal("role protocol/negative adjudication validation failed; see aggregate report")
	}
}
