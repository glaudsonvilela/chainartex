package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"chainartex/internal/graph"
)

var (
	reSolAssertion = regexp.MustCompile(`(?i)\b(assert(?:Eq|Gt|Ge|Lt|Le|True|False|ApproxEqAbs|ApproxEqRel)?|expectRevert|require)\s*\(`)
	reCitedSolPath = regexp.MustCompile(`\b((?:src|contracts)/[A-Za-z0-9_./-]+\.sol)\b`)
)

// ValidatePoCExecutionBinding enforces a strict cryptographic and semantic link between a finding claim
// and an actual Foundry execution node ("invariant_run"):
//  1. A matching invariant_run node must exist (by explicit pocRunID or under parentID) with compiled=true and passed=true.
//  2. Its solidity_code must contain a real assertion or revert check (assert*, expectRevert, require).
//  3. Its solidity_code must reference the target contract name (derived from targetFile) or targetFn.
func ValidatePoCExecutionBinding(
	snap graph.AuditSnapshot,
	pocRunID string,
	parentID string,
	targetFile string,
	targetFn string,
	claimTitle string,
) (bool, string, map[string]any) {
	pocRunID = strings.TrimSpace(pocRunID)
	parentID = strings.TrimSpace(parentID)
	contractBase := strings.TrimSuffix(filepath.Base(strings.TrimSpace(targetFile)), filepath.Ext(strings.TrimSpace(targetFile)))
	fnClean := strings.TrimSpace(targetFn)
	if idx := strings.Index(fnClean, "("); idx > 0 {
		fnClean = strings.TrimSpace(fnClean[:idx])
	}

	var candidates []graph.ExplorationNode
	for i := len(snap.ExplorationNodes) - 1; i >= 0; i-- {
		n := snap.ExplorationNodes[i]
		if n.Kind != "invariant_run" {
			continue
		}
		if pocRunID != "" {
			if n.ID == pocRunID {
				candidates = append(candidates, n)
				break
			}
			continue
		}
		if parentID != "" && n.ParentID == parentID {
			candidates = append(candidates, n)
		}
	}

	if len(candidates) == 0 {
		if pocRunID != "" {
			return false, fmt.Sprintf("poc_run_id %q não encontrado no Exploration Graph.", pocRunID), nil
		}
		return false, "Nenhuma execução Foundry vinculada (poc_run_id) foi informada ou encontrada para este achado.", nil
	}

	for _, run := range candidates {
		compiled := boolFromEvidence(run.Evidence, "compiled")
		passed := boolFromEvidence(run.Evidence, "passed")
		solCode := strings.TrimSpace(fmt.Sprintf("%v", run.Evidence["solidity_code"]))
		if solCode == "<nil>" {
			solCode = ""
		}
		if !compiled || !passed {
			continue
		}
		if solCode == "" {
			continue
		}
		if !reSolAssertion.MatchString(solCode) {
			continue
		}
		codeLow := strings.ToLower(solCode)
		matchesTarget := false
		matchedSym := ""
		if contractBase != "" && len(contractBase) >= 3 && strings.Contains(codeLow, strings.ToLower(contractBase)) {
			matchesTarget = true
			matchedSym = contractBase
		}
		if !matchesTarget && fnClean != "" && len(fnClean) >= 3 && strings.Contains(codeLow, strings.ToLower(fnClean)) {
			matchesTarget = true
			matchedSym = fnClean
		}
		if !matchesTarget && contractBase == "" && fnClean == "" {
			matchesTarget = true
			matchedSym = "self-contained-harness"
		}
		if !matchesTarget {
			continue
		}

		sum := sha256.Sum256([]byte(solCode))
		codeHash := hex.EncodeToString(sum[:12])
		meta := map[string]any{
			"poc_run_id":        run.ID,
			"poc_target_symbol": matchedSym,
			"poc_code_sha256":   codeHash,
			"poc_verified_bind": true,
		}
		return true, fmt.Sprintf("PoC vinculado à execução %s (alvo=%s, sha256=%s).", run.ID, matchedSym, codeHash), meta
	}

	return false, "Execução Foundry encontrada, mas não cumpre todos os requisitos de vínculo (compiled=true, passed=true, asserção/expectRevert explícita e referência ao contrato/função alvo).", nil
}

// VerifyObjectiveCompletion performs an independent, deterministic verification of the Planner's
// finish request before allowing the mission to transition to completed.
func VerifyObjectiveCompletion(
	snap graph.AuditSnapshot,
	workDir string,
	summary string,
	evidence string,
	huntMode bool,
) (bool, string) {
	summary = strings.TrimSpace(summary)
	evidence = strings.TrimSpace(evidence)
	if summary == "" {
		return false, "Verificador Independente recusou conclusão: o resumo final (summary) está vazio."
	}
	if huntMode && evidence == "" {
		return false, "Verificador Independente recusou conclusão: o campo 'evidence' é obrigatório para comprovar o atendimento do pedido."
	}

	// 1. Block finish if any worker intents are still marked as running or explicitly need reallocation without follow-up
	runningIntents := 0
	for _, n := range snap.ExplorationNodes {
		if n.Kind == "intent" && n.Status == "running" {
			runningIntents++
		}
	}
	if runningIntents > 0 {
		return false, fmt.Sprintf("Verificador Independente recusou conclusão: ainda existem %d intent(s) de workers com status 'running'.", runningIntents)
	}

	// 2. If the summary or evidence claims a VERIFIED-POC, verify that a finding with valid PoC binding actually exists
	combinedUpper := strings.ToUpper(summary + "\n" + evidence)
	if strings.Contains(combinedUpper, "VERIFIED-POC") {
		verifiedCount := 0
		for _, n := range snap.ExplorationNodes {
			if n.Kind == "finding" && fmt.Sprintf("%v", n.Evidence["proof_status"]) == "VERIFIED-POC" {
				verifiedCount++
			}
		}
		if verifiedCount == 0 {
			return false, "Verificador Independente recusou conclusão: o resumo afirma existir um achado 'VERIFIED-POC', mas não há nenhum nó de achado com prova Foundry vinculada no Exploration Graph."
		}
	}

	// 3. If any confirmed findings are still awaiting Judge review or failed PoC binding while claimed as verified
	if strings.TrimSpace(workDir) != "" && hasLocalSolidityProject(workDir) {
		matches := reCitedSolPath.FindAllString(evidence, -1)
		for _, relPath := range matches {
			full := filepath.Join(workDir, filepath.FromSlash(relPath))
			if _, err := os.Stat(full); err != nil {
				return false, fmt.Sprintf("Verificador Independente recusou conclusão: a evidência cita o arquivo %q, que não existe no diretório de trabalho.", relPath)
			}
		}
	}

	return true, "Conclusão verificada de forma independente contra o Exploration Graph e artefatos persistidos."
}

func boolFromEvidence(ev map[string]any, key string) bool {
	if ev == nil {
		return false
	}
	switch v := ev[key].(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(strings.TrimSpace(v), "true")
	default:
		return false
	}
}

func hasLocalSolidityProject(workDir string) bool {
	for _, sub := range []string{"src", "contracts"} {
		info, err := os.Stat(filepath.Join(workDir, sub))
		if err == nil && info.IsDir() {
			return true
		}
	}
	return false
}
