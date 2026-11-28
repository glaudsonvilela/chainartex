package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"chainartex/internal/evm"
	"chainartex/internal/graph"
	"chainartex/internal/storage"

	"github.com/google/uuid"
)

// isCacheableDeterministicAction returns true for deterministic recon/mutation actions
// whose identical arguments should be served from the SQLite checkpoint cache across turns
// rather than re-executed in a loop when earlier turns leave the recent window.
func isCacheableDeterministicAction(action string) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "git_clone_repo",
		"register_protocol_asset",
		"read_web_page",
		"list_github_org_repos",
		"search_github",
		"inspect_onchain_contract",
		"decompile_heimdall":
		return true
	default:
		return false
	}
}

// resolveSolidityProjectDir automatically detects when a target file or intent lives inside
// a cloned sub-repository (e.g. "poolcontracts/contracts/libraries/SwapMath.sol" -> "<workDir>/poolcontracts")
// so that Foundry sandbox tests and PoC-Prover runs compile against the subproject's foundry.toml and remappings.
func resolveSolidityProjectDir(baseWorkDir, hintPath string) string {
	baseWorkDir = strings.TrimSpace(baseWorkDir)
	if baseWorkDir == "" {
		return baseWorkDir
	}
	cleanHint := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(hintPath)), "./")
	if cleanHint != "" {
		parts := strings.Split(cleanHint, "/")
		if len(parts) > 1 && parts[0] != "src" && parts[0] != "contracts" && parts[0] != "test" {
			candidate := filepath.Join(baseWorkDir, parts[0])
			if isSolidityProjectRoot(candidate) {
				return candidate
			}
		}
	}
	if isSolidityProjectRoot(baseWorkDir) {
		return baseWorkDir
	}
	entries, err := os.ReadDir(baseWorkDir)
	if err == nil {
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				sub := filepath.Join(baseWorkDir, e.Name())
				if isSolidityProjectRoot(sub) {
					return sub
				}
			}
		}
	}
	return baseWorkDir
}

func isSolidityProjectRoot(dir string) bool {
	for _, marker := range []string{"foundry.toml", "remappings.txt", "hardhat.config.js", "hardhat.config.ts"} {
		if info, err := os.Stat(filepath.Join(dir, marker)); err == nil && !info.IsDir() {
			return true
		}
	}
	for _, sub := range []string{"src", "contracts"} {
		if info, err := os.Stat(filepath.Join(dir, sub)); err == nil && info.IsDir() {
			return true
		}
	}
	return false
}

// captureTerminalForgeRun inspects `run_terminal` executions that invoke `forge test`
// and automatically records an `invariant_run` node in the Exploration Graph so that
// terminal-based Foundry tests/fuzzers count towards 4D Execution Coverage and PoC Binding.
func captureTerminalForgeRun(
	store *storage.Store,
	auditID string,
	parentID string,
	workDir string,
	cmdStr string,
	cwdArg string,
	termObs string,
) {
	if store == nil || !strings.Contains(cmdStr, "forge") || !strings.Contains(cmdStr, "test") {
		return
	}
	compiled := strings.Contains(termObs, "[PASS]") || strings.Contains(termObs, "[FAIL") || strings.Contains(termObs, "Suite result:")
	if !compiled {
		return
	}
	passed := strings.Contains(termObs, "[PASS]") && !strings.Contains(termObs, "[FAIL")

	// Extract referenced Solidity source/test files or contract names from command + output + test dir
	var codeSummary strings.Builder
	codeSummary.WriteString(cmdStr + "\n" + termObs + "\n")

	targetDir := workDir
	if strings.TrimSpace(cwdArg) != "" {
		if filepath.IsAbs(cwdArg) {
			targetDir = cwdArg
		} else {
			targetDir = filepath.Join(workDir, cwdArg)
		}
	}
	// If --match-contract or --match-path was specified, read matching .sol test files first so the exact executed test is captured!
	matchFilter := ""
	fields := strings.Fields(cmdStr)
	for i := 0; i < len(fields)-1; i++ {
		if fields[i] == "--match-contract" || fields[i] == "--mc" || fields[i] == "--match-path" || fields[i] == "--mp" {
			matchFilter = strings.Trim(fields[i+1], "\"'")
			break
		}
	}

	var matchedFiles []string
	var otherFiles []string
	_ = filepath.WalkDir(targetDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d != nil && d.IsDir() && (d.Name() == "lib" || d.Name() == "node_modules" || d.Name() == "out" || d.Name() == "cache" || d.Name() == ".git") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".sol") {
			baseNoExt := strings.TrimSuffix(strings.TrimSuffix(d.Name(), ".sol"), ".t")
			if matchFilter != "" && (strings.Contains(strings.ToLower(d.Name()), strings.ToLower(matchFilter)) ||
				strings.Contains(strings.ToLower(matchFilter), strings.ToLower(baseNoExt))) {
				matchedFiles = append(matchedFiles, path)
			} else {
				otherFiles = append(otherFiles, path)
			}
		}
		return nil
	})

	orderedFiles := append(matchedFiles, otherFiles...)
	for _, path := range orderedFiles {
		if codeSummary.Len() >= 28000 {
			break
		}
		if b, rErr := os.ReadFile(path); rErr == nil {
			codeSummary.WriteString("\n// FILE: " + filepath.Base(path) + "\n")
			codeSummary.Write(b)
		}
	}

	capturedSol := truncateText(codeSummary.String(), 24000)
	methValid, _, methErr := ValidatePoCMethodology(capturedSol, "", "")

	tID := uuid.NewString()
	_ = store.UpsertExplorationNode(graph.ExplorationNode{
		ID:          tID,
		AuditID:     auditID,
		ParentID:    parentID,
		Worker:      "terminal",
		Kind:        "invariant_run",
		Title:       fmt.Sprintf("Terminal Foundry Run (compiled=%v, passed=%v, methodology_valid=%v)", compiled, passed, methValid),
		Description: "Capturado automaticamente da execução de forge test no terminal.",
		Status:      "confirmed",
		Severity:    "info",
		Category:    "invariant",
		Confidence:  0.95,
		Evidence: map[string]any{
			"compiled":              compiled,
			"passed":                passed,
			"poc_methodology_valid": methValid,
			"poc_methodology_error": methErr,
			"command":               cmdStr,
			"solidity_code":         capturedSol,
			"output":                truncateText(termObs, 4000),
		},
	})
	if parentID != "" {
		_ = store.UpsertExplorationEdge(graph.ExplorationEdge{
			ID:       uuid.NewString(),
			AuditID:  auditID,
			FromID:   parentID,
			ToID:     tID,
			Relation: "yields",
		})
	}
}

