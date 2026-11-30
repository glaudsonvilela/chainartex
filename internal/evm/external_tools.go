package evm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type ToolRunReport struct {
	Tool         string `json:"tool"`
	Available    bool   `json:"available"`
	Executed     bool   `json:"executed"`
	Success      bool   `json:"success"`
	DurationMs   int64  `json:"duration_ms"`
	FindingCount int    `json:"finding_count"`
	Summary      string `json:"summary"`
}

// RunSlither executes Slither locally with JSON output and converts detectors into StaticFindings.
func RunSlither(ctx context.Context, targetPath, slitherBin, foundryBinDir string) ([]StaticFinding, ToolRunReport) {
	rep := ToolRunReport{Tool: "slither"}
	if slitherBin == "" {
		rep.Summary = "slither binary not detected"
		return nil, rep
	}
	if _, err := os.Stat(slitherBin); err != nil {
		if _, err2 := exec.LookPath(slitherBin); err2 != nil {
			rep.Summary = "slither binary not accessible"
			return nil, rep
		}
	}
	rep.Available = true

	tmpJSON := filepath.Join(os.TempDir(), fmt.Sprintf("chainartex-slither-%d.json", time.Now().UnixNano()))
	defer os.Remove(tmpJSON)

	runCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	cmd := exec.CommandContext(runCtx, slitherBin, ".", "--json", tmpJSON, "--exclude-dependencies")
	cmd.Dir = targetPath
	// Ensure forge/solc paths are visible to Slither
	pathEnv := os.Getenv("PATH")
	extraDirs := []string{filepath.Dir(slitherBin)}
	if foundryBinDir != "" {
		extraDirs = append(extraDirs, foundryBinDir)
	}
	if home, err := os.UserHomeDir(); err == nil {
		extraDirs = append(extraDirs, filepath.Join(home, ".solc-select", "artifacts"))
	}
	cmd.Env = append(os.Environ(), "PATH="+strings.Join(extraDirs, ":")+":"+pathEnv)

	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out

	start := time.Now()
	_ = cmd.Run() // Slither returns non-zero when findings exist; inspect JSON file directly.
	rep.DurationMs = time.Since(start).Milliseconds()
	rep.Executed = true

	raw, err := os.ReadFile(tmpJSON)
	if err != nil || len(raw) == 0 {
		rep.Success = false
		rep.Summary = "Slither executed without JSON output: " + truncate(out.String(), 320)
		return nil, rep
	}

	var parsed struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
		Results struct {
			Detectors []struct {
				Check       string `json:"check"`
				Impact      string `json:"impact"`
				Confidence  string `json:"confidence"`
				Description string `json:"description"`
				Elements    []struct {
					Type          string `json:"type"`
					Name          string `json:"name"`
					SourceMapping struct {
						FilenameRelative string `json:"filename_relative"`
						Lines            []int  `json:"lines"`
					} `json:"source_mapping"`
				} `json:"elements"`
			} `json:"detectors"`
		} `json:"results"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		rep.Success = false
		rep.Summary = "Failed to parse Slither JSON: " + err.Error()
		return nil, rep
	}

	if !parsed.Success {
		rep.Success = false
		rep.Summary = "Slither reported execution failure: " + truncate(parsed.Error, 320)
		return nil, rep
	}

	var findings []StaticFinding
	for _, d := range parsed.Results.Detectors {
		sev := mapSlitherSeverity(d.Impact)
		if sev == "info" {
			continue // keep high-signal logic/security findings
		}
		file := ""
		line := 0
		fnName := ""
		for _, el := range d.Elements {
			if file == "" && el.SourceMapping.FilenameRelative != "" {
				file = el.SourceMapping.FilenameRelative
			}
			if line == 0 && len(el.SourceMapping.Lines) > 0 {
				line = el.SourceMapping.Lines[0]
			}
			if el.Type == "function" && fnName == "" {
				fnName = el.Name
			}
		}
		// Skip test/mock files reported by Slither
		if strings.HasPrefix(file, "test/") || strings.HasSuffix(file, ".t.sol") {
			continue
		}

		findings = append(findings, StaticFinding{
			RuleID:      "SLITHER-" + strings.ToUpper(d.Check),
			Title:       fmt.Sprintf("[Slither] %s%s", d.Check, formatTargetSuffix(file, fnName)),
			Category:    categorizeExternalCheck(d.Check, d.Description),
			Severity:    sev,
			Confidence:  mapSlitherConfidence(d.Confidence),
			FilePath:    file,
			Line:        line,
			Function:    fnName,
			Description: truncate(strings.TrimSpace(d.Description), 480),
			Impact:      fmt.Sprintf("Detector Slither '%s' (impact=%s, confidence=%s).", d.Check, d.Impact, d.Confidence),
			Remediation: remediationForCheck(d.Check),
		})
	}

	rep.Success = true
	rep.FindingCount = len(findings)
	rep.Summary = fmt.Sprintf("Slither concluído em %dms (%d achados acionáveis).", rep.DurationMs, len(findings))
	return findings, rep
}

// RunAderyn executes Cyfrin Aderyn locally with JSON output if installed.
func RunAderyn(ctx context.Context, targetPath, aderynBin string) ([]StaticFinding, ToolRunReport) {
	rep := ToolRunReport{Tool: "aderyn"}
	if aderynBin == "" {
		rep.Summary = "aderyn binary not detected (install via cyfrinup/cargo to enable)"
		return nil, rep
	}
	if _, err := os.Stat(aderynBin); err != nil {
		if _, err2 := exec.LookPath(aderynBin); err2 != nil {
			rep.Summary = "aderyn binary not accessible"
			return nil, rep
		}
	}
	rep.Available = true

	tmpJSON := filepath.Join(os.TempDir(), fmt.Sprintf("chainartex-aderyn-%d.json", time.Now().UnixNano()))
	defer os.Remove(tmpJSON)

	runCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	cmd := exec.CommandContext(runCtx, aderynBin, ".", "--output", tmpJSON)
	cmd.Dir = targetPath
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out

	start := time.Now()
	err := cmd.Run()
	rep.DurationMs = time.Since(start).Milliseconds()
	rep.Executed = true

	raw, readErr := os.ReadFile(tmpJSON)
	if err != nil && readErr != nil {
		rep.Success = false
		rep.Summary = "Aderyn failed: " + truncate(out.String(), 320)
		return nil, rep
	}

	type aderynIssue struct {
		Title       string `json:"title"`
		Description string `json:"description"`
		Detector    string `json:"detector_name"`
		Instances   []struct {
			ContractPath string `json:"contract_path"`
			LineNo       int    `json:"line_no"`
		} `json:"instances"`
	}
	var parsed struct {
		HighIssues struct {
			Issues []aderynIssue `json:"issues"`
		} `json:"high_issues"`
		LowIssues struct {
			Issues []aderynIssue `json:"issues"`
		} `json:"low_issues"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		rep.Success = false
		rep.Summary = "Failed to parse Aderyn JSON: " + err.Error()
		return nil, rep
	}

	var findings []StaticFinding
	appendIssues := func(issues []aderynIssue, sev string) {
		for _, iss := range issues {
			file := ""
			line := 0
			if len(iss.Instances) > 0 {
				file = iss.Instances[0].ContractPath
				line = iss.Instances[0].LineNo
			}
			findings = append(findings, StaticFinding{
				RuleID:      "ADERYN-" + strings.ToUpper(iss.Detector),
				Title:       fmt.Sprintf("[Aderyn] %s", iss.Title),
				Category:    categorizeExternalCheck(iss.Detector, iss.Description),
				Severity:    sev,
				Confidence:  0.80,
				FilePath:    file,
				Line:        line,
				Description: truncate(iss.Description, 480),
				Impact:      fmt.Sprintf("Achado estático Aderyn (%s) em %d instância(s).", iss.Detector, len(iss.Instances)),
				Remediation: "Revisar todas as instâncias reportadas pelo Aderyn e validar proteção com testes Foundry.",
			})
		}
	}
	appendIssues(parsed.HighIssues.Issues, "high")
	appendIssues(parsed.LowIssues.Issues, "low")

	rep.Success = true
	rep.FindingCount = len(findings)
	rep.Summary = fmt.Sprintf("Aderyn concluído em %dms (%d achados).", rep.DurationMs, len(findings))
	return findings, rep
}

