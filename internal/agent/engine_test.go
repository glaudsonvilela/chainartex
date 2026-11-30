package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"chainartex/internal/config"
	"chainartex/internal/evm"
	"chainartex/internal/graph"
	"chainartex/internal/storage"
)

func TestClosedLoopAuditWithInvariantsAndExternalTools(t *testing.T) {
	tmpDB := filepath.Join(t.TempDir(), "test.db")
	store, err := storage.Open(tmpDB)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	cfg := config.Load()
	cfg.LLMProvider = "heuristic"
	cfg.DBPath = tmpDB

	eng := NewEngine(cfg, store)
	target, err := filepath.Abs("../../examples/vulnerable-vault")
	if err != nil {
		t.Fatalf("abs path: %v", err)
	}

	snap, err := eng.RunAuditSync(context.Background(), StartAuditRequest{
		Name:       "MiniLendVault-FullTest",
		TargetPath: target,
	})
	if err != nil {
		t.Fatalf("RunAuditSync failed: %v", err)
	}
	if snap.Session.Status != graph.AuditCompleted {
		t.Fatalf("expected status completed, got %s (%s)", snap.Session.Status, snap.Session.Summary)
	}
	if len(snap.AssetNodes) == 0 {
		t.Fatalf("expected protocol asset nodes > 0")
	}

	findings := 0
	hasInvariantNode := false
	brokenCount := 0
	for _, n := range snap.ExplorationNodes {
		if n.Kind == "finding" {
			findings++
		}
		if n.Kind == "invariant_run" {
			hasInvariantNode = true
			if arr, ok := n.Evidence["broken_invariants"].([]any); ok {
				brokenCount = len(arr)
			}
		}
	}
	if findings < 4 {
		t.Fatalf("expected at least 4 deduplicated findings, got %d", findings)
	}
	if !hasInvariantNode {
		t.Fatalf("expected invariant_run node in exploration graph")
	}
	if brokenCount < 3 {
		t.Fatalf("expected Foundry invariant suite to prove at least 3 broken economic invariants on MiniLendVault, got %d", brokenCount)
	}
	if sol := ExtractInvariantSolidity(snap); sol == "" {
		t.Fatalf("expected generated Solidity invariant source to be stored")
	}
}