// buildPersistedMemoryLedger constructs a compact anti-loop memory digest from SQLite
// (discarded hypotheses, structured evidence, unfinished worker intents, read file digests, AND Cross-Mission Learned Lessons)
// so the Planner retains critical state and evolves across missions.
func buildPersistedMemoryLedger(store *storage.Store, guard *ExecutionGuard, auditID string) string {
	if store == nil {
		return ""
	}
	snap, err := store.GetAuditSnapshot(auditID)
	if err != nil {
		return ""
	}

	var discarded []string
	var unfinished []string
	for _, n := range snap.ExplorationNodes {
		switch {
		case n.Kind == "discarded":
			discarded = append(discarded, fmt.Sprintf("- %s: %s", n.Title, truncateText(n.Description, 120)))
		case n.Kind == "intent" && n.Status == "unfinished_needs_reallocation":
			unfinished = append(unfinished, fmt.Sprintf("- [REDISTRIBUIR] %s (%s)", n.Title, truncateText(n.Description, 100)))
		}
	}

	evRecords, _ := store.QueryEvidenceRecords(auditID, "", "", "", 0, 6)
	crossLessons := BuildCrossMissionLearningContext(store, snap.Session.Name+" "+snap.Session.TargetPath)

	var sb strings.Builder
	if len(discarded) == 0 && len(unfinished) == 0 && len(evRecords) == 0 && crossLessons == "" {
		return ""
	}
	sb.WriteString("\n\n[LEDGER DE MEMÓRIA PERSISTIDA & APRENDIZADO EVOLUTIVO — NÃO REPITA CAMINHOS JÁ REFUTADOS]:\n")
	if len(discarded) > 0 {
		if len(discarded) > 6 {
			discarded = discarded[len(discarded)-6:]
		}
		sb.WriteString("Hipóteses já descartadas nesta sessão:\n" + strings.Join(discarded, "\n") + "\n")
	}
	if len(evRecords) > 0 {
		sb.WriteString("Evidências estruturadas registradas:\n")
		for _, r := range evRecords {
			sb.WriteString(fmt.Sprintf("- [%s] %s (%s): %s\n", r.Kind, r.ContractName, r.Title, truncateText(r.Summary, 110)))
		}
	}
	if len(unfinished) > 0 {
		sb.WriteString("Intents de Workers pendentes de redistribuição:\n" + strings.Join(unfinished, "\n") + "\n")
	}
	if crossLessons != "" {
		sb.WriteString(crossLessons)
	}
	if guard != nil {
		if digest := guard.FormatSharedDigest(6); digest != "" {
			sb.WriteString(digest)
		}
	}
	return sb.String()
}

