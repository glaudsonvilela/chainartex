package evm

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"chainartex/internal/graph"
)

type SourceFile struct {
	Path    string
	RelPath string
	Content string
	Lines   []string
}

type ContractInfo struct {
	Kind      string // contract, interface, library, abstract contract
	Name      string
	Inherits  []string
	FilePath  string
	Line      int
	Functions []FunctionInfo
	Modifiers []string
	Roles     []string
	Oracles   []string
	Tokens    []string
}

type FunctionInfo struct {
	Name       string
	Visibility string
	Modifiers  []string
	Payable    bool
	StartLine  int
	EndLine    int
	Body       string
}

type StaticFinding struct {
	RuleID      string
	Title       string
	Category    string // logic, economic, oracle, rounding, reentrancy, access_control, accounting
	Severity    string // critical, high, medium, low, info
	Confidence  float64
	FilePath    string
	Line        int
	Function    string
	Description string
	Impact      string
	Remediation string
	Snippet     string
}

type FoundryRunResult struct {
	Available   bool   `json:"available"`
	HasProject  bool   `json:"has_project"`
	Command     string `json:"command"`
	Success     bool   `json:"success"`
	DurationMs  int64  `json:"duration_ms"`
	Output      string `json:"output"`
	FailedTests int    `json:"failed_tests"`
	PassedTests int    `json:"passed_tests"`
}

var (
	reContract = regexp.MustCompile(`(?m)^\s*(abstract\s+contract|contract|interface|library)\s+([A-Za-z_][A-Za-z0-9_]*)(?:\s+is\s+([^{]+))?\s*\{`)
	reFunction = regexp.MustCompile(`(?m)^\s*function\s+([A-Za-z_][A-Za-z0-9_]*)\s*\(([^)]*)\)\s*([^{;]*)\{`)
	reModifier = regexp.MustCompile(`(?m)^\s*modifier\s+([A-Za-z_][A-Za-z0-9_]*)`)
	reDivMul   = regexp.MustCompile(`\b[A-Za-z_][A-Za-z0-9_]*\s*/\s*[A-Za-z0-9_()]+\s*\*`)
)

func LoadSolidityFiles(root string) ([]SourceFile, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("target path error: %w", err)
	}
	if !info.IsDir() {
		if !strings.HasSuffix(root, ".sol") {
			return nil, fmt.Errorf("target file is not a .sol file: %s", root)
		}
		b, err := os.ReadFile(root)
		if err != nil {
			return nil, err
		}
		content := string(b)
		return []SourceFile{{
			Path:    root,
			RelPath: filepath.Base(root),
			Content: content,
			Lines:   strings.Split(content, "\n"),
		}}, nil
	}

	skipDirs := map[string]bool{
		"node_modules": true,
		"lib":          true,
		"out":          true,
		"cache":        true,
		"artifacts":    true,
		".git":         true,
		"test":         true,
		"tests":        true,
		"script":       true,
		"dependencies": true,
		"openzeppelin": true,
		"mocks":        true,
		"mock":         true,
	}

	var files []SourceFile
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && skipDirs[strings.ToLower(d.Name())] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".sol") || strings.HasSuffix(d.Name(), ".t.sol") || strings.HasSuffix(d.Name(), ".s.sol") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		content := string(b)
		files = append(files, SourceFile{
			Path:    path,
			RelPath: rel,
			Content: content,
			Lines:   strings.Split(content, "\n"),
		})
		return nil
	})
	return files, err
}