func TestAutonomousReActMultiTurnReasoningAndSelfCorrection(t *testing.T) {
	turn := 0
	var lastObservation string

	// Simulated OpenAI-compatible LLM server driving an 8-turn ReAct reasoning session
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Messages) > 0 {
			lastObservation = req.Messages[len(req.Messages)-1].Content
		}
		turn++

		var step map[string]any
		switch turn {
		case 1:
			step = map[string]any{
				"thought": "Vou listar os arquivos Solidity para mapear a superfície do protocolo.",
				"action":  "list_files",
				"args":    map[string]any{},
			}
		case 2:
			step = map[string]any{
				"thought": "Vou ler src/MiniLendVault.sol para inspecionar a aritmética de taxas e o controle de acesso.",
				"action":  "read_code",
				"args":    map[string]any{"file": "src/MiniLendVault.sol", "start_line": 1, "end_line": 75},
			}
		case 3:
			step = map[string]any{
				"thought": "Vi setProtocolFee sem modifier. Vou rastrear todas as referências a protocolFeeBps no repositório.",
				"action":  "search_symbol",
				"args":    map[string]any{"symbol": "protocolFeeBps"},
			}
		case 4:
			step = map[string]any{
				"thought": "Formulo a hipótese de que qualquer endereço externo pode alterar protocolFeeBps para 100%.",
				"action":  "propose_hypothesis",
				"args": map[string]any{
					"title":     "Unprotected setProtocolFee allows fee hijacking",
					"category":  "access_control",
					"severity":  "critical",
					"reasoning": "setProtocolFee(uint256) é external sem checagem de owner.",
				},
			}
		case 5:
			// Intentionally broken Solidity to verify self-correction loop!
			step = map[string]any{
				"thought": "Vou escrever um teste Foundry para provar a hipótese (com erro proposital de sintaxe para validar autocorreção).",
				"action":  "test_hypothesis_foundry",
				"args": map[string]any{
					"test_name":     "FeeHijackProof",
					"solidity_code": "pragma solidity ^0.8.24; contract Broken { function testFail() { BROKEN_SYNTAX }",
				},
			}
		case 6:
			if !strings.Contains(lastObservation, "compiled=false") {
				t.Errorf("expected turn 6 observation to report compiled=false, got: %s", lastObservation)
			}
			// Self-corrected Solidity proof that actually compiles and executes in Foundry!
			validSol := `// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;
import "../../src/MiniLendVault.sol";
interface Vm { function prank(address) external; }
contract FeeHijackProof {
    Vm constant vm = Vm(address(uint160(uint256(keccak256("hevm cheat code")))));
    function testProveUnprotectedFeeChange() public {
        MiniLendVault v = new MiniLendVault(address(1), address(2));
        vm.prank(address(0xBAD));
        v.setProtocolFee(9_999);
        require(v.protocolFeeBps() == 9_999, "expected fee hijacked");
    }
}`
			step = map[string]any{
				"thought": "O solc reportou erro de compilação no turno anterior. Corrigi o contrato de teste e vou reexecutar no Foundry.",
				"action":  "test_hypothesis_foundry",
				"args": map[string]any{
					"test_name":     "FeeHijackProof",
					"solidity_code": validSol,
				},
			}
		case 7:
			if !strings.Contains(lastObservation, "compiled=true, passed=true") {
				t.Errorf("expected turn 7 observation to report compiled=true, passed=true, got: %s", lastObservation)
			}
			step = map[string]any{
				"thought": "A prova Foundry compilou e passou, confirmando que qualquer usuário altera protocolFeeBps. Vou confirmar o achado.",
				"action":  "confirm_finding",
				"args": map[string]any{
					"title":       "Unprotected setProtocolFee Proven in Foundry",
					"severity":    "critical",
					"category":    "access_control",
					"file":        "src/MiniLendVault.sol",
					"line":        56,
					"function":    "setProtocolFee",
					"description": "Confirmado via prova Foundry que endereço não autorizado altera protocolFeeBps.",
					"impact":      "Drenagem econômica via alteração arbitrária da taxa do protocolo.",
					"remediation": "Adicionar modifier onlyOwner e limite máximo de taxa.",
				},
			}
		default:
			step = map[string]any{
				"thought": "Camada crítica provada em EVM com sucesso. Encerrando investigação.",
				"action":  "finish",
				"args":    map[string]any{"summary": "Investigação ReAct multi-turno provou vulnerabilidade crítica de controle de acesso no Foundry após autocorreção."},
			}
		}

		stepJSON, _ := json.Marshal(step)
		resp := map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": string(stepJSON)}},
			},
			"usage": map[string]any{"total_tokens": 350},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer mockLLM.Close()

	tmpDB := filepath.Join(t.TempDir(), "react.db")
	store, err := storage.Open(tmpDB)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	cfg := config.Load()
	cfg.DBPath = tmpDB
	eng := NewEngine(cfg, store)

	target, _ := filepath.Abs("../../examples/vulnerable-vault")
	sess, err := eng.buildSession(StartAuditRequest{
		Name:        "ReAct-SelfCorrect-Test",
		TargetPath:  target,
		LLMProvider: "openai",
		LLMBaseURL:  mockLLM.URL,
		LLMAPIKey:   "test-key",
		LLMModel:    "mock-reasoner",
		MaxTurns:    10,
	}, true)
	if err != nil {
		t.Fatalf("buildSession: %v", err)
	}
	_ = store.CreateAudit(sess)
	eng.sessionKeys[sess.ID] = sessionLLMOverride{APIKey: "test-key", BaseURL: mockLLM.URL}
	eng.runAutonomousReasoningLoop(context.Background(), sess, target, eng.clientForSession(sess))
	snap, err := store.GetAuditSnapshot(sess.ID)
	if err != nil {
		t.Fatalf("snapshot failed: %v", err)
	}
	if snap.Session.Status != graph.AuditCompleted {
		t.Fatalf("expected completed, got %s (%s)", snap.Session.Status, snap.Session.Summary)
	}
	if snap.Session.CurrentTurn != 8 {
		t.Fatalf("expected 8 reasoning turns, got %d", snap.Session.CurrentTurn)
	}

	provenFindings := 0
	for _, n := range snap.ExplorationNodes {
		if n.Kind == "finding" && n.Evidence["rule_id"] == "REACT-PROVEN" {
			provenFindings++
		}
	}
	if provenFindings != 1 {
		t.Fatalf("expected 1 REACT-PROVEN finding, got %d", provenFindings)
	}
}

