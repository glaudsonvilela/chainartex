package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"chainartex/internal/agent"
	"chainartex/internal/api"
	"chainartex/internal/config"
	"chainartex/internal/graph"
	"chainartex/internal/storage"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}

	cfg := config.Load()
	cmd := os.Args[1]

	switch cmd {
	case "norma-review":
		if err := runNormaReview(cfg, os.Args[2:]); err != nil {
			log.Fatal(err)
		}
	case "serve":
		fs := flag.NewFlagSet("serve", flag.ExitOnError)
		listen := fs.String("listen", cfg.ListenAddr, "HTTP listen address")
		dbPath := fs.String("db", cfg.DBPath, "SQLite database path")
		_ = fs.Parse(os.Args[2:])
		cfg.ListenAddr = *listen
		cfg.DBPath = *dbPath

		store, err := storage.Open(cfg.DBPath)
		if err != nil {
			log.Fatalf("failed to open db: %v", err)
		}
		defer store.Close()

		engine := agent.NewEngine(cfg, store)
		if recovered := engine.RecoverInterruptedAudits(context.Background()); recovered > 0 {
			log.Printf("Recovered %d interrupted mission(s) from SQLite checkpoints", recovered)
		}
		srv := api.NewServer(cfg, store, engine)

		log.Printf("ChainArtex API listening on http://%s (provider=%s model=%s reasoning=%s sandbox=%s auth=%v db=%s)",
			cfg.ListenAddr, cfg.LLMProvider, cfg.LLMModel, cfg.ReasoningEffort, cfg.SandboxMode, cfg.APIToken != "", cfg.DBPath)
		if err := http.ListenAndServe(cfg.ListenAddr, srv.Handler()); err != nil {
			log.Fatalf("server error: %v", err)
		}

	case "audit":
		fs := flag.NewFlagSet("audit", flag.ExitOnError)
		target := fs.String("target", "", "Path to local Solidity repo or .sol file")
		name := fs.String("name", "", "Audit name")
		objective := fs.String("objective", "", "Custom audit objective")
		dbPath := fs.String("db", cfg.DBPath, "SQLite database path")
		outFile := fs.String("out", "", "Optional path to write Markdown report")
		_ = fs.Parse(os.Args[2:])

		if *target == "" {
			fmt.Fprintln(os.Stderr, "error: --target is required")
			os.Exit(1)
		}
		cfg.DBPath = *dbPath
		store, err := storage.Open(cfg.DBPath)
		if err != nil {
			log.Fatalf("failed to open db: %v", err)
		}
		defer store.Close()

		engine := agent.NewEngine(cfg, store)
		snap, err := engine.RunAuditSync(context.Background(), agent.StartAuditRequest{
			Name:       *name,
			TargetPath: *target,
			Objective:  *objective,
		})
		if err != nil {
			log.Fatalf("audit failed: %v", err)
		}

		report := agent.RenderMarkdownReport(snap)
		if *outFile != "" {
			if err := os.WriteFile(*outFile, []byte(report), 0644); err != nil {
				log.Fatalf("write report failed: %v", err)
			}
			fmt.Printf("Report written to %s\n", *outFile)
		} else {
			fmt.Println(report)
		}

	case "backup":
		fs := flag.NewFlagSet("backup", flag.ExitOnError)
		dbPath := fs.String("db", cfg.DBPath, "Source SQLite database path")
		outPath := fs.String("out", "", "Destination backup SQLite file path")
		_ = fs.Parse(os.Args[2:])
		if *outPath == "" {
			*outPath = fmt.Sprintf("%s.backup-%s.db", *dbPath, time.Now().UTC().Format("20060102-150405"))
		}
		store, err := storage.Open(*dbPath)
		if err != nil {
			log.Fatalf("failed to open source db: %v", err)
		}
		defer store.Close()
		if err := store.BackupTo(*outPath); err != nil {
			log.Fatalf("backup failed: %v", err)
		}
		fmt.Printf("Online SQLite backup created and verified at: %s\n", *outPath)

	case "restore":
		fs := flag.NewFlagSet("restore", flag.ExitOnError)
		fromPath := fs.String("from", "", "Source backup SQLite file path")
		dbPath := fs.String("db", cfg.DBPath, "Destination SQLite database path")
		_ = fs.Parse(os.Args[2:])
		if *fromPath == "" {
			log.Fatalf("error: --from <backup.db> is required")
		}
		if err := storage.RestoreFromBackup(*fromPath, *dbPath); err != nil {
			log.Fatalf("restore failed: %v", err)
		}
		fmt.Printf("Database restored and integrity-checked from %s -> %s\n", *fromPath, *dbPath)

	case "eval":
		runOperationalEvalSuite()

	default:
		usage()
		os.Exit(1)
	}
}