// SeedDefaultAdversarialLessons pre-populates the Cross-Mission Learning Ledger with foundational
// lessons learned from real Debian VM runs (e.g., Doppler/Clanker launchpad templates, Uniswap V4 hooks,
// EIP-55 checksum / forge-std rules, and non-linear path exploration strategies).
func SeedDefaultAdversarialLessons(store *storage.Store) {
	if store == nil {
		return
	}
	defaults := []graph.AdversarialLesson{
		{
			PatternKey:           "doppler_clanker_launchpad",
			LessonType:           "failed_basic_path",
			StrategyTried:        "Tentar chamar exitLiquidity, migrate, mintInflation ou modifyLiquidity diretamente como atacante externo em DERC20 / Airlock / DopplerHookInitializer padrão",
			Outcome:              "Sempre reverte com OnlyOwner / CannotMigrate / PoolLocked porque os templates Doppler/Clanker bloqueiam chamadas externas diretas.",
			NextCreativeMutation: "NÃO gaste mais de 3 turnos em DERC20 padrão! Se houver um Hook ou Migrator customizado anexado, teste sequências multi-passo (swap -> donate -> callback -> rounding drift em 1 wei) ou encerre rapidamente se for clone puro.",
		},
		{
			PatternKey:           "global_evm",
			LessonType:           "creative_pivot",
			StrategyTried:        "Fazer apenas leitura linear (read_code/run_terminal) procurando falta de onlyOwner ou initialize público",
			Outcome:              "Contratos modernos quase nunca deixam onlyOwner aberto em funções óbvias; novos bugs nascem da interação não-linear entre estados!",
			NextCreativeMutation: "Aplique Exploração Multi-Caminho na EVM (test_on_anvil_fork / run_stateful_fuzzer): 1) Path-Dependence (deposit 1 wei -> donate/skim -> deposit -> redeem), 2) Callback/Hook Reentrancy durante transição de estado, 3) Auto-transferência (transfer(self)) ou liquidação parcial com dust, 4) Desvio entre saldo real ERC20 e contabilidade interna.",
		},
		{
			PatternKey:           "uniswap_v4_hook",
			LessonType:           "creative_pivot",
			StrategyTried:        "Checar apenas permissões estáticas do PoolManager",
			Outcome:              "Bugs reais em Hooks V4 ocorrem nos deltas de beforeSwap/afterSwap, transient storage (tstore/tload) não limpo entre múltiplos swaps no mesmo unlockCallback e manipulação de taxas dinâmicas.",
			NextCreativeMutation: "No Anvil Fork, execute um unlockCallback customizado encadeando 2+ swaps seguidos + donate() no mesmo bloco e meça se o delta de créditos ou o acumulador de fees do Hook dessincroniza!",
		},
		{
			PatternKey:           "erc4626_vault_staking",
			LessonType:           "creative_pivot",
			StrategyTried:        "Testar apenas deposit() e withdraw() isolados com valores redondos (1e18)",
			Outcome:              "Valores redondos escondem erros de truncamento de divisão inteira, inflação de share price e front-running de notifyRewardAmount.",
			NextCreativeMutation: "Teste no Foundry com valores extremos (0, 1 wei, totalAssets()-1) e sequências: Atacante deposita 1 wei -> doa direto ao vault/strategy -> Vítima deposita -> Atacante resgata no mesmo bloco medindo delta de saldo líquido!",
		},
	}
	for _, l := range defaults {
		_ = store.UpsertAdversarialLesson(l)
	}
}

// BuildCrossMissionLearningContext queries the persistent SQLite Learning Ledger for lessons matching
// the current target/architecture and formats an actionable evolutionary briefing for the Planner and Creative Mutator.
func BuildCrossMissionLearningContext(store *storage.Store, targetHint string) string {
	if store == nil {
		return ""
	}
	SeedDefaultAdversarialLessons(store)

	lessons, err := store.QueryAdversarialLessons(targetHint, 6)
	if err != nil || len(lessons) == 0 {
		lessons, _ = store.QueryAdversarialLessons("global_evm", 4)
	}
	if len(lessons) == 0 {
		return ""
	}

	var sb strings.Builder
	sb.WriteString("MEMÓRIA EVOLUTIVA CROSS-MISSION (Aprendizado acumulado de missões anteriores — EVITE repetir erros e PRIORIZE os novos caminhos criativos abaixo):\n")
	for i, l := range lessons {
		sb.WriteString(fmt.Sprintf("%d. [%s | %s] Caminho Básico Já Testado: %s\n   -> Resultado Observado: %s\n   -> NOVO CAMINHO CRIATIVO A TENTAR: %s\n",
			i+1, strings.ToUpper(l.LessonType), l.PatternKey, truncateText(l.StrategyTried, 140), truncateText(l.Outcome, 140), truncateText(l.NextCreativeMutation, 180)))
	}
	return sb.String()
}

