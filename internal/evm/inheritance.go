package evm

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

type FunctionRef struct {
	Contract string
	FilePath string
	Line     int
}

type ContractHierarchy struct {
	ContractToFile  map[string]string
	FileToContracts map[string][]string
	Parents         map[string][]string
	Ancestors       map[string][]string
	Children        map[string][]string
	Siblings        map[string][]string
	FunctionDefs    map[string][]FunctionRef
}

var (
	reContractInherit = regexp.MustCompile(`(?m)^\s*(?:abstract\s+)?(contract|interface|library)\s+([A-Za-z_][A-Za-z0-9_]*)(?:\s+is\s+([^{]+))?\s*\{`)
	reFuncDef         = regexp.MustCompile(`^\s*(?:function\s+([A-Za-z_][A-Za-z0-9_]*)|(?:(receive|fallback|constructor)))\s*\(`)
)

// BuildInheritanceGraph extracts Solidity inheritance trees (parents, transitive ancestors, children, siblings)
// and indexes every function definition across the repository for inheritance-aware navigation.
func BuildInheritanceGraph(files []SourceFile) *ContractHierarchy {
	h := &ContractHierarchy{
		ContractToFile:  map[string]string{},
		FileToContracts: map[string][]string{},
		Parents:         map[string][]string{},
		Ancestors:       map[string][]string{},
		Children:        map[string][]string{},
		Siblings:        map[string][]string{},
		FunctionDefs:    map[string][]FunctionRef{},
	}

	for _, f := range files {
		matches := reContractInherit.FindAllStringSubmatchIndex(f.Content, -1)
		type contractSpan struct {
			name      string
			startLine int
		}
		var spans []contractSpan

		for _, m := range matches {
			name := f.Content[m[4]:m[5]]
			startLine := 1 + strings.Count(f.Content[:m[0]], "\n")
			spans = append(spans, contractSpan{name: name, startLine: startLine})

			// Prefer non-interface/non-duplicate mapping, or first seen
			if _, exists := h.ContractToFile[name]; !exists {
				h.ContractToFile[name] = f.RelPath
			}
			h.FileToContracts[f.RelPath] = append(h.FileToContracts[f.RelPath], name)

			if m[6] >= 0 && m[7] >= 0 {
				rawParents := f.Content[m[6]:m[7]]
				for _, part := range strings.Split(rawParents, ",") {
					p := strings.TrimSpace(part)
					if idx := strings.IndexAny(p, "( \t\n\r"); idx > 0 {
						p = p[:idx]
					}
					if p != "" && p != name {
						h.Parents[name] = appendUniqueStr(h.Parents[name], p)
						h.Children[p] = appendUniqueStr(h.Children[p], name)
					}
				}
			}
		}

		// Index functions (including receive(), fallback(), constructor()) per contract span
		for lineIdx, line := range f.Lines {
			fm := reFuncDef.FindStringSubmatch(line)
			if len(fm) < 2 {
				continue
			}
			fnName := fm[1]
			if fnName == "" && len(fm) >= 3 {
				fnName = fm[2]
			}
			if fnName == "" {
				continue
			}
			lineNum := lineIdx + 1
			owner := ""
			for _, sp := range spans {
				if sp.startLine <= lineNum {
					owner = sp.name
				}
			}
			h.FunctionDefs[fnName] = append(h.FunctionDefs[fnName], FunctionRef{
				Contract: owner,
				FilePath: f.RelPath,
				Line:     lineNum,
			})
		}
	}

	// Compute transitive ancestors via BFS
	for name := range h.ContractToFile {
		visited := map[string]bool{name: true}
		queue := append([]string{}, h.Parents[name]...)
		var ancestors []string
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			if visited[cur] {
				continue
			}
			visited[cur] = true
			ancestors = append(ancestors, cur)
			for _, gp := range h.Parents[cur] {
				if !visited[gp] {
					queue = append(queue, gp)
				}
			}
		}
		h.Ancestors[name] = ancestors
	}

	// Compute sibling contracts (sharing at least one direct parent)
	for name, parents := range h.Parents {
		for _, p := range parents {
			for _, ch := range h.Children[p] {
				if ch != name {
					h.Siblings[name] = appendUniqueStr(h.Siblings[name], ch)
				}
			}
		}
		sort.Strings(h.Siblings[name])
	}

	return h
}

// ResolveFunctionLocation finds funcName in filePath first, then walks inherited ancestors automatically.
// Also returns other contracts (siblings/cousins) implementing the same function name.
func (h *ContractHierarchy) ResolveFunctionLocation(filePath, funcName string) (resolvedFile, ownerContract, inheritedFrom string, peers []FunctionRef) {
	defs := h.FunctionDefs[strings.TrimSpace(funcName)]
	if len(defs) == 0 {
		return "", "", "", nil
	}

	normPath := strings.TrimPrefix(filePath, "./")
	for _, d := range defs {
		if d.FilePath == normPath || strings.HasSuffix(d.FilePath, normPath) {
			resolvedFile = d.FilePath
			ownerContract = d.Contract
			break
		}
	}

	// Walk inheritance ancestors if not directly defined in filePath
	if resolvedFile == "" {
		contractsInFile := h.FileToContracts[normPath]
		if len(contractsInFile) == 0 {
			for fp, cs := range h.FileToContracts {
				if strings.HasSuffix(fp, normPath) {
					contractsInFile = cs
					break
				}
			}
		}
		for _, cName := range contractsInFile {
			for _, anc := range h.Ancestors[cName] {
				for _, d := range defs {
					if d.Contract == anc {
						resolvedFile = d.FilePath
						ownerContract = d.Contract
						inheritedFrom = fmt.Sprintf("%s → herda de %s (%s:%d)", cName, anc, d.FilePath, d.Line)
						break
					}
				}
				if resolvedFile != "" {
					break
				}
			}
			if resolvedFile != "" {
				break
			}
		}
	}

	for _, d := range defs {
		if d.FilePath != resolvedFile || d.Contract != ownerContract {
			peers = append(peers, d)
		}
	}
	return resolvedFile, ownerContract, inheritedFrom, peers
}