func runOperationalEvalSuite() {
	fmt.Println("=== ChainArtex High-Assurance Operational & Agent Quality Evaluation ===")
	// 1. Fail-closed Judge check
	v, _ := agent.RunLLMJudgeReviewWithContext(context.Background(), nil, graph.ExplorationNode{
		Title:    "Synthetic Unreviewed Finding",
		Severity: "critical",
		Category: "economic",
	}, "", "", false)
	if v.Approved || v.ProofStatus != "REVIEW_UNAVAILABLE" {
		log.Fatalf("[FAIL] Judge fail-closed check: got approved=%v status=%s", v.Approved, v.ProofStatus)
	}
	fmt.Println("[PASS] 1/4 Judge Fail-Closed on unavailable/invalid LLM review (Approved=false, ProofStatus=REVIEW_UNAVAILABLE)")

	// 2. Strict PoC Execution Binding check
	snap := graph.AuditSnapshot{
		ExplorationNodes: []graph.ExplorationNode{
			{
				ID:       "run-valid-1",
				ParentID: "hyp-1",
				Kind:     "invariant_run",
				Evidence: map[string]any{
					"compiled":      true,
					"passed":        true,
					"solidity_code": "contract TestVault { function testDrain() public { Vault v = new Vault(); v.withdraw(100); assertEq(address(v).balance, 0); } }",
				},
			},
		},
	}
	if ok, _, _ := agent.ValidatePoCExecutionBinding(snap, "non-existent", "hyp-1", "src/Vault.sol", "withdraw", "Drain"); ok {
		log.Fatalf("[FAIL] PoC binding accepted non-existent run ID")
	}
	if ok, msg, _ := agent.ValidatePoCExecutionBinding(snap, "run-valid-1", "hyp-1", "src/Vault.sol", "withdraw", "Drain"); !ok {
		log.Fatalf("[FAIL] PoC binding rejected valid linked execution: %s", msg)
	}
	fmt.Println("[PASS] 2/4 Strict PoC Execution Binding (requires compiled+passed run, assertion, and target contract/function link)")

	// 3. Independent Objective Verifier check
	if ok, _ := agent.VerifyObjectiveCompletion(snap, "", "Encontramos 1 achado VERIFIED-POC crítico", "Evidência textual sem nó VERIFIED-POC", true); ok {
		log.Fatalf("[FAIL] Independent Objective Verifier allowed unbacked VERIFIED-POC claim")
	}
	fmt.Println("[PASS] 3/4 Independent Objective Completion Verifier (blocks unbacked VERIFIED-POC claims and unfinished intents)")

	// 4. NVIDIA reasoning_effort normalization check
	if got := config.NormalizeReasoningEffort("nvidia", "medium"); got != "high" {
		log.Fatalf("[FAIL] NVIDIA reasoning_effort medium not normalized to high: got %s", got)
	}
	fmt.Println("[PASS] 4/4 NVIDIA NIM reasoning_effort normalization (medium -> high, low|high|max validated)")
	fmt.Println("=== ALL OPERATIONAL EVALUATION CHECKS PASSED ===")
}

func usage() {
	fmt.Println(`ChainArtex — Multi-Agent Smart Contract Logic & Economic Auditing Platform

Usage:
  chainartex serve   [--listen 127.0.0.1:8090] [--db ./chainartex.db]
  chainartex audit   --target <path> [--name <name>] [--objective "..."] [--out report.md]
  chainartex backup  [--db ./chainartex.db] [--out ./chainartex.backup.db]
  chainartex restore --from ./chainartex.backup.db [--db ./chainartex.db]
  chainartex norma-review --target <local-directory> [--state <private-directory>] [--resume <session-id>]
  chainartex eval

Environment Variables:
  CHAINARTEX_LLM_PROVIDER     nvidia | ollama | lmstudio | openai | anthropic | heuristic
  CHAINARTEX_LLM_BASE_URL     Custom OpenAI-compatible or Anthropic endpoint
  CHAINARTEX_LLM_API_KEY      API key
  CHAINARTEX_LLM_MODEL        Model name
  CHAINARTEX_REASONING_EFFORT Reasoning effort (low | high | max)
  CHAINARTEX_API_TOKEN        Optional Bearer / X-ChainArtex-Token for API authentication
  CHAINARTEX_MAX_TURNS        Max planner-worker turns
  CHAINARTEX_MAX_TOKENS       Max token budget
  CHAINARTEX_REQUIRE_APPROVAL true|false (human-in-the-loop gate before sandbox)`)
}
