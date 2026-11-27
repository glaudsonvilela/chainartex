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
	hasPoC := fmt.Sprintf("%v", finding.Evidence["proof_status"]) == "VERIFIED-POC" &&
		fmt.Sprintf("%v", finding.Evidence["poc_run_id"]) != "" &&
		fmt.Sprintf("%v", finding.Evidence["poc_run_id"]) != "<nil>"
	return RunLLMJudgeReviewWithContext(ctx, client, finding, "", "", hasPoC)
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
	base := EvaluateFindingDeterministic(finding.Severity, finding.Category, finding.Description, fmt.Sprintf("%v", finding.Evidence["impact"]), hasCompiledPoC)
	failClosed := func(reason string, tokens int) (JudgeVerdict, int) {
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
Seu papel é ser CÉTICO, TÉCNICO e RIGOROSO:
1. Verifique se o cenário é realmente explorável ou alcançável sem privilégios de governança confiável.
2. Analise o CONTEXTO DE HERANÇA e funções de emergência/repay/migrate nos contratos ancestrais: existe um caminho de recuperação que reduz o impacto (ex: de Critical para High ou Medium)?
3. Quantifique a viabilidade econômica: o lucro líquido supera taxas (depositFee, withdrawFee, flashLoanFee, slippage, gas)?
4. Considere o resultado do PoC-Prover (Foundry): se há PoC compilado e aprovado com vínculo real (VERIFIED-POC), aumente a confiança; se não houve PoC ou falhou por pré-condição impossível, seja cético e calibre ou rejeite ("approved": false).
5. Calibre a severidade justa (critical, high, medium, low, info).

Responda ESTRITAMENTE em JSON válido:
{"approved": true, "calibrated_severity": "high", "proof_status": "VERIFIED-POC|CODE-VERIFIED|CODE-VERIFIED (PoC pendente)|REFUTED", "economic_feasibility": "...", "confidence": 0.90, "critique": "..."}`

	var user strings.Builder
	user.WriteString(fmt.Sprintf("CANDIDATO A ACHADO:\n- Título: %s\n- Severidade Proposta: %s\n- Categoria: %s\n- Local: %v:%v (%v)\n- Descrição: %s\n- Impacto: %v\n- Remediação: %s\n",
		finding.Title, finding.Severity, finding.Category,
		finding.Evidence["file"], finding.Evidence["line"], finding.Evidence["function"],
		finding.Description, finding.Evidence["impact"], finding.Remediation))
	if strings.TrimSpace(pocSummary) != "" {
		user.WriteString("\nRESULTADO DO POC-PROVER (FOUNDRY):\n" + pocSummary + "\n")
	}
	if strings.TrimSpace(hierarchyCtx) != "" {
		user.WriteString("\nCONTEXTO DE HERANÇA & FUNÇÕES DE EMERGÊNCIA:\n" + truncateText(hierarchyCtx, 2500) + "\n")
	}

	resp, err := client.Chat(ctx, sys, user.String())
	if err != nil {
		return failClosed("Erro na chamada ao Juiz independente: "+err.Error(), resp.TokensUsed)
	}
	raw := strings.TrimSpace(resp.Content)
	raw = strings.TrimPrefix(raw, "```json")
	raw = strings.TrimPrefix(raw, "```")
	raw = strings.TrimSuffix(raw, "```")
	if start := strings.Index(raw, "{"); start >= 0 {
		if end := strings.LastIndex(raw, "}"); end > start {
			raw = raw[start : end+1]
		}
	}
	var parsed JudgeVerdict
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil || strings.TrimSpace(parsed.CalibratedSeverity) == "" {
		return failClosed("Resposta do Juiz em formato JSON inválido ou incompleto (fail-closed).", resp.TokensUsed)
	}
	parsed.JudgeAvailable = true
	// Preserve hard VERIFIED-POC proof status only if Foundry actually compiled, passed, and bound to target
	if hasCompiledPoC && parsed.Approved {
		parsed.ProofStatus = "VERIFIED-POC"
	} else if !hasCompiledPoC && parsed.ProofStatus == "VERIFIED-POC" {
		parsed.ProofStatus = "CODE-VERIFIED (PoC pendente)"
	}
	return parsed, resp.TokensUsed
}