func TestArtexDualGraphConcurrentWorkersAndGuards(t *testing.T) {
	// 1. Verify Execution Guards directly
	if _, err := ValidateReadPath("/tmp/repo", "../../etc/passwd"); err == nil {
		t.Fatalf("expected ValidateReadPath to block traversal")
	}
	if err := ValidateFoundryCode(`vm.ffi(cmd);`); err == nil {
		t.Fatalf("expected ValidateFoundryCode to block vm.ffi")
	}

	// 2. Simulate ARTEX Dual-Graph Planner (2 waves) + 2 Concurrent Workers
	plannerCalls := 0
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		sysPrompt := ""
		userPrompt := ""
		if len(req.Messages) > 0 {
			sysPrompt = req.Messages[0].Content
			userPrompt = req.Messages[len(req.Messages)-1].Content
		}

		var out map[string]any
		if strings.Contains(sysPrompt, "PLANNER CENTRAL") {
			plannerCalls++
			if plannerCalls == 1 {
				out = map[string]any{
					"thought": "Onda 1: despachando 2 workers concorrentes ancorados para investigar acesso e oráculo.",
					"done":    false,
					"intents": []map[string]any{
						{
							"anchor_asset_id": "",
							"title":           "Check Access Control on setProtocolFee",
							"focus":           "Verificar se setProtocolFee possui controle de acesso e provar no Foundry.",
							"category":        "access_control",
							"priority":        1,
						},
						{
							"anchor_asset_id": "",
							"title":           "Verify ETH Deposit Accounting",
							"focus":           "Checar se depositETH atualiza saldo corretamente e descartar se não houver bug isolado.",
							"category":        "accounting",
							"priority":        2,
						},
					},
				}
			} else {
				out = map[string]any{
					"thought": "Onda 2: ambos os intents foram concluídos com write-back no grafo. Encerrando.",
					"done":    true,
					"summary": "Ciclo ARTEX Dual-Graph provou 1 achado crítico e descartou 1 falso positivo em paralelo.",
					"intents": []any{},
				}
			}
		} else {
			// Concurrent Worker responses
			if strings.Contains(userPrompt, "setProtocolFee") || (len(req.Messages) >= 2 && strings.Contains(req.Messages[1].Content, "setProtocolFee")) {
				out = map[string]any{
					"thought": "Confirmando falta de controle de acesso em setProtocolFee.",
					"action":  "confirm_finding",
					"args": map[string]any{
						"title":       "Unprotected setProtocolFee (ARTEX Worker)",
						"severity":    "critical",
						"category":    "access_control",
						"file":        "src/MiniLendVault.sol",
						"line":        56,
						"function":    "setProtocolFee",
						"description": "Qualquer usuário altera protocolFeeBps.",
						"impact":      "Captura de taxas do protocolo.",
						"remediation": "Adicionar onlyOwner.",
					},
				}
			} else {
				out = map[string]any{
					"thought": "depositETH atualiza ethBalances corretamente; refutando hipótese isolada.",
					"action":  "discard_hypothesis",
					"args":    map[string]any{"reason": "depositETH incrementa corretamente ethBalances[msg.sender]."},
				}
			}
		}

		b, _ := json.Marshal(out)
		resp := map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": string(b)}}},
			"usage":   map[string]any{"total_tokens": 200},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer mockLLM.Close()

	tmpDB := filepath.Join(t.TempDir(), "artex_v2.db")
	store, err := storage.Open(tmpDB)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	cfg := config.Load()
	cfg.DBPath = tmpDB
	eng := NewEngine(cfg, store)

	target, _ := filepath.Abs("../../examples/vulnerable-vault")
	sess, err := eng.buildSession(StartAuditRequest{
		Name:        "ARTEX-DualGraph-Test",
		TargetPath:  target,
		LLMProvider: "openai",
		LLMBaseURL:  mockLLM.URL,
		LLMAPIKey:   "test-key",
		LLMModel:    "mock-artex",
		MaxTurns:    12,
	}, true)
	if err != nil {
		t.Fatalf("buildSession: %v", err)
	}
	_ = store.CreateAudit(sess)
	eng.sessionKeys[sess.ID] = sessionLLMOverride{APIKey: "test-key", BaseURL: mockLLM.URL}
	eng.runArtexDualGraphScheduler(context.Background(), sess, target, eng.clientForSession(sess))
	snap, err := store.GetAuditSnapshot(sess.ID)
	if err != nil {
		t.Fatalf("ARTEX v2 snapshot failed: %v", err)
	}
	if snap.Session.Status != graph.AuditCompleted {
		t.Fatalf("expected completed, got %s (%s)", snap.Session.Status, snap.Session.Summary)
	}

	var confirmed, discarded, anchored int
	for _, n := range snap.ExplorationNodes {
		if n.AnchorAssetID != "" {
			anchored++
		}
		if n.Kind == "finding" && n.Evidence["rule_id"] == "ARTEX-WORKER-PROVEN" {
			confirmed++
		}
		if n.Kind == "discarded" {
			discarded++
		}
	}
	if confirmed != 1 || discarded != 1 || anchored == 0 {
		t.Fatalf("expected confirmed=1, discarded=1, anchored>0; got confirmed=%d discarded=%d anchored=%d", confirmed, discarded, anchored)
	}
}

