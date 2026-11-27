package evm

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	rePragma      = regexp.MustCompile(`(?m)^\s*pragma\s+solidity\s+[^;]+;`)
	reConstructor = regexp.MustCompile(`(?s)constructor\s*\([^)]*\)`)
	reCustomError = regexp.MustCompile(`(?m)^\s*error\s+([A-Za-z_][A-Za-z0-9_]*\([^)]*\));`)
)

// ExtractFoundryHarnessContext builds a compact, ready-to-compile cheatsheet of constructors,
// custom errors, valid remappings, and an actual setUp() snippet from the repo's existing test/*.t.sol files.
// This eliminates 90% of LLM Foundry compilation errors (wrong constructor arity, invented imports, etc.).
func ExtractFoundryHarnessContext(repoDir string, files []SourceFile) string {
	var sb strings.Builder
	sb.WriteString("=== HARNESS DE COMPILAÇÃO FOUNDRY (USE EXATAMENTE ESTAS ASSINATURAS E IMPORTS) ===\n")

	// 1. Pragma + layout detection
	hasFoundryToml := false
	if _, err := os.Stat(filepath.Join(repoDir, "foundry.toml")); err == nil {
		hasFoundryToml = true
	}
	if hasFoundryToml {
		sb.WriteString("- Layout: Foundry nativo (teste roda em test/chainartex/<Nome>.t.sol → importe contratos com \"../../src/...\" ou remapping).\n")
	} else {
		sb.WriteString("- Layout: Hardhat/contracts (teste roda em test_chainartex/<Nome>.t.sol → importe com \"../contracts/...\").\n")
	}
	for _, f := range files {
		if m := rePragma.FindString(f.Content); m != "" {
			sb.WriteString("- Pragma do repo: " + strings.TrimSpace(m) + "\n")
			break
		}
	}

	// 2. Exact remappings.txt (so agents NEVER invent invalid lib/solady/... paths)
	if b, err := os.ReadFile(filepath.Join(repoDir, "remappings.txt")); err == nil && len(b) > 0 {
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		if len(lines) > 10 {
			lines = lines[:10]
		}
		sb.WriteString("- Remappings válidos: " + strings.Join(lines, " | ") + "\n")
	}

	// 3. Exact constructor(...) signatures + custom errors for every core contract
	sb.WriteString("\nCONSTRUTORES & ERROS DOS CONTRATOS CORE:\n")
	ctorCount := 0
	for _, f := range files {
		if strings.Contains(strings.ToLower(f.RelPath), "/interfaces/") {
			continue
		}
		ctors := reConstructor.FindAllString(f.Content, 2)
		errs := reCustomError.FindAllStringSubmatch(f.Content, 8)
		hasReceive := strings.Contains(f.Content, "receive()")
		hasFallback := strings.Contains(f.Content, "fallback()")
		if len(ctors) == 0 && len(errs) == 0 && !hasReceive && !hasFallback {
			continue
		}
		sb.WriteString(fmt.Sprintf("- %s:", f.RelPath))
		if hasReceive {
			sb.WriteString(" [TEM receive()]")
		}
		if hasFallback {
			sb.WriteString(" [TEM fallback()]")
		}
		sb.WriteString("\n")
		for _, c := range ctors {
			clean := strings.Join(strings.Fields(c), " ")
			sb.WriteString("    " + clean + "\n")
			ctorCount++
		}
		if len(errs) > 0 {
			var eNames []string
			for _, em := range errs {
				eNames = append(eNames, em[1])
			}
			sb.WriteString("    errors: " + strings.Join(eNames, ", ") + "\n")
		}
		if ctorCount >= 14 {
			break
		}
	}

	// 4. Extract a real setUp() / deployment reference from existing test/*.t.sol files!
	if snippet := extractExistingTestSetupSnippet(repoDir); snippet != "" {
		sb.WriteString("\nEXEMPLO REAL DE DEPLOY/setUp() DO PRÓPRIO REPOSITÓRIO (COPIE AS ASSINATURAS DE DEPLOY DAQUI):\n")
		sb.WriteString(snippet + "\n")
	}

	// 5. Hard Solidity syntax guardrails
	sb.WriteString("\nREGRAS DE SINTAXE SOLIDITY (EVITE ERROS DE COMPILAÇÃO):\n")
	sb.WriteString("- NÃO existe 'bytes48' em Solidity (apenas bytes1..bytes32 ou 'bytes memory', ex: abi.encodePacked(bytes32(uint256(1)), bytes16(uint128(2)))).\n")
	sb.WriteString("- NÃO use palavras reservadas como nome de variável: 'days', 'hours', 'minutes', 'seconds', 'wei', 'gwei', 'ether'.\n")
	sb.WriteString("- Use exatamente o número de argumentos dos construtores listados acima!\n")

	return sb.String()
}

func extractExistingTestSetupSnippet(repoDir string) string {
	testDir := filepath.Join(repoDir, "test")
	entries, err := os.ReadDir(testDir)
	if err != nil {
		return ""
	}
	// Prefer Base*.sol or main *.t.sol files that define setUp()
	var candidates []string
	var fallback []string
	_ = filepath.WalkDir(testDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".sol") || strings.Contains(path, "chainartex") {
			return nil
		}
		low := strings.ToLower(d.Name())
		if strings.Contains(low, "base") || strings.Contains(low, "setup") || strings.Contains(low, "harness") {
			candidates = append(candidates, path)
		} else if strings.HasSuffix(low, ".t.sol") {
			fallback = append(fallback, path)
		}
		return nil
	})
	_ = entries
	candidates = append(candidates, fallback...)

	for _, p := range candidates {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		txt := string(b)
		if !strings.Contains(txt, "function setUp(") && !strings.Contains(txt, "new ") {
			continue
		}
		rel, _ := filepath.Rel(repoDir, p)
		lines := strings.Split(txt, "\n")
		var out strings.Builder
		out.WriteString("// Referência: " + rel + "\n")
		// Collect imports
		impCount := 0
		for _, l := range lines {
			t := strings.TrimSpace(l)
			if strings.HasPrefix(t, "import ") {
				out.WriteString(t + "\n")
				impCount++
				if impCount >= 10 {
					break
				}
			}
		}
		// Extract setUp() body (up to 45 lines)
		for i, l := range lines {
			if strings.Contains(l, "function setUp(") {
				end := i + 45
				if end > len(lines) {
					end = len(lines)
				}
				for j := i; j < end; j++ {
					out.WriteString(lines[j] + "\n")
					if j > i && strings.TrimSpace(lines[j]) == "}" {
						break
					}
				}
				return out.String()
			}
		}
	}
	return ""
}
