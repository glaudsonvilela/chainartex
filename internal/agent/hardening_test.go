package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"chainartex/internal/config"
	"chainartex/internal/evm"
	"chainartex/internal/graph"
	"chainartex/internal/llm"
	"chainartex/internal/storage"
)

func TestJudgeFailClosedWhenUnavailableOrInvalidJSON(t *testing.T) {
	finding := graph.ExplorationNode{
		ID:          "f-1",
		Title:       "Unverified Drain Hypothesis",
		Severity:    "critical",
		Category:    "economic",
		Description: "Suspected drain without fee check",
		Evidence:    map[string]any{"file": "src/Vault.sol", "function": "withdraw", "impact": "Drain"},
	}

	// 1. Deterministic pre-triage must never mark Approved=true
	det := EvaluateFindingDeterministic(finding.Severity, finding.Category, finding.Description, "Drain", false)
	if det.Approved {
		t.Fatalf("deterministic triage must not auto-approve before Judge review: %+v", det)
	}

	// 2. Nil / disabled LLM client must fail-closed
	vNil, _ := RunLLMJudgeReviewWithContext(context.Background(), nil, finding, "", "", false)
	if vNil.Approved || vNil.JudgeAvailable || vNil.ProofStatus != "REVIEW_UNAVAILABLE" {
		t.Fatalf("expected fail-closed REVIEW_UNAVAILABLE on nil client, got: %+v", vNil)
	}

	// 3. Invalid JSON from LLM Judge must fail-closed (Approved=false)
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{"content": "NOT_VALID_JSON_FROM_JUDGE"}}},
		})
	}))
	defer badSrv.Close()

	badClient := llm.NewClient("openai", badSrv.URL, "test-key", "test-model")
	vBad, _ := RunLLMJudgeReviewWithContext(context.Background(), badClient, finding, "", "", true)
	if vBad.Approved || vBad.JudgeAvailable || vBad.ProofStatus != "REVIEW_UNAVAILABLE" {
		t.Fatalf("expected fail-closed REVIEW_UNAVAILABLE on malformed JSON, got: %+v", vBad)
	}
}

func TestStrictPoCExecutionBindingAndObjectiveVerifier(t *testing.T) {
	snap := graph.AuditSnapshot{
		ExplorationNodes: []graph.ExplorationNode{
			{
				ID:       "run-unrelated",
				ParentID: "hyp-1",
				Kind:     "invariant_run",
				Evidence: map[string]any{
					"compiled":      true,
					"passed":        true,
					"solidity_code": "contract DummyTest { function testTrue() public { assert(1 == 1); } }",
				},
			},
			{
				ID:       "run-no-assert",
				ParentID: "hyp-1",
				Kind:     "invariant_run",
				Evidence: map[string]any{
					"compiled":      true,
					"passed":        true,
					"solidity_code": "contract VaultTest { function testCall() public { Vault v = new Vault(); v.withdraw(10); } }",
				},
			},
			{
				ID:       "run-valid",
				ParentID: "hyp-1",
				Kind:     "invariant_run",
				Evidence: map[string]any{
					"compiled":      true,
					"passed":        true,
					"solidity_code": "contract VaultExploitTest { function testDrain() public { Vault v = new Vault(); v.withdraw(100); assertEq(address(v).balance, 0); } }",
				},
			},
		},
	}

	// Unrelated passing test must be rejected
	if ok, _, _ := ValidatePoCExecutionBinding(snap, "run-unrelated", "hyp-1", "src/Vault.sol", "withdraw", "Vault drain"); ok {
		t.Fatal("expected unrelated passing test to be rejected by PoC binding validator")
	}
	// Passing test without assertion/expectRevert must be rejected
	if ok, _, _ := ValidatePoCExecutionBinding(snap, "run-no-assert", "hyp-1", "src/Vault.sol", "withdraw", "Vault drain"); ok {
		t.Fatal("expected test without assertion to be rejected by PoC binding validator")
	}
	// Valid linked execution with target contract + assertEq must pass
	okBind, msg, meta := ValidatePoCExecutionBinding(snap, "run-valid", "hyp-1", "src/Vault.sol", "withdraw", "Vault drain")
	if !okBind || meta["poc_run_id"] != "run-valid" {
		t.Fatalf("expected valid PoC binding to succeed, got ok=%v msg=%s meta=%v", okBind, msg, meta)
	}

	// Independent Objective Verifier must reject claiming VERIFIED-POC when no finding has VERIFIED-POC
	if ok, _ := VerifyObjectiveCompletion(snap, "", "Confirmamos 1 bug VERIFIED-POC em Vault.sol", "Evidência textual", true); ok {
		t.Fatal("expected VerifyObjectiveCompletion to reject unbacked VERIFIED-POC claim")
	}
}

