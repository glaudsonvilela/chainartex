package evm

import (
	"fmt"
	"sort"
	"strings"

	"chainartex/internal/graph"
)

type SubsystemCoverage struct {
	Subsystem       string   `json:"subsystem"`
	TotalContracts  int      `json:"total_contracts"`
	CoveredCount    int      `json:"covered_count"`
	CoveragePct     float64  `json:"coverage_pct"`
	UncoveredSample []string `json:"uncovered_sample"`
}

// MultiDimensionalCoverage separates static file reading from actual EVM execution,
// state-variable coupling coverage, and property/invariant verification.
type MultiDimensionalCoverage struct {
	TotalCoreContracts     int     `json:"total_core_contracts"`
	StaticReadCount        int     `json:"static_read_count"`
	StaticReadPct          float64 `json:"static_read_pct"`
	ExecutedContractsCount int     `json:"executed_contracts_count"`
	ExecutionTestPct       float64 `json:"execution_test_pct"`
	TotalCoupledStateVars  int     `json:"total_coupled_state_vars"`
	CoveredStateVarsCount  int     `json:"covered_state_vars_count"`
	StateCouplingPct       float64 `json:"state_coupling_pct"`
	PropertyVerifiedCount  int     `json:"property_verified_count"`
	PropertyInvariantPct   float64 `json:"property_invariant_pct"`
}

func classifySubsystem(filePath, contractName string) string {
	s := strings.ToLower(filePath + " " + contractName)
	switch {
	case strings.Contains(s, "flashloan") || strings.Contains(s, "callback"):
		return "flashloan_callbacks"
	case strings.Contains(s, "accountant") || strings.Contains(s, "accounting") || strings.Contains(s, "fee"):
		return "accounting_fees"
	case strings.Contains(s, "oracle") || strings.Contains(s, "price") || strings.Contains(s, "twap"):
		return "oracles_pricing"
	case strings.Contains(s, "swap") || strings.Contains(s, "router") || strings.Contains(s, "dex"):
		return "swapper_dex"
	case strings.Contains(s, "strateg"):
		return "strategies"
	case strings.Contains(s, "pool") || strings.Contains(s, "vault"):
		return "core_pool_vault"
	case strings.Contains(s, "govern") || strings.Contains(s, "proxy") || strings.Contains(s, "upgrade") || strings.Contains(s, "admin") || strings.Contains(s, "batch"):
		return "governance_upgrade"
	default:
		return "other"
	}
}