func BuildProtocolGraph(auditID string, files []SourceFile) ([]ContractInfo, []graph.AssetNode, []graph.AssetEdge) {
	var contracts []ContractInfo
	var nodes []graph.AssetNode
	var edges []graph.AssetEdge
	nodeByID := map[string]bool{}
	addNode := func(n graph.AssetNode) {
		if !nodeByID[n.ID] {
			nodeByID[n.ID] = true
			nodes = append(nodes, n)
		}
	}

	for _, f := range files {
		matches := reContract.FindAllStringSubmatchIndex(f.Content, -1)
		for idx, m := range matches {
			kind := strings.TrimSpace(f.Content[m[2]:m[3]])
			name := strings.TrimSpace(f.Content[m[4]:m[5]])
			startLine := 1 + strings.Count(f.Content[:m[0]], "\n")
			endOffset := len(f.Content)
			if idx+1 < len(matches) {
				endOffset = matches[idx+1][0]
			}
			block := f.Content[m[0]:endOffset]

			var inherits []string
			if m[6] >= 0 && m[7] >= 0 {
				raw := f.Content[m[6]:m[7]]
				for _, part := range strings.Split(raw, ",") {
					p := strings.TrimSpace(part)
					if p != "" {
						inherits = append(inherits, p)
					}
				}
			}

			cInfo := ContractInfo{
				Kind:     kind,
				Name:     name,
				Inherits: inherits,
				FilePath: f.RelPath,
				Line:     startLine,
			}

			// Modifiers / roles
			for _, mm := range reModifier.FindAllStringSubmatch(block, -1) {
				cInfo.Modifiers = append(cInfo.Modifiers, mm[1])
			}
			for _, roleHint := range []string{"onlyOwner", "onlyAdmin", "onlyGovernance", "onlyGuardian", "onlyRole", "nonReentrant"} {
				if strings.Contains(block, roleHint) {
					cInfo.Roles = append(cInfo.Roles, roleHint)
				}
			}
			// Oracles
			for _, oracleHint := range []string{"latestRoundData", "getReserves", "slot0", "getPrice", "priceFeed", "oracle"} {
				if strings.Contains(block, oracleHint) {
					cInfo.Oracles = append(cInfo.Oracles, oracleHint)
				}
			}
			// Token interactions
			for _, tokHint := range []string{"ERC20", "IERC20", "ERC4626", "transferFrom", "safeTransfer", "mint(", "burn("} {
				if strings.Contains(block, tokHint) {
					cInfo.Tokens = append(cInfo.Tokens, tokHint)
				}
			}

			// Extract functions
			fnMatches := reFunction.FindAllStringSubmatchIndex(block, -1)
			for _, fm := range fnMatches {
				fnName := block[fm[2]:fm[3]]
				attrs := strings.TrimSpace(block[fm[6]:fm[7]])
				fnStart := startLine + strings.Count(block[:fm[0]], "\n")
				body := extractBraceBlock(block[fm[1]-1:])
				fnEnd := fnStart + strings.Count(body, "\n")

				vis := "internal"
				for _, v := range []string{"external", "public", "private", "internal"} {
					if strings.Contains(attrs, v) {
						vis = v
						break
					}
				}
				cInfo.Functions = append(cInfo.Functions, FunctionInfo{
					Name:       fnName,
					Visibility: vis,
					Modifiers:  extractModifierTokens(attrs),
					Payable:    strings.Contains(attrs, "payable"),
					StartLine:  fnStart,
					EndLine:    fnEnd,
					Body:       body,
				})
			}

			contracts = append(contracts, cInfo)

			cNodeID := fmt.Sprintf("%s:contract:%s", auditID, name)
			nodeType := "contract"
			if strings.Contains(kind, "interface") {
				nodeType = "interface"
			} else if strings.Contains(kind, "library") {
				nodeType = "library"
			}
			addNode(graph.AssetNode{
				ID:       cNodeID,
				AuditID:  auditID,
				Type:     nodeType,
				Name:     name,
				FilePath: f.RelPath,
				Line:     startLine,
				Metadata: map[string]any{
					"kind":           kind,
					"function_count": len(cInfo.Functions),
					"inherits":       inherits,
					"oracles":        cInfo.Oracles,
					"roles":          cInfo.Roles,
				},
			})

			for _, parent := range inherits {
				pID := fmt.Sprintf("%s:contract:%s", auditID, parent)
				addNode(graph.AssetNode{
					ID:      pID,
					AuditID: auditID,
					Type:    "contract",
					Name:    parent,
				})
				edges = append(edges, graph.AssetEdge{
					ID:       fmt.Sprintf("%s:inherits:%s:%s", auditID, name, parent),
					AuditID:  auditID,
					SourceID: cNodeID,
					TargetID: pID,
					Relation: "inherits",
				})
			}

			for _, role := range cInfo.Roles {
				rID := fmt.Sprintf("%s:role:%s", auditID, role)
				addNode(graph.AssetNode{
					ID:       rID,
					AuditID:  auditID,
					Type:     "role",
					Name:     role,
					FilePath: f.RelPath,
				})
				edges = append(edges, graph.AssetEdge{
					ID:       fmt.Sprintf("%s:guarded:%s:%s", auditID, name, role),
					AuditID:  auditID,
					SourceID: cNodeID,
					TargetID: rID,
					Relation: "guarded_by",
				})
			}

			for _, oracle := range cInfo.Oracles {
				oID := fmt.Sprintf("%s:oracle:%s", auditID, oracle)
				addNode(graph.AssetNode{
					ID:       oID,
					AuditID:  auditID,
					Type:     "oracle",
					Name:     oracle,
					FilePath: f.RelPath,
				})
				edges = append(edges, graph.AssetEdge{
					ID:       fmt.Sprintf("%s:oracle:%s:%s", auditID, name, oracle),
					AuditID:  auditID,
					SourceID: cNodeID,
					TargetID: oID,
					Relation: "uses_oracle",
				})
			}

			if len(cInfo.Tokens) > 0 {
				tID := fmt.Sprintf("%s:token:ERC20Flow:%s", auditID, name)
				addNode(graph.AssetNode{
					ID:       tID,
					AuditID:  auditID,
					Type:     "token",
					Name:     name + " Value Flow",
					FilePath: f.RelPath,
					Metadata: map[string]any{"primitives": cInfo.Tokens},
				})
				edges = append(edges, graph.AssetEdge{
					ID:       fmt.Sprintf("%s:holds:%s", auditID, name),
					AuditID:  auditID,
					SourceID: cNodeID,
					TargetID: tID,
					Relation: "holds_token",
				})
			}
		}
	}

	return contracts, nodes, edges
}

