package evm

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

type StateCouplingEntry struct {
	Contract string
	FilePath string
	Variable string
	Writers  []string
	Readers  []string
}

var (
	reStateVar = regexp.MustCompile(`(?m)^\s*(?:mapping\s*\([^;]+\)|(?:uint\d*|int\d*|address|bool|bytes\d*|string|IERC20|IPoolAccountant|[A-Z][A-Za-z0-9_]*)(?:\[\])?)\s+(?:public|internal|private)?\s*([a-zA-Z_][a-zA-Z0-9_]*)\s*(?:=|;)`)
)

// ExtractStateCouplingMatrix identifies shared state variables and which functions READ vs WRITE them.
// Novel cross-function logic & economic bugs overwhelmingly occur where multiple functions mutate/read the same state variable.
func ExtractStateCouplingMatrix(contracts []ContractInfo) []StateCouplingEntry {
	var out []StateCouplingEntry
	ignoreNames := map[string]bool{
		"VERSION": true, "MAX_BPS": true, "NAME": true, "SYMBOL": true, "DECIMALS": true,
	}

	for _, c := range contracts {
		if strings.Contains(c.Kind, "interface") || strings.Contains(c.Kind, "library") {
			continue
		}
		if len(c.Functions) < 2 {
			continue
		}

		// Collect candidate variable names mutated across functions
		varWriters := map[string]map[string]bool{}
		varReaders := map[string]map[string]bool{}

		reWrite := regexp.MustCompile(`\b([a-z_][A-Za-z0-9_]{2,})\s*(?:\[[^\]]+\]\s*)*(?:\+=|-=|\*=|/=|=[^=])`)
		for _, fn := range c.Functions {
			for _, m := range reWrite.FindAllStringSubmatch(fn.Body, -1) {
				v := m[1]
				if ignoreNames[v] || strings.HasPrefix(v, "_") || isSolidityKeyword(v) {
					continue
				}
				if varWriters[v] == nil {
					varWriters[v] = map[string]bool{}
				}
				varWriters[v][fn.Name] = true
			}
		}

		// Find all functions reading those mutated state variables
		for v := range varWriters {
			reIdent := regexp.MustCompile(`\b` + regexp.QuoteMeta(v) + `\b`)
			for _, fn := range c.Functions {
				if reIdent.MatchString(fn.Body) && !varWriters[v][fn.Name] {
					if varReaders[v] == nil {
						varReaders[v] = map[string]bool{}
					}
					varReaders[v][fn.Name] = true
				}
			}
		}

		for v, wMap := range varWriters {
			rMap := varReaders[v]
			// Keep high-coupling state variables (multiple writers OR writer+readers across functions)
			if len(wMap)+len(rMap) < 2 {
				continue
			}
			var writers, readers []string
			for w := range wMap {
				writers = append(writers, w)
			}
			for r := range rMap {
				readers = append(readers, r)
			}
			sort.Strings(writers)
			sort.Strings(readers)
			out = append(out, StateCouplingEntry{
				Contract: c.Name,
				FilePath: c.FilePath,
				Variable: v,
				Writers:  writers,
				Readers:  readers,
			})
		}
	}

	// Sort by coupling degree descending (most interconnected state variables first!)
	sort.Slice(out, func(i, j int) bool {
		di := len(out[i].Writers)*2 + len(out[i].Readers)
		dj := len(out[j].Writers)*2 + len(out[j].Readers)
		if di != dj {
			return di > dj
		}
		return out[i].Contract < out[j].Contract
	})
	return out
}

func FormatStateCouplingReport(entries []StateCouplingEntry, maxEntries int) string {
	if len(entries) == 0 {
		return "Nenhuma variável de estado fortemente acoplada identificada."
	}
	if maxEntries <= 0 || maxEntries > len(entries) {
		maxEntries = len(entries)
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("MATRIZ DE ACOPLAMENTO DE ESTADO (Top %d variáveis críticas compartilhadas entre funções):\n", maxEntries))
	for i := 0; i < maxEntries; i++ {
		e := entries[i]
		sb.WriteString(fmt.Sprintf("- %s.%s (%s)\n    WRITERS (%d): %s\n    READERS (%d): %s\n",
			e.Contract, e.Variable, e.FilePath,
			len(e.Writers), strings.Join(e.Writers, ", "),
			len(e.Readers), strings.Join(e.Readers, ", ")))
	}
	return sb.String()
}

func isSolidityKeyword(s string) bool {
	kw := map[string]bool{
		"uint": true, "uint256": true, "uint128": true, "uint64": true, "uint32": true, "uint8": true,
		"int": true, "int256": true, "bool": true, "address": true, "bytes": true, "bytes32": true,
		"string": true, "memory": true, "storage": true, "calldata": true, "return": true, "returns": true,
		"require": true, "revert": true, "assert": true, "emit": true, "delete": true, "struct": true,
		"mapping": true, "true": true, "false": true, "this": true, "super": true, "msg": true, "block": true,
		"tx": true, "abi": true, "type": true, "unchecked": true, "for": true, "while": true, "if": true, "else": true,
		"amount": true, "shares": true, "value": true, "result": true, "index": true, "length": true, "success": true,
	}
	return kw[s]
}
