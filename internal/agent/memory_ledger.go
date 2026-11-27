package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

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
			if matchFilter != "" && len(matchedFiles) > 0 && len(b) > 0 {
				// Validate methodology on the primary matched test file
				codeSummary.WriteString("\n// FILE: " + filepath.Base(path) + "\n")
				codeSummary.Write(b)
			} else {
				codeSummary.WriteString("\n// FILE: " + filepath.Base(path) + "\n")
				codeSummary.Write(b)
			}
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
// (discarded hypotheses, structured evidence, unfinished worker intents, and read file digests)
// so the Planner retains critical state even across 400+ turns and context compactions.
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

	var sb strings.Builder
	if len(discarded) == 0 && len(unfinished) == 0 && len(evRecords) == 0 {
		return ""
	}
	sb.WriteString("\n\n[LEDGER DE MEMÓRIA PERSISTIDA NO SQLITE — NÃO REPITA HIPÓTESES JÁ REFUTADAS]:\n")
	if len(discarded) > 0 {
		if len(discarded) > 6 {
			discarded = discarded[len(discarded)-6:]
		}
		sb.WriteString("Hipóteses já descartadas:\n" + strings.Join(discarded, "\n") + "\n")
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
	if guard != nil {
		if digest := guard.FormatSharedDigest(6); digest != "" {
			sb.WriteString(digest)
		}
	}
	return sb.String()
}