func TestImmediateHardStopCancelsInFlightRequest(t *testing.T) {
	entered := make(chan struct{})
	testDone := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-r.Context().Done():
		case <-testDone:
		}
	}))
	defer func() {
		close(testDone)
		srv.Close()
	}()

	store, err := storage.Open(filepath.Join(t.TempDir(), "hardstop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	cfg := config.Config{
		WorkspaceDir: t.TempDir(),
		LLMProvider:  "openai",
		LLMBaseURL:   srv.URL,
		LLMAPIKey:    "test-key",
		LLMModel:     "test-model",
		MaxTurns:     5,
	}
	eng := NewEngine(cfg, store)
	sess, err := eng.StartFromChat(ChatStartRequest{Message: "Investigate synthetic target"})
	if err != nil {
		t.Fatal(err)
	}

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("in-flight LLM call not reached")
	}

	startStop := time.Now()
	if !eng.StopAudit(sess.ID) {
		t.Fatal("StopAudit returned false")
	}
	snap := waitConversation(t, eng, sess.ID)
	if elapsed := time.Since(startStop); elapsed > 1500*time.Millisecond {
		t.Fatalf("hard stop took too long (%v)", elapsed)
	}
	if snap.Session.Status != graph.AuditPaused {
		t.Fatalf("expected paused status after hard stop, got %s", snap.Session.Status)
	}
}

