package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"chainartex/internal/evm"
	"chainartex/internal/graph"
)

var (
	reSolAssertion    = regexp.MustCompile(`(?i)\b(assert(?:Eq|Gt|Ge|Lt|Le|True|False|ApproxEqAbs|ApproxEqRel)?|expectRevert|require)\s*\(`)
	reCitedSolPath    = regexp.MustCompile(`\b((?:src|contracts)/[A-Za-z0-9_./-]+\.sol)\b`)
	reForkSelect      = regexp.MustCompile(`(?i)\b(createSelectFork|selectFork|createFork)\s*\(`)
	reTimeWarpRoll    = regexp.MustCompile(`(?i)\bvm\.(warp|roll)\s*\(`)
	reExternalDEXCall = regexp.MustCompile(`(?i)\b(exactInputSingle|exactInput|exactOutputSingle|swapExactTokensForTokens|UniRouter|ISwapRouter|IUniswapV3Pool)\b`)
	reCheatSpoof      = regexp.MustCompile(`(?i)\bvm\.(mockCall|etch|store)\s*\(`)
	reTestFuncHeader  = regexp.MustCompile(`(?i)\bfunction\s+test[A-Za-z0-9_]*\s*\(`)
	reDealCall        = regexp.MustCompile(`(?i)\b(?:vm\.)?deal\s*\(`)
	reBalanceSnap     = regexp.MustCompile(`(?i)\.balanceOf\s*\(`)
)

// ValidatePoCMethodology performs deterministic static analysis on a Solidity PoC test and finding description
// to catch classic DeFi false-positive methodology errors before a finding can be marked VERIFIED-POC or approved:
//  1. Target Spoofing: vm.mockCall, vm.etch, or vm.store used to fake state or return values.
//  2. Fork Time-Travel + Frozen External DEX Arbitrage: pinning a fork block with createSelectFork, advancing
//     time/block via vm.warp/vm.roll while injecting a newer oracle price, and liquidating on an external DEX
//     (e.g. Uniswap V3) whose reserves are still frozen at the old fork block.
//  3. Multi-Timestamp Directional Oracle Lookahead: executing swap leg 1 at timestamp T1, calling vm.warp/vm.roll
//     to a future timestamp T2 with a second historical oracle payload (e.g. oldRaw -> swap -> warp -> newRaw -> swap),
//     and counting the market price movement between T1 and T2 as an exploit drain.
//  4. Mid-Test Artificial Capital Minting: calling deal()/vm.deal() inside a test_* function after initial balanceOf snapshots.
func ValidatePoCMethodology(solCode, description, impact string) (valid bool, warnings []string, hardRejectReason string) {
	code := strings.TrimSpace(solCode)
	combinedText := strings.ToLower(description + "\n" + impact)

	// Check if the finding itself admits the mechanism is an official contest Known Issue / Out-of-Scope behavior.
	if (strings.Contains(combinedText, "contest-known-issues") ||
		strings.Contains(combinedText, "audit_known_issues") ||
		(strings.Contains(combinedText, "known issue") && strings.Contains(combinedText, "documenta"))) &&
		!strings.Contains(combinedText, "novo vetor") {
		warnings = append(warnings, "O próprio relatório cita a documentação de Known Issues (contest-known-issues) do protocolo.")
	}

	if code == "" {
		return true, warnings, ""
	}
	codeLow := strings.ToLower(code)

	// 1. Target spoofing cheatcodes
	if m := reCheatSpoof.FindString(code); m != "" {
		return false, warnings, fmt.Sprintf("FALHA METODOLÓGICA DE POC (Spoofing de Estado): o teste utiliza `%s` para adulterar armazenamento, bytecode ou retorno de chamada externa em vez de provar o comportamento real do contrato.", strings.TrimSpace(m))
	}

	// 2. Fork Time-Travel + Frozen External DEX Liquidation
	hasFork := reForkSelect.MatchString(code)
	warpMatches := reTimeWarpRoll.FindAllStringIndex(code, -1)
	hasExternalDEX := reExternalDEXCall.MatchString(code)
	hasTwoDistinctOraclePayloads := (strings.Contains(codeLow, "oldraw") && strings.Contains(codeLow, "newraw")) ||
		strings.Count(codeLow, "oracle.call(") >= 2 ||
		strings.Count(codeLow, "o.call(") >= 2

	if hasFork && len(warpMatches) >= 2 && hasTwoDistinctOraclePayloads && hasExternalDEX {
		return false, warnings, "FALHA METODOLÓGICA DE POC (Fork Time-Travel + DEX Congelada): o teste fixa o fork em um bloco antigo (`createSelectFork`), avança o tempo com `vm.warp`/`vm.roll` injetando preço futuro no oráculo alvo (`oldRaw` → `newRaw`), e liquida na DEX externa (ex: Uniswap V3) cujo estado no fork permaneceu congelado no preço do bloco antigo. Além disso, dividir as pernas entre dois timestamps distintos captura variação direcional de mercado (lookahead), não dreno do protocolo."
	}

	// 3. Multi-Timestamp Clairvoyant Oracle Lookahead across trade legs (Leg 1 at T1 -> vm.warp + oracle update -> Leg 2 at T2)
	testLocs := reTestFuncHeader.FindAllStringIndex(code, -1)
	checkBodies := []string{codeLow}
	if len(testLocs) > 0 {
		checkBodies = nil
		for i, loc := range testLocs {
			end := len(code)
			if i+1 < len(testLocs) {
				end = testLocs[i+1][0]
			}
			checkBodies = append(checkBodies, strings.ToLower(code[loc[0]:end]))
		}
	}
	reSwapCall := regexp.MustCompile(`(?i)\.(swap|sw)\s*\(`)
	reOracleUpdateCall := regexp.MustCompile(`(?i)(newraw\s*\(|oracle\.call\s*\(|\bo\.call\s*\(|updateprice|setprice|updatepricefeeds)`)
	for _, bodyLow := range checkBodies {
		swapLocs := reSwapCall.FindAllStringIndex(bodyLow, -1)
		if len(swapLocs) >= 2 {
			firstSwapEnd := swapLocs[0][1]
			lastSwapStart := swapLocs[len(swapLocs)-1][0]
			if lastSwapStart > firstSwapEnd {
				middle := bodyLow[firstSwapEnd:lastSwapStart]
				if reTimeWarpRoll.MatchString(middle) && reOracleUpdateCall.MatchString(middle) {
					return false, warnings, "FALHA METODOLÓGICA DE POC (Lookahead Temporal entre Pernas de Swap): o teste executa a Perna 1 no timestamp T1, avança o tempo com `vm.warp`/`vm.roll` para um timestamp futuro T2 aplicando uma nova atualização de oráculo onde o preço de mercado mudou, e executa a Perna 2 em T2. Lucrar com a queda/alta real do ativo entre T1 e T2 é especulação direcional com bola de cristal (lookahead), não um exploit do contrato. Para provar dreno por choque de oráculo, ambas as pernas devem ser executadas APÓS o choque sob o MESMO preço de referência e gerar lucro líquido positivo marcado nesse mesmo preço."
				}
			}
		}
	}

	// 4. Mid-test deal() after balanceOf snapshot inside a test_* function
	for i, loc := range testLocs {
		end := len(code)
		if i+1 < len(testLocs) {
			end = testLocs[i+1][0]
		}
		fnBody := code[loc[0]:end]
		balLoc := reBalanceSnap.FindStringIndex(fnBody)
		dealLoc := reDealCall.FindStringIndex(fnBody)
		if balLoc != nil && dealLoc != nil && dealLoc[0] > balLoc[0] {
			return false, warnings, "FALHA METODOLÓGICA DE POC (Mint Artificial Pós-Snapshot): `deal()`/`vm.deal()` foi chamado dentro da função de teste APÓS a leitura inicial de `balanceOf`, inflando artificialmente o lucro calculado."
		}
	}

	return true, warnings, ""
}