// DeduplicateFindings merges overlapping findings from built-in analyzers, Slither, and Aderyn.
func DeduplicateFindings(groups ...[]StaticFinding) []StaticFinding {
	seen := make(map[string]int)
	out := make([]StaticFinding, 0)

	for _, g := range groups {
		for _, f := range g {
			key := fmt.Sprintf("%s|%s|%s", filepath.Base(f.FilePath), strings.ToLower(f.Function), f.Category)
			if f.Function == "" {
				key = fmt.Sprintf("%s|%d|%s", filepath.Base(f.FilePath), f.Line, f.Category)
			}
			if idx, exists := seen[key]; exists {
				// Merge confidence boost & keep higher severity
				if severityRank(f.Severity) > severityRank(out[idx].Severity) {
					out[idx].Severity = f.Severity
				}
				if out[idx].Confidence < 0.96 {
					out[idx].Confidence += 0.06
					if out[idx].Confidence > 0.98 {
						out[idx].Confidence = 0.98
					}
				}
				if !strings.Contains(out[idx].RuleID, f.RuleID) {
					out[idx].RuleID = out[idx].RuleID + "+" + f.RuleID
				}
				continue
			}
			seen[key] = len(out)
			out = append(out, f)
		}
	}
	return out
}

func mapSlitherSeverity(impact string) string {
	switch strings.ToLower(impact) {
	case "high":
		return "high"
	case "medium":
		return "medium"
	case "low":
		return "low"
	default:
		return "info"
	}
}