// ComputeMultiDimensionalCoverage computes 4 distinct coverage dimensions so that reading files
// is never conflated with execution, state, or property coverage.
func ComputeMultiDimensionalCoverage(
	contracts []ContractInfo,
	explNodes []graph.ExplorationNode,
	readFiles map[string]bool,
) MultiDimensionalCoverage {
	var mc MultiDimensionalCoverage
	var coreContracts []ContractInfo
	for _, c := range contracts {
		if strings.Contains(c.Kind, "interface") || strings.Contains(c.Kind, "library") {
			continue
		}
		coreContracts = append(coreContracts, c)
	}
	mc.TotalCoreContracts = len(coreContracts)
	if mc.TotalCoreContracts == 0 {
		return mc
	}

	staticRead := map[string]bool{}
	executedContracts := map[string]bool{}
	propertyContracts := map[string]bool{}

	for fp, ok := range readFiles {
		if ok {
			norm := strings.TrimPrefix(fp, "./")
			for _, c := range coreContracts {
				if c.FilePath == norm || strings.HasSuffix(c.FilePath, norm) {
					staticRead[c.Name] = true
				}
			}
		}
	}

	var allEvidenceText strings.Builder
	for _, n := range explNodes {
		if n.Kind == "finding" || n.Kind == "discarded" || n.Kind == "fact" || n.Kind == "invariant_run" {
			allEvidenceText.WriteString(" ")
			allEvidenceText.WriteString(strings.ToLower(n.Title + " " + n.Description))
			if f, ok := n.Evidence["file"].(string); ok {
				allEvidenceText.WriteString(" " + strings.ToLower(f))
			}
		}
		if n.Kind == "invariant_run" {
			compiled, _ := n.Evidence["compiled"].(bool)
			solCode := strings.ToLower(fmt.Sprintf("%v", n.Evidence["solidity_code"]))
			allEvidenceText.WriteString(" " + solCode)
			if compiled && solCode != "" {
				hasProp := strings.Contains(solCode, "assert") ||
					strings.Contains(solCode, "expectrevert") ||
					strings.Contains(solCode, "testfuzz_") ||
					strings.Contains(solCode, "invariant_")
				for _, c := range coreContracts {
					cLow := strings.ToLower(c.Name)
					if len(cLow) >= 3 && strings.Contains(solCode, cLow) {
						executedContracts[c.Name] = true
						staticRead[c.Name] = true
						if hasProp {
							propertyContracts[c.Name] = true
						}
					}
				}
			}
		}
	}

	evHay := allEvidenceText.String()
	for _, c := range coreContracts {
		cLow := strings.ToLower(c.Name)
		if (len(cLow) >= 3 && strings.Contains(evHay, cLow)) || (c.FilePath != "" && strings.Contains(evHay, strings.ToLower(c.FilePath))) {
			staticRead[c.Name] = true
		}
	}

	coupling := ExtractStateCouplingMatrix(contracts)
	mc.TotalCoupledStateVars = len(coupling)
	for _, entry := range coupling {
		vLow := strings.ToLower(entry.Variable)
		if len(vLow) >= 3 && strings.Contains(evHay, vLow) {
			mc.CoveredStateVarsCount++
		}
	}

	mc.StaticReadCount = len(staticRead)
	mc.ExecutedContractsCount = len(executedContracts)
	mc.PropertyVerifiedCount = len(propertyContracts)

	mc.StaticReadPct = (float64(mc.StaticReadCount) / float64(mc.TotalCoreContracts)) * 100
	mc.ExecutionTestPct = (float64(mc.ExecutedContractsCount) / float64(mc.TotalCoreContracts)) * 100
	if mc.TotalCoupledStateVars > 0 {
		mc.StateCouplingPct = (float64(mc.CoveredStateVarsCount) / float64(mc.TotalCoupledStateVars)) * 100
	}
	mc.PropertyInvariantPct = (float64(mc.PropertyVerifiedCount) / float64(mc.TotalCoreContracts)) * 100
	return mc
}

func FormatMultiDimensionalCoverage(mc MultiDimensionalCoverage) string {
	if mc.TotalCoreContracts == 0 {
		return ""
	}
	return fmt.Sprintf(
		"COBERTURA MULTIDIMENSIONAL (4 Dimensões Independentes):\n"+
			"  1. Inspeção Estática (arquivos/contratos lidos)     : %d/%d (%.0f%%)\n"+
			"  2. Execução Real em EVM (contratos em testes Foundry): %d/%d (%.0f%%)\n"+
			"  3. Estado & Acoplamento (variáveis de estado)        : %d/%d (%.0f%%)\n"+
			"  4. Propriedades & Invariantes (assert/fuzz/revert)   : %d/%d (%.0f%%)\n",
		mc.StaticReadCount, mc.TotalCoreContracts, mc.StaticReadPct,
		mc.ExecutedContractsCount, mc.TotalCoreContracts, mc.ExecutionTestPct,
		mc.CoveredStateVarsCount, mc.TotalCoupledStateVars, mc.StateCouplingPct,
		mc.PropertyVerifiedCount, mc.TotalCoreContracts, mc.PropertyInvariantPct,
	)
}

// ComputeSubsystemCoverage keeps backwards compatibility and delegates to honest coverage without readFiles.
func ComputeSubsystemCoverage(contracts []ContractInfo, explNodes []graph.ExplorationNode) []SubsystemCoverage {
	return ComputeHonestSubsystemCoverage(contracts, explNodes, nil)
}