// RunStaticAndEconomicChecks scans contracts for high-signal logic and economic vulnerabilities.
func RunStaticAndEconomicChecks(contracts []ContractInfo) []StaticFinding {
	var findings []StaticFinding

	for _, c := range contracts {
		if strings.Contains(c.Kind, "interface") {
			continue
		}
		for _, fn := range c.Functions {
			body := fn.Body
			isEntry := fn.Visibility == "external" || fn.Visibility == "public"

			// 1. Spot Price / Reserve Oracle Manipulation (Economic - Critical/High)
			if strings.Contains(body, "getReserves(") || (strings.Contains(body, "balanceOf(") && (strings.Contains(strings.ToLower(fn.Name), "price") || strings.Contains(strings.ToLower(fn.Name), "borrow") || strings.Contains(strings.ToLower(fn.Name), "liquidat"))) {
				findings = append(findings, StaticFinding{
					RuleID:      "ECON-ORACLE-SPOT",
					Title:       fmt.Sprintf("Spot Price / Reserve Dependency in %s.%s", c.Name, fn.Name),
					Category:    "oracle",
					Severity:    "critical",
					Confidence:  0.88,
					FilePath:    c.FilePath,
					Line:        fn.StartLine,
					Function:    fn.Name,
					Description: "Valoração ou decisão econômica depende diretamente de reservas spot (getReserves/balanceOf), suscetível a manipulação intra-bloco via flash loan.",
					Impact:      "Um agente econômico pode distorcer o preço spot em uma única transação, permitindo empréstimos subcolateralizados, liquidações indevidas ou drenagem de liquidez.",
					Remediation: "Substituir preço spot por oráculo resistente a manipulação (TWAP multi-bloco ou Chainlink com checagem de staleness, roundId e limites de desvio).",
					Snippet:     truncate(body, 280),
				})
			}

			// 2. ERC-4626 / Vault Share Inflation & Rounding (Economic - High)
			if (strings.Contains(body, "totalSupply") && strings.Contains(body, "balanceOf(address(this))")) ||
				(strings.Contains(body, "totalAssets") && strings.Contains(body, "totalSupply") && strings.Contains(body, "/") && !strings.Contains(body, "1e") && !strings.Contains(body, "DECIMALS_OFFSET")) {
				findings = append(findings, StaticFinding{
					RuleID:      "ECON-VAULT-INFLATION",
					Title:       fmt.Sprintf("Vault Share Inflation / Donation Accounting Risk in %s.%s", c.Name, fn.Name),
					Category:    "economic",
					Severity:    "high",
					Confidence:  0.84,
					FilePath:    c.FilePath,
					Line:        fn.StartLine,
					Function:    fn.Name,
					Description: "Cálculo de shares depende de saldo bruto do contrato (balanceOf(address(this))) ou totalAssets sem offset virtual/dead shares e sem validação de shares > 0.",
					Impact:      "Primeiro depositante pode doar ativos diretamente ao vault para inflar o preço por share, causando arredondamento para 0 shares em depósitos subsequentes.",
					Remediation: "Usar contabilidade interna estrita em vez de balanceOf(address(this)), aplicar virtual shares/assets (ERC-4626 offset) ou queimar dead shares iniciais, e exigir shares > 0.",
					Snippet:     truncate(body, 280),
				})
			}

			// 3. Reentrancy / CEI Violation (Logic - High)
			callIdx := firstIndexAny(body, []string{".call{", ".transfer(", ".send("})
			if callIdx >= 0 && !hasModifier(fn.Modifiers, "nonReentrant") {
				afterCall := body[callIdx:]
				if strings.Contains(afterCall, "-=") || strings.Contains(afterCall, "+=") || strings.Contains(afterCall, " = 0") || strings.Contains(afterCall, "balances[") {
					findings = append(findings, StaticFinding{
						RuleID:      "LOGIC-CEI-REENTRANCY",
						Title:       fmt.Sprintf("State Update After External Call (CEI Violation) in %s.%s", c.Name, fn.Name),
						Category:    "reentrancy",
						Severity:    "high",
						Confidence:  0.90,
						FilePath:    c.FilePath,
						Line:        fn.StartLine,
						Function:    fn.Name,
						Description: "Chamada externa de transferência de valor ocorre antes da atualização de variáveis de estado sem guarda nonReentrant.",
						Impact:      "Contrato receptor malicioso pode reentrar na função ou em funções correlatas (cross-function) antes da baixa do saldo, drenando fundos do protocolo.",
						Remediation: "Aplicar estritamente o padrão Checks-Effects-Interactions (atualizar estado antes da chamada externa) e adicionar ReentrancyGuard (nonReentrant).",
						Snippet:     truncate(body, 280),
					})
				}
			}

			// 4. Unprotected Privileged / Economic Parameter Setter (Access Control - Critical/High)
			lowerFn := strings.ToLower(fn.Name)
			isSensitiveName := strings.HasPrefix(lowerFn, "set") || strings.Contains(lowerFn, "withdrawfee") ||
				strings.Contains(lowerFn, "sweep") || strings.Contains(lowerFn, "upgrade") ||
				strings.Contains(lowerFn, "pause") || lowerFn == "mint" || lowerFn == "initialize"
			if isEntry && isSensitiveName && !hasAccessControl(fn.Modifiers, body) {
				findings = append(findings, StaticFinding{
					RuleID:      "LOGIC-UNPROTECTED-ADMIN",
					Title:       fmt.Sprintf("Missing Access Control on Sensitive Function %s.%s", c.Name, fn.Name),
					Category:    "access_control",
					Severity:    "critical",
					Confidence:  0.86,
					FilePath:    c.FilePath,
					Line:        fn.StartLine,
					Function:    fn.Name,
					Description: "Função pública/externa que altera parâmetros críticos ou privilégios econômicos sem modifier de controle de acesso nem checagem explícita de msg.sender.",
					Impact:      "Qualquer endereço externo pode alterar taxas, trocar o oráculo, cunhar tokens ou redirecionar fundos do protocolo.",
					Remediation: "Adicionar modifier de governança/proprietário (ex.: onlyOwner / onlyRole) e considerar timelock + validação de limites (bounds) para parâmetros econômicos.",
					Snippet:     truncate(body, 280),
				})
			}

			// 5. Chainlink Oracle Missing Staleness / Validation (Oracle - Medium/High)
			if strings.Contains(body, "latestRoundData(") && (!strings.Contains(body, "updatedAt") || !strings.Contains(body, "> 0")) {
				findings = append(findings, StaticFinding{
					RuleID:      "ECON-ORACLE-STALE",
					Title:       fmt.Sprintf("Unvalidated Chainlink latestRoundData in %s.%s", c.Name, fn.Name),
					Category:    "oracle",
					Severity:    "medium",
					Confidence:  0.82,
					FilePath:    c.FilePath,
					Line:        fn.StartLine,
					Function:    fn.Name,
					Description: "Retorno de latestRoundData() utilizado sem validação completa de preço positivo (answer > 0) e frescor (block.timestamp - updatedAt <= heartbeat).",
					Impact:      "Preços defasados ou zerados durante congestionamento/falha do feed podem resultar em liquidações incorretas ou arbitragem contra o protocolo.",
					Remediation: "Validar answer > 0, updatedAt > 0, block.timestamp - updatedAt <= MAX_STALENESS e answeredInRound >= roundId.",
					Snippet:     truncate(body, 280),
				})
			}

			// 6. Division Before Multiplication (Rounding / Precision Loss - Medium)
			if reDivMul.MatchString(body) {
				findings = append(findings, StaticFinding{
					RuleID:      "ECON-ROUNDING-DIVMUL",
					Title:       fmt.Sprintf("Division Before Multiplication (Precision Loss) in %s.%s", c.Name, fn.Name),
					Category:    "rounding",
					Severity:    "medium",
					Confidence:  0.76,
					FilePath:    c.FilePath,
					Line:        fn.StartLine,
					Function:    fn.Name,
					Description: "Detectada divisão inteira seguida de multiplicação na aritmética do contrato, truncando casas decimais prematuramente.",
					Impact:      "Perda sistemática de precisão em taxas, juros ou recompensas; usuários podem zerar taxas dividindo operações em valores menores (dust).",
					Remediation: "Multiplicar antes de dividir (ou usar mulDiv com direção de arredondamento explícita em favor do protocolo).",
					Snippet:     truncate(body, 280),
				})
			}
		}
	}

	return findings
}