func TestHardhatAutoCompileFuzzerCallGraphCoverageAndJudge(t *testing.T) {
	// 1. Test Hardhat-layout auto-compilation + vendored remappings + stateful fuzzing in Foundry!
	hhDir := t.TempDir()
	// Create Hardhat contracts/ + contracts/dependencies/openzeppelin/
	_ = filepath.Join(hhDir, "contracts", "dependencies", "openzeppelin")
	writeTestFile(t, filepath.Join(hhDir, "contracts", "dependencies", "openzeppelin", "MathLib.sol"), `// SPDX-License-Identifier: MIT
pragma solidity ^0.8.20;
library MathLib {
    function feeOf(uint256 amt, uint256 bps) internal pure returns (uint256) {
        return (amt * bps) / 10_000;
    }
}`)
	writeTestFile(t, filepath.Join(hhDir, "contracts", "RealHardhatVault.sol"), `// SPDX-License-Identifier: MIT
pragma solidity ^0.8.20;
import "@openzeppelin/MathLib.sol";
contract RealHardhatVault {
    uint256 public totalAssets;
    function deposit(uint256 amount) external { totalAssets += amount; }
    function pricePerShare() external view returns (uint256) { return totalAssets; }
    function executeOperation(uint256 amt) external pure returns (uint256) { return MathLib.feeOf(amt, 50); }
}`)

	cfg := config.Load()
	fuzzCode := `// SPDX-License-Identifier: MIT
pragma solidity ^0.8.20;
import "../contracts/RealHardhatVault.sol";
contract HardhatFuzzTest {
    RealHardhatVault vault;
    function setUp() public { vault = new RealHardhatVault(); }
    function testFuzz_DepositConservesAssets(uint96 a, uint96 b) public {
        vault.deposit(a);
        vault.deposit(b);
        require(vault.totalAssets() == uint256(a) + uint256(b), "conservation violated");
    }
}`
	res := evm.RunAdversarialSandbox(context.Background(), evm.SandboxExecOptions{
		RepoDir:       hhDir,
		FoundryBinDir: cfg.FoundryBinDir,
		TestName:      "HardhatFuzzTest",
		SolidityCode:  fuzzCode,
		Mode:          "fuzz_stateful",
		FuzzRuns:      64,
	})
	if !res.Compiled || !res.Passed || res.SrcDir != "contracts" {
		t.Fatalf("expected Hardhat auto-compile & fuzz PASS (src=contracts), got compiled=%v passed=%v src=%s out=%s",
			res.Compiled, res.Passed, res.SrcDir, res.Output)
	}

	// 2. Test Call & Callback Graph + Subsystem Coverage Tracker
	files, _ := evm.LoadSolidityFiles(hhDir)
	contracts, _, _ := evm.BuildProtocolGraph("test-audit", files)
	surfaces, _ := evm.ExtractCallAndCallbackGraph("test-audit", contracts)
	if len(surfaces) < 2 {
		t.Fatalf("expected callback + readonly_price_view surfaces >= 2, got %d", len(surfaces))
	}
	cov := evm.ComputeSubsystemCoverage(contracts, nil)
	if len(cov) == 0 || cov[0].CoveragePct != 0 {
		t.Fatalf("expected 0%% initial coverage, got %+v", cov)
	}

	// 3. Test Economic Judge calibration
	v1 := EvaluateFindingDeterministic("critical", "economic", "Sandwich front-run em reportEarning", "Lucro MEV extraido em um bloco", false)
	if v1.CalibratedSeverity != "high" || !strings.Contains(v1.EconomicFeasibility, "ATENÇÃO") {
		t.Fatalf("expected Judge to calibrate unquantified MEV critical -> high with fee warning, got %+v", v1)
	}
	v2 := EvaluateFindingDeterministic("critical", "economic", "Inflação provada", "Perda total", true)
	if v2.ProofStatus != "VERIFIED-POC" {
		t.Fatalf("expected VERIFIED-POC when PoC compiled, got %+v", v2)
	}
}

func writeTestFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestChainArtexV4EliteUpgrades(t *testing.T) {
	// 1. Setup multi-contract Hardhat repo with inheritance, sibling strategy, and delegatecall Batchable
	repoDir := t.TempDir()
	writeTestFile(t, filepath.Join(repoDir, "contracts", "BaseStrategy.sol"), `// SPDX-License-Identifier: MIT
pragma solidity ^0.8.20;
abstract contract BaseStrategy {
    uint256 public totalDebt;
    function rebalance() external virtual { _rebalance(); }
    function _rebalance() internal virtual {}
    function emergencySweep() external {}
}`)
	writeTestFile(t, filepath.Join(repoDir, "contracts", "AaveLeverageStrategy.sol"), `// SPDX-License-Identifier: MIT
pragma solidity ^0.8.20;
import "./BaseStrategy.sol";
contract AaveLeverageStrategy is BaseStrategy {
    uint256 constant MAX_BPS = 10_000;
    function normalDeleverage(uint256 supply, uint256 borrow, uint256 cf) public pure returns (uint256) {
        uint256 theoreticalSupply = (borrow * MAX_BPS) / cf;
        return supply - theoreticalSupply; // underflows (Panic 0x11) when underwater!
    }
}`)
	writeTestFile(t, filepath.Join(repoDir, "contracts", "CompoundLeverageStrategy.sol"), `// SPDX-License-Identifier: MIT
pragma solidity ^0.8.20;
import "./BaseStrategy.sol";
contract CompoundLeverageStrategy is BaseStrategy {
    function normalDeleverage(uint256 supply, uint256 borrow, uint256 cf) public pure returns (uint256) {
        uint256 theoreticalSupply = (borrow * 10_000) / cf;
        return supply - theoreticalSupply;
    }
}`)
	writeTestFile(t, filepath.Join(repoDir, "contracts", "Batchable.sol"), `// SPDX-License-Identifier: MIT
pragma solidity ^0.8.20;
contract Batchable {
    function batch(bytes[] calldata calls) external payable {
        for (uint256 i = 0; i < calls.length; i++) {
            (bool ok,) = address(this).delegatecall(calls[i]);
            require(ok);
        }
    }
}`)

	files, err := evm.LoadSolidityFiles(repoDir)
	if err != nil || len(files) != 4 {
		t.Fatalf("expected 4 solidity files, got %d (err=%v)", len(files), err)
	}
	contracts, _, _ := evm.BuildProtocolGraph("v4-test", files)
	surfaces, _ := evm.ExtractCallAndCallbackGraph("v4-test", contracts)

	// 2. Verify Inheritance-Aware Function Resolution + Sibling Detection
	hierarchy := evm.BuildInheritanceGraph(files)
	tmpDB := filepath.Join(t.TempDir(), "v4.db")
	store, err := storage.Open(tmpDB)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cfg := config.Load()
	cfg.DBPath = tmpDB
	eng := NewEngine(cfg, store)

	inheritedOut := eng.toolReadFunctionWithHierarchy(repoDir, "contracts/AaveLeverageStrategy.sol", "rebalance", hierarchy)
	if !strings.Contains(inheritedOut, "HERANÇA RESOLVIDA AUTOMATICAMENTE") || !strings.Contains(inheritedOut, "BaseStrategy") {
		t.Fatalf("expected automatic inheritance resolution to BaseStrategy.rebalance, got: %s", inheritedOut)
	}
	siblingOut := eng.toolReadFunctionWithHierarchy(repoDir, "contracts/AaveLeverageStrategy.sol", "normalDeleverage", hierarchy)
	if !strings.Contains(siblingOut, "CompoundLeverageStrategy") {
		t.Fatalf("expected sibling detection for CompoundLeverageStrategy.normalDeleverage, got: %s", siblingOut)
	}
	hierReport := hierarchy.FormatContractHierarchy("AaveLeverageStrategy", "normalDeleverage", files)
	if !strings.Contains(hierReport, "emergencySweep") || !strings.Contains(hierReport, "CompoundLeverageStrategy") {
		t.Fatalf("expected emergencySweep and sibling in hierarchy report, got: %s", hierReport)
	}

	// 3. Verify Honest Coverage ignores bare failed intents & highlights uncovered DELEGATECALL
	bareIntents := []graph.ExplorationNode{
		{ID: "i1", Kind: "intent", Title: "Audit Batchable", Description: "contracts/Batchable.sol", Status: "running"},
	}
	covBefore := evm.ComputeHonestSubsystemCoverage(contracts, bareIntents, map[string]bool{})
	covText := evm.FormatSubsystemCoverageWithRisks(covBefore, surfaces, map[string]bool{})
	if !strings.Contains(covText, "DELEGATECALL") || !strings.Contains(covText, "Batchable") {
		t.Fatalf("expected uncovered DELEGATECALL surface for Batchable, got: %s", covText)
	}
	for _, c := range covBefore {
		if c.CoveredCount != 0 {
			t.Fatalf("expected 0 covered contracts when only bare intent exists, got %+v", covBefore)
		}
	}

	// 4. Verify Schema Validation, Tolerant Aliases, Semantic Deduplication & Budget Separation
	if err := ValidateFindingFields("Bug", "", "desc", "", ""); err == nil {
		t.Fatalf("expected ValidateFindingFields to reject empty file/impact/remediation")
	}
	if v := strArgAny(map[string]any{"file_path": "contracts/Batchable.sol"}, "file", "path", "file_path"); v != "contracts/Batchable.sol" {
		t.Fatalf("expected tolerant alias match, got %q", v)
	}
	existing := []graph.ExplorationNode{
		{
			ID: "f1", Kind: "finding", Status: "confirmed",
			Title:       "Swap de recompensas com minAmountOut=1 permite sandwich no rebalance",
			Description: "Durante _generateReport as recompensas são vendidas com minAmountOut=1 sem slippage.",
			Evidence:    map[string]any{"file": "contracts/AaveLeverageStrategy.sol", "function": "_generateReport"},
		},
	}
	if _, isDup := FindSemanticDuplicate(existing,
		"Sanduíche do harvest vende recompensas da AaveLeverageStrategy com minAmountOut de 1 wei",
		"contracts/AaveLeverageStrategy.sol", "_generateReport",
		"Conversão de recompensas com minAmountOut=1 permite sandwich por atacante.",
	); !isDup {
		t.Fatalf("expected semantic deduplicator to catch duplicate Vesper sandwich finding")
	}

	guard := NewExecutionGuard(10, 500000)
	guard.ConsumeWorkerStep(1000)
	guard.ConsumeWorkerStep(1000)
	pTurnsLeft, tokLeft := guard.BudgetRemaining()
	totalLeft := tokLeft + guard.VerificationBudgetRemaining()
	if pTurnsLeft != 10 || totalLeft != 498000 {
		t.Fatalf("expected worker steps NOT to consume Planner turns (turnsLeft=10, totalLeft=498000), got %d / %d", pTurnsLeft, totalLeft)
	}

	// 5. Verify Mandatory PoC-Prover Auto-Debug Loop (Step 1 compile fail -> Step 2 fix & PASS) + Automatic LLM Judge!
	proverStep := 0
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		sysPrompt := ""
		if len(req.Messages) > 0 {
			sysPrompt = req.Messages[0].Content
		}

		var out map[string]any
		if strings.Contains(sysPrompt, "PoC-Prover Worker") {
			proverStep++
			if proverStep == 1 {
				// Deliberately broken syntax on attempt 1 to verify auto-debug recovery
				out = map[string]any{
					"thought": "Tentativa 1: testar underflow (com erro proposital de import para validar auto-debug).",
					"action":  "test_hypothesis_foundry",
					"args": map[string]any{
						"test_name":     "PoC_Underflow",
						"solidity_code": "pragma solidity ^0.8.20; import \"./NaoExiste.sol\"; contract Broken {}",
					},
				}
			} else {
				// Step 2: Fixed compilable PoC proving Panic(0x11) on AaveLeverageStrategy.normalDeleverage!
				out = map[string]any{
					"thought": "Corrigido import para ../contracts/AaveLeverageStrategy.sol e esperando Panic(0x11).",
					"action":  "test_hypothesis_foundry",
					"args": map[string]any{
						"test_name": "PoC_Underflow",
						"solidity_code": `// SPDX-License-Identifier: MIT
pragma solidity ^0.8.20;
import "../contracts/AaveLeverageStrategy.sol";
interface Vm { function expectRevert(bytes memory) external; }
contract PoC_Underflow {
    Vm constant vm = Vm(address(uint160(uint256(keccak256("hevm cheat code")))));
    function testUnderflowOnUnderwaterDeleverage() public {
        AaveLeverageStrategy s = new AaveLeverageStrategy();
        vm.expectRevert(abi.encodeWithSignature("Panic(uint256)", 0x11));
        s.normalDeleverage(100e18, 90e18, 8000);
    }
}`,
					},
				}
			}
		} else if strings.Contains(sysPrompt, "JUIZ ECONÔMICO") {
			out = map[string]any{
				"approved":             true,
				"calibrated_severity":  "high",
				"proof_status":         "VERIFIED-POC",
				"economic_feasibility": "Panic 0x11 reproduzido em Foundry; bloqueia desalavancagem em subcolateralização.",
				"confidence":           0.97,
				"critique":             "Confirmado via PoC real e verificado que BaseStrategy.emergencySweep não desfaz dívida Aave.",
			}
		}
		b, _ := json.Marshal(out)
		resp := map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": string(b)}}},
			"usage":   map[string]any{"total_tokens": 300},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer mockLLM.Close()

	sess, err := eng.buildSession(StartAuditRequest{
		Name: "V4-Prover-Judge-Test", TargetPath: repoDir,
		LLMProvider: "openai", LLMBaseURL: mockLLM.URL, LLMAPIKey: "test-key", LLMModel: "mock-v4", MaxTurns: 10,
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	_ = store.CreateAudit(sess)
	eng.sessionKeys[sess.ID] = sessionLLMOverride{APIKey: "test-key", BaseURL: mockLLM.URL}

	fID := "finding-underflow-1"
	_ = store.UpsertExplorationNode(graph.ExplorationNode{
		ID: fID, AuditID: sess.ID, Worker: "worker-1", Kind: "finding",
		Title: "Underflow em normalDeleverage quando subcolateralizado", Severity: "high", Category: "logic",
		Description: "supply - theoreticalSupply dá panic 0x11 quando borrow*MAX_BPS/cf > supply.",
		Status:      "confirmed", Remediation: "Saturar em zero ou usar repay direto.",
		Evidence: map[string]any{
			"file": "contracts/AaveLeverageStrategy.sol", "line": 8, "function": "normalDeleverage",
			"impact": "Bloqueia desalavancagem no pior cenário.", "proof_status": "CODE-VERIFIED (PoC pendente)",
		},
	})

	verifiedPoCs, approvedFindings, refutedByJudge, section, reviewErr := eng.RunFinalVerificationAndJudgePhase(
		context.Background(), &sess, repoDir, eng.clientForSession(sess), guard,
	)
	if reviewErr != nil {
		t.Fatal(reviewErr)
	}
	if verifiedPoCs != 1 || approvedFindings != 1 || refutedByJudge != 0 {
		t.Fatalf("expected verifiedPoCs=1 approved=1 refuted=0, got %d/%d/%d (section=%s)", verifiedPoCs, approvedFindings, refutedByJudge, section)
	}
	snap, _ := store.GetAuditSnapshot(sess.ID)
	foundVerified := false
	for _, n := range snap.ExplorationNodes {
		if n.ID == fID && n.Evidence["proof_status"] == "VERIFIED-POC" {
			foundVerified = true
		}
	}
	if !foundVerified || proverStep < 2 {
		t.Fatalf("expected finding upgraded to VERIFIED-POC after 2-step auto-debug (proverStep=%d)", proverStep)
	}
}

func TestChainArtexV5CreativeHunterAndReservedVerification(t *testing.T) {
	// 1. Segregated Verification Reserve + Live Steering + Shared Digest
	g := NewExecutionGuard(20, 1000000)
	// Exhaust exploration completely (750k), verify Verification Reserve (250k) stays untouched!
	_, _, okExplore := g.Consume(1, 800000)
	if okExplore {
		t.Fatalf("expected exploration budget exhausted after 800k")
	}
	if vLeft := g.VerificationBudgetRemaining(); vLeft < 200000 {
		t.Fatalf("expected dedicated Verification Reserve >= 200k untouched, got %d", vLeft)
	}
	g.InjectUserHint("Testar ponte com CofferMarketplace e ETH forçado")
	hints := g.DrainUserHints()
	if len(hints) != 1 || !strings.Contains(hints[0], "CofferMarketplace") {
		t.Fatalf("expected live hint drained, got %v", hints)
	}
	g.RecordCodeDigest("src/Coffer.sol", BuildCompactCodeDigest("src/Coffer.sol", "contract Coffer {\nfunction buyBond() external payable { require(msg.value > 0); }\n}"))
	if d := g.FormatSharedDigest(5); !strings.Contains(d, "Coffer") || !strings.Contains(d, "buyBond") {
		t.Fatalf("expected shared code digest, got: %s", d)
	}
	g.ExtendBudget(20, 300000, 100000)
	if tLeft, eLeft := g.BudgetRemaining(); tLeft <= 0 || eLeft <= 0 {
		t.Fatalf("expected ExtendBudget to restore budget, got turns=%d explore=%d", tLeft, eLeft)
	}

	// 2. Cross-Repo Sibling Bridge Discovery + Hidden EVM Variable Detection
	parentWs := t.TempDir()
	coreDir := filepath.Join(parentWs, "coffer-core")
	mktDir := filepath.Join(parentWs, "coffer-marketplace")
	writeTestFile(t, filepath.Join(coreDir, "src", "StrictVault.sol"), `// SPDX-License-Identifier: MIT
pragma solidity ^0.8.20;
interface ICofferMarketplace { function fillOffer(uint256 id) external; }
contract StrictVault {
    uint256 public accountedEth;
    receive() external payable { accountedEth += msg.value; }
    function withdrawAll() external {
        // Broken invariant if forced ETH (selfdestruct/beacon sweep) bypasses receive()!
        require(address(this).balance == accountedEth, "balance desync");
        accountedEth = 0;
        payable(msg.sender).transfer(address(this).balance);
    }
}`)
	writeTestFile(t, filepath.Join(mktDir, "src", "CofferMarketplace.sol"), `// SPDX-License-Identifier: MIT
pragma solidity ^0.8.20;
contract CofferMarketplace { function fillOffer(uint256) external {} }`)

	files, _ := evm.LoadSolidityFiles(coreDir)
	bridges := DiscoverProtocolBridges(coreDir, files)
	if !strings.Contains(bridges, "coffer-marketplace") || !strings.Contains(bridges, "ICofferMarketplace") {
		t.Fatalf("expected sibling repo bridge and external interface discovered, got: %s", bridges)
	}
	hidden := DetectHiddenVariableVectors(files)
	if len(hidden) == 0 || !strings.Contains(strings.Join(hidden, " "), "FORCED_ETH_INJECTION") {
		t.Fatalf("expected FORCED_ETH_INJECTION hidden vector detected, got: %v", hidden)
	}

	// 3. Auto-Invariant Stateful Fuzzer finds a REAL Foundry [FAIL] counterexample from forced ETH!
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out := map[string]any{
			"thought": "Testando invariante de balanço contra injeção de ETH forçado (vm.deal) via fuzzer.",
			"action":  "run_stateful_fuzzer",
			"args": map[string]any{
				"test_name": "ForcedEthFuzz",
				"fuzz_runs": 32,
				"solidity_code": `// SPDX-License-Identifier: MIT
pragma solidity ^0.8.20;
import "../src/StrictVault.sol";
interface Vm { function deal(address, uint256) external; }
contract ForcedEthFuzz {
    Vm constant vm = Vm(address(uint160(uint256(keccak256("hevm cheat code")))));
    function testFuzz_ForcedEthBreaksWithdrawAll(uint96 extraWei) public {
        if (extraWei == 0) extraWei = 1;
        StrictVault v = new StrictVault();
        // Simulate forced ETH (selfdestruct / Beacon sweep) bypassing receive()!
        vm.deal(address(v), uint256(extraWei));
        // Must NOT revert if protocol handles forced ETH safely — this FAILS with real counterexample!
        v.withdrawAll();
    }
}`,
			},
		}
		b, _ := json.Marshal(out)
		resp := map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": string(b)}}},
			"usage":   map[string]any{"total_tokens": 250},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer mockLLM.Close()

	tmpDB := filepath.Join(t.TempDir(), "v5.db")
	store, err := storage.Open(tmpDB)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cfg := config.Load()
	cfg.DBPath = tmpDB
	eng := NewEngine(cfg, store)

	sess, err := eng.buildSession(StartAuditRequest{
		Name: "V5-Fuzz-Hunter", TargetPath: coreDir,
		LLMProvider: "openai", LLMBaseURL: mockLLM.URL, LLMAPIKey: "test-key", LLMModel: "mock-v5",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	_ = store.CreateAudit(sess)
	eng.sessionKeys[sess.ID] = sessionLLMOverride{APIKey: "test-key", BaseURL: mockLLM.URL}

	invRes := eng.RunAutoInvariantFuzzerCampaign(context.Background(), &sess, coreDir, eng.clientForSession(sess), g, files, "ETH forçado", "goal-1")
	if !invRes.Executed || !invRes.Compiled || !invRes.CounterexampleFound {
		t.Fatalf("expected Auto-Invariant Fuzzer to compile and discover real counterexample, got %+v", invRes)
	}
}

func TestChainArtexV51HarnessReceiveAndAntiReadGuard(t *testing.T) {
	// 1. Verify toolReadFunction finds receive(), fallback(), constructor(), and modifier!
	repoDir := t.TempDir()
	writeTestFile(t, filepath.Join(repoDir, "foundry.toml"), "[profile.default]\nsrc = \"src\"\n")
	writeTestFile(t, filepath.Join(repoDir, "remappings.txt"), "@openzeppelin/=lib/openzeppelin/\nsolady/=lib/solady/src/\n")
	writeTestFile(t, filepath.Join(repoDir, "src", "BondVault.sol"), `// SPDX-License-Identifier: MIT
pragma solidity ^0.8.20;
contract BondVault {
    error InsufficientFee(uint256 got, uint256 need);
    address public owner;
    modifier onlyOwner() { require(msg.sender == owner, "no"); _; }
    constructor(address _owner, uint256 _bps) { owner = _owner; _bps; }
    receive() external payable {}
    fallback() external payable {}
}`)
	writeTestFile(t, filepath.Join(repoDir, "test", "BaseBond.t.sol"), `// SPDX-License-Identifier: MIT
pragma solidity ^0.8.20;
import "../src/BondVault.sol";
contract BaseBondTest {
    BondVault vault;
    function setUp() public {
        vault = new BondVault(address(this), 500);
    }
}`)

	tmpDB := filepath.Join(t.TempDir(), "v51.db")
	store, err := storage.Open(tmpDB)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cfg := config.Load()
	cfg.DBPath = tmpDB
	eng := NewEngine(cfg, store)

	files, _ := evm.LoadSolidityFiles(repoDir)
	hier := evm.BuildInheritanceGraph(files)

	for _, fn := range []string{"receive", "fallback", "constructor", "onlyOwner"} {
		out := eng.toolReadFunctionWithHierarchy(repoDir, "src/BondVault.sol", fn, hier)
		if strings.Contains(out, "não encontrada") {
			t.Fatalf("expected toolReadFunction to locate '%s', got: %s", fn, out)
		}
	}

	// 2. Verify ExtractFoundryHarnessContext extracts constructors, errors, receive(), remappings, and setUp()!
	harness := evm.ExtractFoundryHarnessContext(repoDir, files)
	for _, want := range []string{"constructor(address _owner, uint256 _bps)", "[TEM receive()]", "InsufficientFee", "solady/=lib/solady/src/", "new BondVault(address(this), 500)", "bytes48"} {
		if !strings.Contains(harness, want) {
			t.Fatalf("expected harness to contain %q, got:\n%s", want, harness)
		}
	}

	// 3. Verify PoC-Prover Anti-Infinite-Read Guard blocks a 2nd read_code and forces Foundry execution + poc_attempted dedup!
	sawBlockedRead := false
	proverCalls := 0
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		last := ""
		if len(req.Messages) > 0 {
			last = req.Messages[len(req.Messages)-1].Content
		}
		if strings.Contains(last, "BLOQUEADO (limite de leitura atingido") {
			sawBlockedRead = true
		}

		proverCalls++
		var out map[string]any
		switch proverCalls {
		case 1:
			out = map[string]any{"thought": "read 1", "action": "read_code", "args": map[string]any{"file": "src/BondVault.sol"}}
		case 2:
			out = map[string]any{"thought": "try read 2 (should be blocked!)", "action": "read_code", "args": map[string]any{"file": "src/BondVault.sol"}}
		default:
			out = map[string]any{"thought": "stopping after guard check", "action": "conclude_unverifiable", "args": map[string]any{"reason": "guard verified"}}
		}
		b, _ := json.Marshal(out)
		resp := map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": string(b)}}},
			"usage":   map[string]any{"total_tokens": 120},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer mockLLM.Close()

	sess, _ := eng.buildSession(StartAuditRequest{
		Name: "V51-Guard", TargetPath: repoDir,
		LLMProvider: "openai", LLMBaseURL: mockLLM.URL, LLMAPIKey: "k", LLMModel: "mock",
	}, true)
	_ = store.CreateAudit(sess)
	eng.sessionKeys[sess.ID] = sessionLLMOverride{APIKey: "k", BaseURL: mockLLM.URL}

	g := NewExecutionGuard(20, 1000000)
	fNode := graph.ExplorationNode{
		ID: "f-v51", AuditID: sess.ID, Kind: "finding", Status: "confirmed", Severity: "high",
		Title: "Test Finding", Description: "desc",
		Evidence: map[string]any{"file": "src/BondVault.sol", "function": "receive", "poc_attempted": false},
	}
	_ = eng.RunPoCProverWorker(context.Background(), &sess, repoDir, eng.clientForSession(sess), g, fNode, files, hier)
	if !sawBlockedRead {
		t.Fatalf("expected PoC-Prover anti-read guard to block 2nd read_code call!")
	}

	// Verify RunFinalVerificationAndJudgePhase skips PoC-Prover when poc_attempted == true!
	callsBefore := proverCalls
	fNode.Evidence["poc_attempted"] = true
	_ = store.UpsertExplorationNode(fNode)
	eng.RunFinalVerificationAndJudgePhase(context.Background(), &sess, repoDir, nil, g)
	if proverCalls != callsBefore {
		t.Fatalf("expected Final Phase to skip PoC-Prover when poc_attempted=true (calls went %d -> %d)", callsBefore, proverCalls)
	}
}
