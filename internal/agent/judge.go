package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"chainartex/internal/graph"
	"chainartex/internal/llm"
)

type JudgeVerdict struct {
	Approved            bool    `json:"approved"`
	JudgeAvailable      bool    `json:"judge_available"`
	CalibratedSeverity  string  `json:"calibrated_severity"` // critical | high | medium | low | info
	ProofStatus         string  `json:"proof_status"`        // VERIFIED-POC | CODE-VERIFIED | CODE-VERIFIED (PoC pendente) | PRELIMINARY_UNJUDGED | REVIEW_UNAVAILABLE | REFUTED
	EconomicFeasibility string  `json:"economic_feasibility"`
	Confidence          float64 `json:"confidence"`
	Critique            string  `json:"critique"`
}

// EvaluateFindingDeterministic performs deterministic pre-triage calibration.
// IMPORTANT: Fail-closed design — deterministic pre-triage NEVER marks JudgeApproved=true.
// It marks the finding as preliminary until the independent Judge reviews it.
func EvaluateFindingDeterministic(severity, category, description, impact string, hasCompiledPoC bool) JudgeVerdict {
	sev := strings.ToLower(strings.TrimSpace(severity))
	if sev == "" {
		sev = "medium"
	}
	verdict := JudgeVerdict{
		Approved:           false,
		JudgeAvailable:     false,
		CalibratedSeverity: sev,
		ProofStatus:        "CODE-VERIFIED (aguardando Juiz)",
		Confidence:         0.78,
	}

	if hasCompiledPoC {
		verdict.ProofStatus = "VERIFIED-POC"
		verdict.Confidence = 0.94
		verdict.EconomicFeasibility = "Validado por execução real vinculada na EVM (Foundry sandbox); aguardando revisão final do Juiz."
		verdict.Critique = "PoC compilado, vinculado ao contrato alvo e executado no sandbox."
		return verdict
	}

	combined := strings.ToLower(description + " " + impact)
	if (sev == "critical" || sev == "high") && !hasCompiledPoC {
		verdict.ProofStatus = "CODE-VERIFIED (PoC pendente)"
		verdict.Confidence = 0.72
		verdict.Critique = "Achado sustentado por análise de código, mas sem PoC compilado no Foundry. Encaminhado para PoC-Prover e Juiz."
	}

	if strings.Contains(combined, "sandwich") || strings.Contains(combined, "front-run") || strings.Contains(combined, "arbitrag") {
		mentionsFees := strings.Contains(combined, "fee") || strings.Contains(combined, "taxa") || strings.Contains(combined, "withdrawfee") || strings.Contains(combined, "depositfee")
		if !mentionsFees {
			verdict.EconomicFeasibility = "ATENÇÃO: cenário MEV/arbitragem precisa quantificar lucro líquido > (depositFee + withdrawFee + flashLoanFee + gas)."
			if sev == "critical" {
				verdict.CalibratedSeverity = "high"
			}
		} else {
			verdict.EconomicFeasibility = "Fricção de taxas considerada na análise econômica."
		}
	} else {
		verdict.EconomicFeasibility = "Impacto direto em contabilidade/segurança de fundos (pendente validação do Juiz)."
	}

	return verdict
}

// RunLLMJudgeReview performs an independent adversarial Blue-Team Judge critique on a candidate finding.
func RunLLMJudgeReview(ctx context.Context, client *llm.Client, finding graph.ExplorationNode) (JudgeVerdict, int) {
	// This wrapper has no execution snapshot; a label is not host evidence.
	return RunLLMJudgeReviewWithContext(ctx, client, finding, "", "", false)
}