// RunFoundrySandbox executes `forge test` strictly inside the local repository sandbox.
func RunFoundrySandbox(ctx context.Context, targetPath, foundryBinDir string) FoundryRunResult {
	res := FoundryRunResult{}
	forgeBin := "forge"
	if foundryBinDir != "" {
		candidate := filepath.Join(foundryBinDir, "forge")
		if _, err := os.Stat(candidate); err == nil {
			forgeBin = candidate
		}
	}
	if _, err := exec.LookPath(forgeBin); err != nil {
		res.Available = false
		res.Output = "forge binary not found"
		return res
	}
	res.Available = true

	if _, err := os.Stat(filepath.Join(targetPath, "foundry.toml")); err != nil {
		res.HasProject = false
		res.Output = "No foundry.toml detected in target directory; skipped local forge test run."
		return res
	}
	res.HasProject = true
	res.Command = forgeBin + " test --no-match-contract ForkLive"

	runCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	cmd := exec.CommandContext(runCtx, forgeBin, "test", "-vv")
	cmd.Dir = targetPath
	// Enforce offline/local sandbox safety: prevent accidental RPC calls if not configured
	cmd.Env = append(os.Environ(), "FOUNDRY_OFFLINE=true")

	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out

	start := time.Now()
	err := cmd.Run()
	res.DurationMs = time.Since(start).Milliseconds()
	res.Output = truncate(out.String(), 6000)
	res.Success = err == nil

	for _, line := range strings.Split(out.String(), "\n") {
		if strings.Contains(line, "[PASS]") {
			res.PassedTests++
		}
		if strings.Contains(line, "[FAIL") {
			res.FailedTests++
		}
	}
	return res
}