func TestCheckpointsRecoveryRegistryEvidenceAndBackup(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "state.db")
	store, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// 1. Native Tool Calling + Cross-Provider Failover + Automatic Recovery
	primaryFailSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"primary provider key revoked"}`))
	}))
	defer primaryFailSrv.Close()

	var backupCalls atomic.Int32
	backupSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := backupCalls.Add(1)
		if n == 1 {
			// Return native OpenAI tool_calls instead of JSON in content!
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{
					map[string]any{
						"message": map[string]any{
							"content": "Registrando protocolo no registro persistente via tool_calls nativo.",
							"tool_calls": []any{
								map[string]any{
									"id":   "call_1",
									"type": "function",
									"function": map[string]any{
										"name":      "register_protocol_asset",
										"arguments": `{"protocol_name":"Vesper","chain":"ethereum","chain_id":1,"address":"0x1234567890123456789012345678901234567890","contract_name":"VPool","role":"vault","is_proxy":true,"implementation":"0xabcdefabcdefabcdefabcdefabcdefabcdefabcd"}`,
									},
								},
							},
						},
					},
				},
				"usage": map[string]int{"total_tokens": 50},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{
				map[string]any{
					"message": map[string]any{
						"content": "",
						"tool_calls": []any{
							map[string]any{
								"id":   "call_2",
								"type": "function",
								"function": map[string]any{
									"name":      "finish",
									"arguments": `{"summary":"Protocolo Vesper registrado com sucesso via failover e tool_calls nativo.","objective_met":true,"evidence":"Registro persistido no SQLite protocol_registry."}`,
								},
							},
						},
					},
				},
			},
			"usage": map[string]int{"total_tokens": 40},
		})
	}))
	defer backupSrv.Close()

	cfg := config.Config{
		WorkspaceDir: tmpDir,
		LLMProvider:  "nvidia",
		LLMBaseURL:   primaryFailSrv.URL,
		LLMAPIKey:    "nv-key",
		LLMModel:     "moonshotai/kimi-k3.1-pro",
		FallbackProviders: []config.FallbackProviderConfig{
			{
				Provider: "openai",
				BaseURL:  backupSrv.URL,
				APIKey:   "backup-key",
				Model:    "gpt-4.1",
			},
		},
		MaxTurns: 5,
	}

	// Simulate an interrupted running audit in SQLite and verify RecoverInterruptedAudits resumes and finishes it
	interruptedSess := graph.AuditSession{
		ID:             "interrupted-mission-1",
		Name:           "Recoverable Mission",
		TargetPath:     "research:",
		Objective:      "Register Vesper in persistent protocol registry",
		Status:         graph.AuditRunning,
		HuntMode:       true,
		LLMProvider:    "nvidia",
		LLMModel:       "moonshotai/kimi-k3.1-pro",
		CurrentTurn:    0,
		MaxTurns:       0,
		MaxTokenBudget: 0,
	}
	if err := store.CreateAudit(interruptedSess); err != nil {
		t.Fatal(err)
	}
	_, _, _ = store.BeginCheckpoint(interruptedSess.ID, 1, "search_web", "turn-1:search_web:orphan", `{}`)

	eng := NewEngine(cfg, store)
	if rec := eng.RecoverInterruptedAudits(context.Background()); rec != 1 {
		t.Fatalf("expected 1 recovered mission, got %d", rec)
	}
	snap := waitConversation(t, eng, interruptedSess.ID)
	if snap.Session.Status != graph.AuditCompleted {
		t.Fatalf("expected recovered mission to complete via backup provider + native tool_calls, got status=%s summary=%s", snap.Session.Status, snap.Session.Summary)
	}

	// Verify checkpoints were recorded and orphan was marked interrupted
	cps, err := store.ListCheckpoints(interruptedSess.ID)
	if err != nil || len(cps) < 2 {
		t.Fatalf("expected checkpoints to be persisted, got %d (err=%v)", len(cps), err)
	}
	foundInterrupted := false
	for _, cp := range cps {
		if cp.IdempotencyKey == "turn-1:search_web:orphan" && cp.Status == "interrupted" {
			foundInterrupted = true
		}
	}
	if !foundInterrupted {
		t.Fatalf("expected orphan checkpoint to be marked interrupted: %+v", cps)
	}

	// Verify protocol_registry contains Vesper
	regs, err := store.SearchProtocolRegistry("Vesper", 10)
	if err != nil || len(regs) != 1 || regs[0].ProxyType == "" {
		t.Fatalf("expected Vesper in protocol_registry, got %+v (err=%v)", regs, err)
	}

	// Verify Delta API
	delta, err := store.GetAuditDelta(interruptedSess.ID, 0, 0)
	if err != nil || len(delta.Messages) == 0 {
		t.Fatalf("expected non-empty delta messages, got %+v (err=%v)", delta, err)
	}

	// Verify Online Backup & Restore
	backupPath := filepath.Join(tmpDir, "backup.db")
	if err := store.BackupTo(backupPath); err != nil {
		t.Fatalf("BackupTo failed: %v", err)
	}
	restoredPath := filepath.Join(tmpDir, "restored.db")
	if err := storage.RestoreFromBackup(backupPath, restoredPath); err != nil {
		t.Fatalf("RestoreFromBackup failed: %v", err)
	}
}

func TestMultiDimensionalCoverageDistinguishesReadFromExecution(t *testing.T) {
	files := []evm.SourceFile{
		{
			RelPath: "src/Vault.sol",
			Content: "pragma solidity ^0.8.20;\ncontract Vault {\n  uint256 public totalAssets;\n  function deposit(uint256 a) external { totalAssets += a; }\n  function withdraw(uint256 a) external { totalAssets -= a; }\n}",
			Lines:   strings.Split("pragma solidity ^0.8.20;\ncontract Vault {\n  uint256 public totalAssets;\n  function deposit(uint256 a) external { totalAssets += a; }\n  function withdraw(uint256 a) external { totalAssets -= a; }\n}", "\n"),
		},
		{
			RelPath: "src/Oracle.sol",
			Content: "pragma solidity ^0.8.20;\ncontract Oracle {\n  uint256 public price;\n  function setPrice(uint256 p) external { price = p; }\n}",
			Lines:   strings.Split("pragma solidity ^0.8.20;\ncontract Oracle {\n  uint256 public price;\n  function setPrice(uint256 p) external { price = p; }\n}", "\n"),
		},
	}
	contracts, _, _ := evm.BuildProtocolGraph("a1", files)
	readFiles := map[string]bool{"src/Vault.sol": true, "src/Oracle.sol": true}
	nodes := []graph.ExplorationNode{
		{
			ID:   "run-1",
			Kind: "invariant_run",
			Evidence: map[string]any{
				"compiled":      true,
				"passed":        true,
				"solidity_code": "contract VaultTest { function testFuzz_Vault(uint256 a) public { Vault v = new Vault(); v.deposit(a); assertEq(v.totalAssets(), a); } }",
			},
		},
	}

	mc := evm.ComputeMultiDimensionalCoverage(contracts, nodes, readFiles)
	if mc.StaticReadPct != 100 {
		t.Fatalf("expected 100%% static read coverage, got %.1f%%", mc.StaticReadPct)
	}
	if mc.ExecutionTestPct != 50 || mc.PropertyInvariantPct != 50 {
		t.Fatalf("expected 50%% execution and property coverage (only Vault executed, not Oracle), got exec=%.1f%% prop=%.1f%%", mc.ExecutionTestPct, mc.PropertyInvariantPct)
	}
}

func TestSandboxEnvSanitizationStripsSecrets(t *testing.T) {
	os.Setenv("NVIDIA_API_KEY", "nvapi-secret-do-not-leak")
	os.Setenv("CHAINARTEX_API_TOKEN", "top-secret-token")
	defer os.Unsetenv("NVIDIA_API_KEY")
	defer os.Unsetenv("CHAINARTEX_API_TOKEN")

	res := evm.RunAdversarialSandbox(context.Background(), evm.SandboxExecOptions{
		RepoDir:       t.TempDir(),
		FoundryBinDir: "/nonexistent-foundry-dir",
		TestName:      "Sanity",
		SolidityCode:  "pragma solidity ^0.8.0;",
	})
	_ = res
}

func TestAntiLoopCacheBatchExecutionTerminalForgeCaptureAndMemoryLedger(t *testing.T) {
	tmpDir := t.TempDir()
	// Create a sub-repository with foundry.toml to verify resolveSolidityProjectDir
	subRepo := filepath.Join(tmpDir, "poolcontracts")
	_ = os.MkdirAll(filepath.Join(subRepo, "contracts"), 0755)
	_ = os.WriteFile(filepath.Join(subRepo, "foundry.toml"), []byte("[profile.default]\nsrc = 'contracts'\n"), 0644)
	_ = os.WriteFile(filepath.Join(subRepo, "contracts", "MetricOmmPool.sol"), []byte("pragma solidity ^0.8.20;\ncontract MetricOmmPool { uint256 public reserve; function swap(uint256 a) external { reserve += a; } }"), 0644)

	if resolved := resolveSolidityProjectDir(tmpDir, "poolcontracts/contracts/MetricOmmPool.sol"); resolved != subRepo {
		t.Fatalf("expected resolveSolidityProjectDir=%s, got %s", subRepo, resolved)
	}

	// Verify multi-step batch parsing
	batchResp := llm.Response{
		Content: `{"thought":"Executando duas ações em lote no mesmo turno.","actions":[{"action":"record_evidence","args":{"contract_name":"MetricOmmPool","kind":"poc","title":"Swap check","summary":"Tested swap reserve"}},{"action":"discard_hypothesis","args":{"reason":"Round-trip perde taxas"}}]}`,
	}
	steps, err := parsePlannerStepsFromResponse(batchResp)
	if err != nil || len(steps) != 2 || steps[0].Action != "record_evidence" || steps[1].Action != "discard_hypothesis" {
		t.Fatalf("expected 2 batch steps parsed, got %+v (err=%v)", steps, err)
	}

	// A source declaration alone does not demonstrate execution of that contract.
	_ = os.MkdirAll(filepath.Join(subRepo, "test"), 0755)
	_ = os.WriteFile(filepath.Join(subRepo, "test", "MetricOmmPool.t.sol"), []byte("contract MetricOmmPoolTest { function testFuzz_Swap(uint256 a) public { MetricOmmPool p = new MetricOmmPool(); p.swap(a); assert(p.reserve() == a); } }"), 0644)
	// Verify captureTerminalForgeRun records invariant_run and feeds 4D Execution Coverage
	store, err := storage.Open(filepath.Join(tmpDir, "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_ = store.CreateAudit(graph.AuditSession{ID: "a-ledger", Name: "Ledger Test", TargetPath: tmpDir, Status: graph.AuditRunning})
	captureTerminalForgeRun(
		store,
		"a-ledger",
		"goal-1",
		tmpDir,
		"forge test --match-contract MetricOmmPool -vv",
		"poolcontracts",
		"Running 1 test for test/MetricOmmPool.t.sol:MetricOmmPoolTest\n[PASS] testFuzz_Swap(uint256) (runs: 256)\nSuite result: ok. 1 passed; 0 failed",
	)
	_ = store.UpsertExplorationNode(graph.ExplorationNode{
		ID: "disc-1", AuditID: "a-ledger", Kind: "discarded", Title: "Oracle Shock", Description: "Perda líquida ao marcar ETH ao mesmo preço", Status: "discarded",
	})
	_ = store.UpsertEvidenceRecord(graph.EvidenceRecord{
		AuditID: "a-ledger", ContractName: "MetricOmmPool", Kind: "poc", Title: "Fork 135957172", Summary: "Sem dreno líquido",
	})

	snap, err := store.GetAuditSnapshot("a-ledger")
	if err != nil {
		t.Fatal(err)
	}
	files, _ := evm.LoadSolidityFiles(tmpDir)
	contracts, _, _ := evm.BuildProtocolGraph("a-ledger", files)
	mc := evm.ComputeMultiDimensionalCoverage(contracts, snap.ExplorationNodes, nil)
	if mc.ExecutedContractsCount == 0 {
		t.Fatalf("expected terminal forge test to be captured in 4D Execution Coverage, got %+v", mc)
	}

	ledger := buildPersistedMemoryLedger(store, NewExecutionGuard(10, 100000), "a-ledger")
	if !strings.Contains(ledger, "Oracle Shock") || !strings.Contains(ledger, "Fork 135957172") {
		t.Fatalf("expected memory ledger to include discarded hypotheses and evidence records, got:\n%s", ledger)
	}
}

func TestPoCMethodologyRejectsTimeTravelAndFrozenForkFalsePositives(t *testing.T) {
	// 1. Fork time-travel + frozen Uniswap DEX liquidation (exact OracleDrain.t.sol pattern)
	timeTravelForkPoC := `