// ExtractAndStoreMissionLessons analyzes an audit session's exploration graph (discarded hypotheses,
// Foundry invariant runs, state anomalies, and confirmed findings) and persists new evolutionary lessons
// and bytecode fingerprints into SQLite so every future mission is smarter and more creative.
func ExtractAndStoreMissionLessons(store *storage.Store, sess graph.AuditSession, workDir string) {
	if store == nil {
		return
	}
	snap, err := store.GetAuditSnapshot(sess.ID)
	if err != nil {
		return
	}

	// Rebuild derived lessons so a later refutation revokes earlier credit.
	if err := store.ClearDerivedMissionLessons(sess.ID); err != nil {
		return
	}
	patternKey := "global_evm"
	nameLow := strings.ToLower(sess.Name + " " + sess.Objective)
	switch {
	case strings.Contains(nameLow, "doppler") || strings.Contains(nameLow, "derc20") || strings.Contains(nameLow, "airlock") || strings.Contains(nameLow, "usoe") || strings.Contains(nameLow, "lunc"):
		patternKey = "doppler_clanker_launchpad"
	case strings.Contains(nameLow, "uniswap-v4") || strings.Contains(nameLow, "hook") || strings.Contains(nameLow, "poolmanager"):
		patternKey = "uniswap_v4_hook"
	case strings.Contains(nameLow, "vault") || strings.Contains(nameLow, "4626") || strings.Contains(nameLow, "staking"):
		patternKey = "erc4626_vault_staking"
	case strings.TrimSpace(sess.TargetPath) != "":
		patternKey = truncateText(strings.ToLower(filepath.Base(sess.TargetPath)), 36)
	}

	for _, n := range snap.ExplorationNodes {
		switch n.Kind {
		case "discarded":
			if strings.TrimSpace(n.Title) == "" || strings.TrimSpace(n.Description) == "" {
				continue
			}
			_ = store.UpsertAdversarialLesson(graph.AdversarialLesson{
				AuditID:              sess.ID,
				PatternKey:           patternKey,
				LessonType:           "failed_basic_path",
				StrategyTried:        truncateText(n.Title, 140),
				Outcome:              truncateText(n.Description, 200),
				NextCreativeMutation: "Pivotar desta superfície protegida para composição multi-transação (callbacks, arredondamento 1-wei, doação direta ou invariantes de estado cross-contract).",
			})
		case "finding":
			if n.Status == "confirmed" && boolFromEvidence(n.Evidence, "judge_approved") && fmt.Sprintf("%v", n.Evidence["proof_status"]) == "VERIFIED-POC" {
				_ = store.UpsertAdversarialLesson(graph.AdversarialLesson{
					AuditID:              sess.ID,
					PatternKey:           patternKey,
					LessonType:           "verified_exploit",
					StrategyTried:        truncateText(n.Title, 140),
					Outcome:              truncateText(n.Description, 200),
					NextCreativeMutation: fmt.Sprintf("Replicar este vetor (%s em %v) em contratos irmãos com contabilidade semelhante.", n.Category, n.Evidence["function"]),
				})
			}
		case "invariant_run":
			outStr := fmt.Sprintf("%v", n.Evidence["output"])
			if boolFromEvidence(n.Evidence, "counterexample_reviewed") && boolFromEvidence(n.Evidence, "compiled") && !boolFromEvidence(n.Evidence, "passed") && strings.Contains(outStr, "[FAIL") {
				_ = store.UpsertAdversarialLesson(graph.AdversarialLesson{
					AuditID:              sess.ID,
					PatternKey:           patternKey,
					LessonType:           "state_anomaly",
					StrategyTried:        truncateText(n.Title, 140),
					Outcome:              "Contraexemplo ou quebra de propriedade observada na EVM: " + truncateText(outStr, 180),
					NextCreativeMutation: "Isolar o contraexemplo do fuzzer/fork e amplificar o delta de estado com flash-loan ou múltiplos ciclos.",
				})
			}
		}
	}
}

// LoadAuditSolidityOrDecompiledFiles loads all .sol files from workDir, including verified on-chain sources
// (onchain-*/src/*.sol) and Heimdall decompiled contracts (heimdall_*/decompiled.sol), so CreativeMutator
// and AutoInvariantHunter work seamlessly on live On-Chain targets as well as local Git repos!
func LoadAuditSolidityOrDecompiledFiles(workDir string) []evm.SourceFile {
	files, _ := evm.LoadSolidityFiles(workDir)
	if len(files) > 0 {
		return files
	}
	var out []evm.SourceFile
	_ = filepath.WalkDir(workDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.HasSuffix(d.Name(), ".sol") {
			if b, rErr := os.ReadFile(path); rErr == nil && len(b) > 0 {
				rel, _ := filepath.Rel(workDir, path)
				content := string(b)
				out = append(out, evm.SourceFile{
					Path:    path,
					RelPath: rel,
					Content: content,
					Lines:   strings.Split(content, "\n"),
				})
			}
		}
		return nil
	})
	return out
}