func extractBraceBlock(s string) string {
	depth := 0
	started := false
	for i, ch := range s {
		if ch == '{' {
			depth++
			started = true
		} else if ch == '}' {
			depth--
			if started && depth == 0 {
				return s[:i+1]
			}
		}
	}
	return truncate(s, 1200)
}

func extractModifierTokens(attrs string) []string {
	ignore := map[string]bool{
		"external": true, "public": true, "internal": true, "private": true,
		"view": true, "pure": true, "payable": true, "virtual": true, "override": true,
		"returns": true,
	}
	var out []string
	for _, tok := range strings.Fields(attrs) {
		clean := strings.Trim(tok, "(),")
		if strings.HasPrefix(clean, "returns") {
			break
		}
		if clean != "" && !ignore[clean] {
			out = append(out, clean)
		}
	}
	return out
}

func hasModifier(mods []string, name string) bool {
	for _, m := range mods {
		if strings.EqualFold(m, name) {
			return true
		}
	}
	return false
}

func hasAccessControl(mods []string, body string) bool {
	for _, m := range mods {
		lm := strings.ToLower(m)
		if strings.Contains(lm, "only") || strings.Contains(lm, "auth") || strings.Contains(lm, "admin") || strings.Contains(lm, "owner") || strings.Contains(lm, "gov") || strings.Contains(lm, "role") {
			return true
		}
	}
	if strings.Contains(body, "msg.sender == owner") || strings.Contains(body, "msg.sender != owner") ||
		strings.Contains(body, "hasRole(") || strings.Contains(body, "_checkOwner(") {
		return true
	}
	return false
}

func firstIndexAny(s string, needles []string) int {
	best := -1
	for _, n := range needles {
		if idx := strings.Index(s, n); idx >= 0 && (best == -1 || idx < best) {
			best = idx
		}
	}
	return best
}

func truncate(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