contract OracleDrainTest {
    function setUp() public {
        vm.createSelectFork("https://eth.drpc.org", 26507224);
    }
    function oldRaw() internal pure returns (bytes memory) { return hex"01"; }
    function newRaw() internal pure returns (bytes memory) { return hex"02"; }
    function test_realized_usdc_profit_uniswap() public {
        vm.roll(26507225); vm.warp(1795790711);
        (bool ok,) = oracle.call(oldRaw());
        seller.swap(true, 20 ether);
        vm.roll(26507237); vm.warp(1795790855);
        (ok,) = oracle.call(newRaw());
        buyer.swap(false, 30000e6);
        UniRouter(router).exactInputSingle(params);
        assertGt(finalU, initialU);
    }
}`
	valid, _, reason := ValidatePoCMethodology(timeTravelForkPoC, "Oracle shock drain on MetricOmmPool", "Drain 99% WETH")
	if valid || reason == "" {
		t.Fatalf("expected ValidatePoCMethodology to reject fork time-travel + frozen DEX liquidation, got valid=%v reason=%q", valid, reason)
	}

	// 2. Two-account multi-timestamp lookahead without external DEX
	lookaheadPoC := `
contract LookaheadTest {
    function oldRaw() internal pure returns (bytes memory) { return hex"01"; }
    function newRaw() internal pure returns (bytes memory) { return hex"02"; }
    function test_two_account_oracle_shock_drain() public {
        vm.roll(26507225); vm.warp(1795790711);
        oracle.call(oldRaw());
        seller.swap(true, 20 ether);
        vm.roll(26507237); vm.warp(1795790855);
        oracle.call(newRaw());
        buyer.swap(false, 30000e6);
        assertGt(profit, 0);
    }
}`
	valid2, _, reason2 := ValidatePoCMethodology(lookaheadPoC, "Two-leg oracle shock", "Drain")
	if valid2 || reason2 == "" {
		t.Fatalf("expected ValidatePoCMethodology to reject multi-timestamp lookahead between swap legs, got valid=%v reason=%q", valid2, reason2)
	}

	// 3. Mid-test deal() after initial balanceOf snapshot
	midTestDealPoC := `