// RunLLMJudgeReviewWithContext runs the independent Judge with full inheritance/recovery context and PoC execution results.
// FAIL-CLOSED: If the LLM Judge is unavailable, returns an error, or produces invalid JSON,
// Approved is ALWAYS false and ProofStatus is "REVIEW_UNAVAILABLE".
func RunLLMJudgeReviewWithContext(
	ctx context.Context,
	client *llm.Client,
	finding graph.ExplorationNode,
	hierarchyCtx string,
	pocSummary string,
	hasCompiledPoC bool,
) (JudgeVerdict, int) {
	impactStr := fmt.Sprintf("%v", finding.Evidence["impact"])
	pocCode := strings.TrimSpace(fmt.Sprintf("%v", finding.Evidence["poc_code"]))
	if pocCode == "<nil>" {
		pocCode = ""
	}
	methValid, methWarnings, methReject := ValidatePoCMethodology(pocCode, finding.Description, impactStr)
	if !methValid && methReject != "" {
		return JudgeVerdict{
			Approved:            false,
			JudgeAvailable:      true,
			CalibratedSeverity:  "info",
			ProofStatus:         "REFUTED",
			EconomicFeasibility: "Inviável / Falso Positivo: lucro fabricado por falha metodológica no teste de fork/tempo.",
			Confidence:          0.99,
			Critique:            methReject,
		}, 0
	}
	if methErrEv := strings.TrimSpace(fmt.Sprintf("%v", finding.Evidence["poc_methodology_error"])); methErrEv != "" && methErrEv != "<nil>" {
		return JudgeVerdict{
			Approved:            false,
			JudgeAvailable:      true,
			CalibratedSeverity:  "info",
			ProofStatus:         "REFUTED",
			EconomicFeasibility: "Inviável / Falso Positivo: falha metodológica detectada pelo verificador determinístico de PoC.",
			Confidence:          0.99,
			Critique:            methErrEv,
		}, 0
	}

	base := EvaluateFindingDeterministic(finding.Severity, finding.Category, finding.Description, impactStr, hasCompiledPoC)
	failClosed := func(reason string, tokens int) (JudgeVerdict, int) {
		if len(methWarnings) > 0 {
			reason += " Alertas não adjudicados: " + strings.Join(methWarnings, " ")
		}
		return JudgeVerdict{
			Approved:            false,
			JudgeAvailable:      false,
			CalibratedSeverity:  base.CalibratedSeverity,
			ProofStatus:         "REVIEW_UNAVAILABLE",
			EconomicFeasibility: "Revisão do Juiz indisponível — achado NÃO aprovado automaticamente (fail-closed).",
			Confidence:          0.0,
			Critique:            reason,
		}, tokens
	}

	if client == nil || !client.Enabled() {
		return failClosed("Cliente LLM do Juiz não configurado ou indisponível.", 0)
	}

	sys := `Você é o JUIZ ECONÔMICO E DE SEVERIDADE (Independent Audit Judge — padrão Sherlock/Spearbit) do ChainArtex.
Seu papel é ser CÉTICO, TÉCNICO e RIGOROSO contra FALSOS POSITIVOS:
1. Verifique se o cenário é realmente explorável sem privilégios de governança confiável e sem "bola de cristal" (lookahead).
2. REJEITE IMEDIATAMENTE ("approved": false, "proof_status": "REFUTED", "calibrated_severity": "info") falsos positivos de Time-Travel / Lookahead:
   - Se a PoC vende na Perna 1 em um bloco/timestamp T1, avança o tempo com vm.warp/vm.roll aplicando um novo preço histórico de oráculo em T2 (onde o preço de mercado caiu/subiu), e compra na Perna 2 em T2: isso é especulação direcional sabendo o preço futuro (lookahead), NÃO é exploit de dreno do protocolo!
   - Se a PoC fixa um fork (createSelectFork no bloco B0), usa vm.warp/vm.roll para atualizar apenas o oráculo alvo para um bloco futuro B1, e liquida na Uniswap/Pancake cujo estado no fork ficou congelado no bloco antigo B0: isso é arbitragem fictícia contra estado congelado do fork, NÃO existe na mainnet!
   - Se o ciclo de 2 pernas no MESMO preço de oráculo (mesma cotação pós-choque) dá prejuízo por causa das taxas do pool, ou se a documentação do protocolo já classifica o mecanismo como Known Issue / Out of Scope, REJEITE ("approved": false, "proof_status": "REFUTED").
3. Analise o CONTEXTO DE HERANÇA e funções de emergência/repay/migrate nos contratos ancestrais.
4. Quantifique a viabilidade econômica: o lucro líquido no MESMO preço justo supera taxas (spreadFee, notionalFee, flashLoanFee, slippage, gas)?
5. Calibre a severidade justa (critical, high, medium, low, info).

Responda ESTRITAMENTE com UM ÚNICO objeto JSON puro (sem markdown, sem chamadas de ferramentas):
{"approved": true, "calibrated_severity": "high", "proof_status": "VERIFIED-POC|CODE-VERIFIED|CODE-VERIFIED (PoC pendente)|REFUTED", "economic_feasibility": "...", "confidence": 0.90, "critique": "..."}`

	var user strings.Builder
	user.WriteString(fmt.Sprintf("CANDIDATO A ACHADO:\n- Título: %s\n- Severidade Proposta: %s\n- Categoria: %s\n- Local: %v:%v (%v)\n- Descrição: %s\n- Impacto: %v\n- Remediação: %s\n",
		finding.Title, finding.Severity, finding.Category,
		finding.Evidence["file"], finding.Evidence["line"], finding.Evidence["function"],
		finding.Description, finding.Evidence["impact"], finding.Remediation))
	if len(methWarnings) > 0 {
		user.WriteString("\nALERTAS DO VERIFICADOR METODOLÓGICO:\n- " + strings.Join(methWarnings, "\n- ") + "\n")
	}
	if strings.TrimSpace(pocSummary) != "" {
		user.WriteString("\nRESULTADO DO POC-PROVER (FOUNDRY):\n" + pocSummary + "\n")
	}
	if pocCode != "" {
		user.WriteString("\nCÓDIGO DA POC SOLIDITY:\n" + truncateText(pocCode, 3500) + "\n")
	}
	if strings.TrimSpace(hierarchyCtx) != "" {
		user.WriteString("\nCONTEXTO DE HERANÇA & FUNÇÕES DE EMERGÊNCIA:\n" + truncateText(hierarchyCtx, 2500) + "\n")
	}

	judgeClient := client.WithoutTools()
	totalTokens := 0
	var parsed JudgeVerdict
	parsedOK := false
	promptText := user.String()

	for attempt := 1; attempt <= 2; attempt++ {
		resp, err := judgeClient.Chat(ctx, sys, promptText)
		totalTokens += resp.TokensUsed
		if err != nil {
			if attempt == 2 {
				return failClosed("Erro na chamada ao Juiz independente: "+err.Error(), totalTokens)
			}
			continue
		}
		raw := strings.TrimSpace(resp.Content)
		if raw == "" && strings.TrimSpace(resp.Reasoning) != "" {
			raw = strings.TrimSpace(resp.Reasoning)
		}
		raw = strings.TrimPrefix(raw, "```json")
		raw = strings.TrimPrefix(raw, "```")
		raw = strings.TrimSuffix(raw, "```")
		if start := strings.Index(raw, "{"); start >= 0 {
			if end := strings.LastIndex(raw, "}"); end > start {
				raw = raw[start : end+1]
			}
		}
		if candidate, err := parseJudgeVerdict(raw); err == nil {
			parsed = candidate
			parsedOK = true
			break
		}
		promptText = user.String() + "\n\nATENÇÃO: sua resposta anterior não pôde ser lida como JSON. Responda APENAS com o objeto JSON puro {\"approved\": false|true, \"calibrated_severity\": \"...\", \"proof_status\": \"...\", \"economic_feasibility\": \"...\", \"confidence\": 0.9, \"critique\": \"...\"}."
	}

	if !parsedOK {
		return failClosed("Resposta do Juiz em formato JSON inválido ou incompleto (fail-closed).", totalTokens)
	}
	parsed.JudgeAvailable = true
	if !parsed.Approved && parsed.ProofStatus == "VERIFIED-POC" {
		parsed.ProofStatus = "REFUTED"
	}
	// Preserve hard VERIFIED-POC proof status only if Foundry actually compiled, passed, and bound to target
	if hasCompiledPoC && parsed.Approved {
		parsed.ProofStatus = "VERIFIED-POC"
	} else if !hasCompiledPoC && parsed.ProofStatus == "VERIFIED-POC" {
		parsed.ProofStatus = "CODE-VERIFIED (PoC pendente)"
	}
	return parsed, totalTokens
}