// ComputeHonestSubsystemCoverage only marks a contract as covered when its source file was genuinely read
// (readFiles) or produced substantive evidence (finding / discarded / fact / invariant_run) — never on failed intents.
func ComputeHonestSubsystemCoverage(contracts []ContractInfo, explNodes []graph.ExplorationNode, readFiles map[string]bool) []SubsystemCoverage {
	coveredFiles := map[string]bool{}
	for fp, ok := range readFiles {
		if ok {
			norm := strings.TrimPrefix(fp, "./")
			coveredFiles[norm] = true
		}
	}

	for _, n := range explNodes {
		// Only substantive conclusions count as coverage; bare "goal" or failed "intent" nodes do NOT!
		if n.Kind != "finding" && n.Kind != "discarded" && n.Kind != "fact" && n.Kind != "invariant_run" {
			continue
		}
		if strings.TrimSpace(n.Title) == "" && strings.TrimSpace(n.Description) == "" {
			continue
		}
		hay := strings.ToLower(n.Title + " " + n.Description + " " + n.AnchorAssetID)
		if f, ok := n.Evidence["file"].(string); ok && strings.TrimSpace(f) != "" {
			hay += " " + strings.ToLower(f)
		}
		for _, c := range contracts {
			if strings.Contains(hay, strings.ToLower(c.Name)) || (c.FilePath != "" && strings.Contains(hay, strings.ToLower(c.FilePath))) {
				coveredFiles[c.FilePath] = true
			}
		}
	}

	groups := map[string]*SubsystemCoverage{}
	for _, c := range contracts {
		if strings.Contains(c.Kind, "interface") || strings.Contains(c.Kind, "library") {
			continue
		}
		sub := classifySubsystem(c.FilePath, c.Name)
		if groups[sub] == nil {
			groups[sub] = &SubsystemCoverage{Subsystem: sub}
		}
		g := groups[sub]
		g.TotalContracts++
		if coveredFiles[c.FilePath] {
			g.CoveredCount++
		} else if len(g.UncoveredSample) < 6 {
			g.UncoveredSample = append(g.UncoveredSample, fmt.Sprintf("%s (%s)", c.Name, c.FilePath))
		}
	}

	var out []SubsystemCoverage
	for _, g := range groups {
		if g.TotalContracts > 0 {
			g.CoveragePct = (float64(g.CoveredCount) / float64(g.TotalContracts)) * 100
		}
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CoveragePct != out[j].CoveragePct {
			return out[i].CoveragePct < out[j].CoveragePct // lowest coverage first!
		}
		return out[i].TotalContracts > out[j].TotalContracts
	})
	return out
}

func FormatSubsystemCoverageReport(cov []SubsystemCoverage) string {
	return FormatSubsystemCoverageWithRisks(cov, nil, nil)
}

// FormatSubsystemCoverageWithRisks highlights high-risk uncovered surfaces (delegatecall, flashloan callbacks, pricing views)
// so the Planner avoids tunnel vision on a single strategy contract.
func FormatSubsystemCoverageWithRisks(cov []SubsystemCoverage, surfaces []CallbackSurface, readFiles map[string]bool) string {
	if len(cov) == 0 {
		return "Nenhum contrato core indexado para cálculo de cobertura."
	}
	var sb strings.Builder
	sb.WriteString("MAPA DE COBERTURA POR SUBSISTEMA (inspeção estática + evidências):\n")
	for _, c := range cov {
		sb.WriteString(fmt.Sprintf("- %-20s : %d/%d (%.0f%%)", c.Subsystem, c.CoveredCount, c.TotalContracts, c.CoveragePct))
		if len(c.UncoveredSample) > 0 {
			sb.WriteString(" | Ainda não auditados: " + strings.Join(c.UncoveredSample, ", "))
		}
		sb.WriteString("\n")
	}

	if len(surfaces) > 0 {
		var hot []string
		seen := map[string]bool{}
		for _, s := range surfaces {
			if readFiles != nil && readFiles[s.FilePath] {
				continue
			}
			if s.Kind == "delegatecall_site" || s.Kind == "flashloan_callback" || s.Kind == "readonly_price_view" {
				key := s.Kind + "|" + s.FilePath + "|" + s.Function
				if seen[key] {
					continue
				}
				seen[key] = true
				hot = append(hot, fmt.Sprintf("  * [%s] %s.%s (%s:%d)", strings.ToUpper(s.Kind), s.Contract, s.Function, s.FilePath, s.Line))
				if len(hot) >= 10 {
					break
				}
			}
		}
		if len(hot) > 0 {
			sb.WriteString("\nSUPERFÍCIES DE ALTO RISCO AINDA NÃO AUDITADAS (priorize nas próximas ondas!):\n")
			sb.WriteString(strings.Join(hot, "\n") + "\n")
		}
	}
	return sb.String()
}