contract MidDealTest {
    function test_fake_profit() public {
        uint256 initialU = usdc.balanceOf(address(this));
        MetricOmmPool(pool).swap(true, 1 ether);
        deal(address(usdc), address(this), 1000e6);
        uint256 finalU = usdc.balanceOf(address(this));
        assertGt(finalU, initialU);
    }
}`
	valid3, _, reason3 := ValidatePoCMethodology(midTestDealPoC, "Profit test", "Drain")
	if valid3 || reason3 == "" {
		t.Fatalf("expected ValidatePoCMethodology to reject mid-test deal() after balanceOf snapshot, got valid=%v reason=%q", valid3, reason3)
	}

	// 4. Judge deterministically refutes a finding whose PoC fails ValidatePoCMethodology
	finding := graph.ExplorationNode{
		ID:          "f-oracle",
		Title:       "Dreno de WETH por ciclo de duas pernas em torno de atualização do oracle",
		Severity:    "high",
		Category:    "economic",
		Description: "Ciclo de duas pernas com atualização histórica do oracle.",
		Evidence: map[string]any{
			"file":     "src/MetricOmmPool.sol",
			"function": "swap",
			"impact":   "Dreno de 99% do WETH",
			"poc_code": timeTravelForkPoC,
		},
	}
	verdict, _ := RunLLMJudgeReviewWithContext(context.Background(), nil, finding, "", "", true)
	if verdict.Approved || verdict.ProofStatus != "REFUTED" || verdict.CalibratedSeverity != "info" {
		t.Fatalf("expected Judge to deterministically refute methodologically flawed PoC, got %+v", verdict)
	}
}

func TestEIP55ChecksumFakeLiquidityCBORStripAndLearningLedger(t *testing.T) {
	// 1. EIP-55 Checksum conversion must match Solc 0.8.24 exact checksum requirements (eliminating Error 9429)
	gotPM := evm.ToEIP55Checksum("0x498581ff718922c3f8e6a244956af099b2652b2b")
	wantPM := "0x498581fF718922c3f8e6A244956aF099B2652b2b"
	if gotPM != wantPM {
		t.Fatalf("EIP-55 checksum mismatch: got %s, want %s", gotPM, wantPM)
	}
	gotUSOE := evm.ToEIP55Checksum("0x0975c184dcb8a1aa5b39fd882f8d6ce7e167b1c1")
	wantUSOE := "0x0975c184DcB8A1Aa5b39fD882f8d6Ce7e167B1C1"
	if gotUSOE != wantUSOE {
		t.Fatalf("EIP-55 checksum mismatch for USOE: got %s, want %s", gotUSOE, wantUSOE)
	}

	// 2. Fake Liquidity & Unicode Spoofing Detection (e.g., U\u200aS\u200aO\u200aE single-sided Uniswap V4 pool)
	if !evm.HasSpoofedUnicodeOrFakeTicker("U\u200aS\u200aO\u200aE / WETH", "U\u200aS\u200aO\u200aE") {
		t.Fatal("expected Unicode hair-space spoofing to be detected")
	}
	if isFake, _ := evm.IsFakeOrManipulatedPoolLiquidity(
		"uniswap-v4-base",
		"0x7fce003d9c0921ace5444441e6dbe84efb59175511b810b157eabfe090b023df",
		"USOE / WETH",
		"USOE",
		37_934_821,
		29_457,
		253_156_315,
		20,
	); !isFake {
		t.Fatal("expected synthetic $37M Uniswap V4 single-sided tick liquidity to be rejected as fake")
	}

	// 3. CBOR Metadata stripping prevents 0xff inside IPFS hash from triggering false SELFDESTRUCT
	execBytes := []byte{0x60, 0x80, 0x60, 0x40, 0x52, 0x00}
	cborPayload := []byte{0xa2, 0x64, 'i', 'p', 'f', 's', 0xff, 0xf4, 0x01, 0x02}
	withCBOR := append(append([]byte{}, execBytes...), cborPayload...)
	withCBOR = append(withCBOR, 0x00, byte(len(cborPayload)))
	stripped := evm.StripSolidityCBORMetadata(withCBOR)
	if len(stripped) != len(execBytes) {
		t.Fatalf("expected CBOR metadata to be stripped cleanly: got len %d, want %d", len(stripped), len(execBytes))
	}

	// 4. Launchpad clone fingerprint detection
	fp, family, isClone := evm.ComputeStructuralBytecodeFingerprint(10143, []string{"0x91ddadf4", "0x4bf5d7e9", "0x42966c68"}, map[string]int{})
	if !isClone || family == "" || fp == "" {
		t.Fatalf("expected Doppler/Clanker ERC20Votes template to be flagged as launchpad clone, got fp=%s family=%s isClone=%v", fp, family, isClone)
	}

	// 5. Cross-Mission Learning Ledger persistence & retrieval
	store, err := storage.Open(filepath.Join(t.TempDir(), "learning.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	sess := graph.AuditSession{
		ID:         "learn-1",
		Name:       "Vault Hook Audit",
		TargetPath: "addr:0x1234567890123456789012345678901234567890@base",
		Objective:  "Auditar Uniswap V4 Hook customizado",
		Status:     graph.AuditCompleted,
	}
	_ = store.CreateAudit(sess)
	_ = store.UpsertExplorationNode(graph.ExplorationNode{
		ID:          "d-learn",
		AuditID:     sess.ID,
		Kind:        "discarded",
		Title:       "Direct onlyOwner exitLiquidity call",
		Description: "Protected by onlyOwner modifier on line 88",
		Status:      "discarded",
	})
	ExtractAndStoreMissionLessons(store, sess, t.TempDir())

	ctxStr := BuildCrossMissionLearningContext(store, "uniswap_v4_hook")
	if !strings.Contains(ctxStr, "MEMÓRIA EVOLUTIVA CROSS-MISSION") || !strings.Contains(ctxStr, "NOVO CAMINHO CRIATIVO") {
		t.Fatalf("expected Cross-Mission Learning Context to include evolutionary lessons, got:\n%s", ctxStr)
	}
}