// ValidatePoCExecutionBinding checks a persisted execution and lexical target binding.
// It does not establish exploit semantics; independent review remains required.
// It links a finding claim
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
		if !evm.HasMeaningfulAssertion(solCode) {
			continue
		}
		if !evm.HasTargetInvocation(solCode, contractBase, fnClean) {
			continue
		}
		matchedSym := contractBase
		if matchedSym == "" {
			matchedSym = fnClean
		}

		if okMeth, _, methReject := ValidatePoCMethodology(solCode, claimTitle, ""); !okMeth {
			return false, methReject, map[string]any{
				"poc_methodology_valid": false,
				"poc_methodology_error": methReject,
			}
		}

		sum := sha256.Sum256([]byte(solCode))
		codeHash := hex.EncodeToString(sum[:])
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
		if n.Kind == "intent" && (n.Status == "running" || n.Status == "unfinished_needs_reallocation" || n.Status == "queued") {
			runningIntents++
		}
	}
	if runningIntents > 0 {
		return false, fmt.Sprintf("Verificador Independente recusou conclusão: ainda existem %d tarefa(s) pendentes. Retome a investigação ou adie explicitamente com motivo usando defer_quest.", runningIntents)
	}

	// 2. If the summary or evidence claims a VERIFIED-POC, verify that a finding with valid PoC binding actually exists
	combinedUpper := strings.ToUpper(summary + "\n" + evidence)
	if strings.Contains(combinedUpper, "VERIFIED-POC") {
		verifiedCount := 0
		for _, n := range snap.ExplorationNodes {
			if n.Kind == "finding" && fmt.Sprintf("%v", n.Evidence["proof_status"]) == "VERIFIED-POC" {
				ok, _, _ := ValidatePoCExecutionBinding(snap, evidenceString(n.Evidence, "poc_run_id"), n.ParentID, evidenceString(n.Evidence, "file"), evidenceString(n.Evidence, "function"), n.Title)
				if ok {
					verifiedCount++
				}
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

func evidenceString(ev map[string]any, key string) string {
	s, _ := ev[key].(string)
	return strings.TrimSpace(s)
}