// Each response is decoded independently. Missing fields cannot inherit values
// from a previous malformed response, and the model cannot set availability.
func parseJudgeVerdict(raw string) (JudgeVerdict, error) {
	var wire struct {
		Approved    *bool    `json:"approved"`
		Severity    *string  `json:"calibrated_severity"`
		Proof       *string  `json:"proof_status"`
		Feasibility *string  `json:"economic_feasibility"`
		Confidence  *float64 `json:"confidence"`
		Critique    *string  `json:"critique"`
	}
	if err := json.Unmarshal([]byte(raw), &wire); err != nil {
		return JudgeVerdict{}, err
	}
	if wire.Approved == nil || wire.Severity == nil || wire.Proof == nil || wire.Feasibility == nil || wire.Confidence == nil || wire.Critique == nil {
		return JudgeVerdict{}, fmt.Errorf("incomplete judge response")
	}
	severity := strings.ToLower(strings.TrimSpace(*wire.Severity))
	switch severity {
	case "critical", "high", "medium", "low", "info":
	default:
		return JudgeVerdict{}, fmt.Errorf("invalid severity")
	}
	proof := strings.TrimSpace(*wire.Proof)
	switch proof {
	case "VERIFIED-POC", "CODE-VERIFIED", "CODE-VERIFIED (PoC pendente)", "REFUTED":
	default:
		return JudgeVerdict{}, fmt.Errorf("invalid proof status")
	}
	if *wire.Confidence < 0 || *wire.Confidence > 1 || strings.TrimSpace(*wire.Feasibility) == "" || strings.TrimSpace(*wire.Critique) == "" {
		return JudgeVerdict{}, fmt.Errorf("invalid confidence or missing review rationale")
	}
	if *wire.Approved && proof == "REFUTED" {
		return JudgeVerdict{}, fmt.Errorf("contradictory approval")
	}
	return JudgeVerdict{Approved: *wire.Approved, CalibratedSeverity: severity, ProofStatus: proof, EconomicFeasibility: *wire.Feasibility, Confidence: *wire.Confidence, Critique: *wire.Critique}, nil
}