func mapSlitherConfidence(conf string) float64 {
	switch strings.ToLower(conf) {
	case "high":
		return 0.90
	case "medium":
		return 0.78
	default:
		return 0.65
	}
}

func categorizeExternalCheck(check, desc string) string {
	s := strings.ToLower(check + " " + desc)
	switch {
	case strings.Contains(s, "reentran"):
		return "reentrancy"
	case strings.Contains(s, "divide-before-multiply") || strings.Contains(s, "precision") || strings.Contains(s, "rounding"):
		return "rounding"
	case strings.Contains(s, "oracle") || strings.Contains(s, "price") || strings.Contains(s, "reserve"):
		return "oracle"
	case strings.Contains(s, "access") || strings.Contains(s, "owner") || strings.Contains(s, "arbitrary-send") || strings.Contains(s, "unprotected"):
		return "access_control"
	case strings.Contains(s, "unchecked-transfer") || strings.Contains(s, "erc20") || strings.Contains(s, "balance"):
		return "economic"
	default:
		return "logic"
	}
}

func remediationForCheck(check string) string {
	switch strings.ToLower(check) {
	case "reentrancy-eth", "reentrancy-no-eth", "reentrancy-benign":
		return "Aplicar Checks-Effects-Interactions (CEI) e proteger com OpenZeppelin ReentrancyGuard (nonReentrant)."
	case "divide-before-multiply":
		return "Realizar multiplicações antes das divisões inteiras ou usar Math.mulDiv com arredondamento explícito."
	case "unchecked-transfer":
		return "Usar SafeERC20 (safeTransfer / safeTransferFrom) e verificar retorno booleano das chamadas ERC-20."
	default:
		return "Corrigir o padrão apontado pelo Slither e adicionar teste de regressão/invariante no Foundry."
	}
}

func formatTargetSuffix(file, fn string) string {
	if fn != "" {
		return " in " + fn
	}
	if file != "" {
		return " in " + filepath.Base(file)
	}
	return ""
}

func severityRank(sev string) int {
	switch strings.ToLower(sev) {
	case "critical":
		return 4
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	default:
		return 0
	}
}