// FormatContractHierarchy produces a concise inheritance, sibling, emergency-function, and caller map in 1 turn.
func (h *ContractHierarchy) FormatContractHierarchy(target, funcName string, files []SourceFile) string {
	target = strings.TrimSpace(target)
	contractName := target

	// Resolve if user passed a file path instead of contract name
	if _, ok := h.ContractToFile[contractName]; !ok {
		norm := strings.TrimPrefix(target, "./")
		if cs := h.FileToContracts[norm]; len(cs) > 0 {
			contractName = cs[len(cs)-1]
		} else {
			for fp, cs := range h.FileToContracts {
				if strings.HasSuffix(fp, norm) && len(cs) > 0 {
					contractName = cs[len(cs)-1]
					break
				}
			}
		}
	}

	var sb strings.Builder
	fileOfContract := h.ContractToFile[contractName]
	if fileOfContract == "" {
		sb.WriteString(fmt.Sprintf("Contrato '%s' não encontrado diretamente no workspace local.\n", target))
	} else {
		sb.WriteString(fmt.Sprintf("HIERARQUIA DE HERANÇA — %s (%s)\n", contractName, fileOfContract))
		if len(h.Parents[contractName]) > 0 {
			sb.WriteString("- Pais diretos: " + strings.Join(h.Parents[contractName], ", ") + "\n")
		}
		if len(h.Ancestors[contractName]) > 0 {
			var ancFmt []string
			for _, a := range h.Ancestors[contractName] {
				if af := h.ContractToFile[a]; af != "" {
					ancFmt = append(ancFmt, fmt.Sprintf("%s (%s)", a, af))
				} else {
					ancFmt = append(ancFmt, a+" (externo)")
				}
			}
			sb.WriteString("- Cadeia completa de ancestrais: " + strings.Join(ancFmt, " → ") + "\n")
		}
		if len(h.Children[contractName]) > 0 {
			sb.WriteString("- Contratos filhos (herdam dele): " + strings.Join(h.Children[contractName], ", ") + "\n")
		}
		if len(h.Siblings[contractName]) > 0 {
			sb.WriteString("- Contratos irmãos (mesmo pai — podem compartilhar bugs!): " + strings.Join(h.Siblings[contractName], ", ") + "\n")
		}

		// List emergency / recovery / admin functions available across contract + ancestors (critical for DoS/stuck-funds checks!)
		chain := append([]string{contractName}, h.Ancestors[contractName]...)
		chainSet := map[string]bool{}
		for _, c := range chain {
			chainSet[c] = true
		}
		var recoveryFns []string
		for fn, defs := range h.FunctionDefs {
			low := strings.ToLower(fn)
			if strings.Contains(low, "repay") || strings.Contains(low, "migrate") || strings.Contains(low, "sweep") ||
				strings.Contains(low, "emergency") || strings.Contains(low, "withdraw") || strings.Contains(low, "rebalance") ||
				strings.Contains(low, "deleverage") || strings.Contains(low, "recover") || strings.Contains(low, "pause") {
				for _, d := range defs {
					if chainSet[d.Contract] {
						recoveryFns = append(recoveryFns, fmt.Sprintf("%s.%s (%s:%d)", d.Contract, fn, d.FilePath, d.Line))
					}
				}
			}
		}
		sort.Strings(recoveryFns)
		if len(recoveryFns) > 25 {
			recoveryFns = recoveryFns[:25]
		}
		if len(recoveryFns) > 0 {
			sb.WriteString("\nFunções de rebalance/resgate/emergência na cadeia de herança:\n")
			for _, rf := range recoveryFns {
				sb.WriteString("  - " + rf + "\n")
			}
		}
	}

	if fn := strings.TrimSpace(funcName); fn != "" {
		sb.WriteString(fmt.Sprintf("\nDEFINIÇÕES E CHAMADORES DE '%s':\n", fn))
		for _, d := range h.FunctionDefs[fn] {
			sb.WriteString(fmt.Sprintf("  [DEF] %s.%s em %s:%d\n", d.Contract, fn, d.FilePath, d.Line))
		}
		callCount := 0
		for _, f := range files {
			for idx, line := range f.Lines {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "*") {
					continue
				}
				if strings.Contains(line, fn+"(") && !strings.Contains(line, "function "+fn) {
					sb.WriteString(fmt.Sprintf("  [CALL] %s:%d: %s\n", f.RelPath, idx+1, trimmed))
					callCount++
					if callCount >= 20 {
						break
					}
				}
			}
			if callCount >= 20 {
				break
			}
		}
	}
	return sb.String()
}

func appendUniqueStr(slice []string, item string) []string {
	for _, s := range slice {
		if s == item {
			return slice
		}
	}
	return append(slice, item)
}
