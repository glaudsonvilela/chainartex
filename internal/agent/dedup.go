package agent

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"

	"chainartex/internal/graph"
)

// strArgAny returns the first non-empty string value among tolerant parameter aliases.
func strArgAny(m map[string]any, keys ...string) string {
	if m == nil {
		return ""
	}
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			s := strings.TrimSpace(fmt.Sprintf("%v", v))
			if s != "" && s != "<nil>" {
				return s
			}
		}
	}
	return ""
}

// intArgAny returns the first integer value among tolerant parameter aliases.
func intArgAny(m map[string]any, def int, keys ...string) int {
	if m == nil {
		return def
	}
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			switch n := v.(type) {
			case float64:
				return int(n)
			case int:
				return n
			case int64:
				return int(n)
			}
		}
	}
	return def
}

// ValidateFindingFields prevents workers or the planner from saving half-empty finding cards.
func ValidateFindingFields(title, file, desc, impact, rem string) error {
	var missing []string
	if strings.TrimSpace(title) == "" {
		missing = append(missing, "title")
	}
	if strings.TrimSpace(file) == "" {
		missing = append(missing, "file")
	}
	if strings.TrimSpace(desc) == "" {
		missing = append(missing, "description")
	}
	if strings.TrimSpace(impact) == "" {
		missing = append(missing, "impact")
	}
	if strings.TrimSpace(rem) == "" {
		missing = append(missing, "remediation")
	}
	if len(missing) > 0 {
		return fmt.Errorf("confirm_finding rejeitado: campos obrigatórios vazios: [%s]. Reenvie confirm_finding preenchendo title, severity, category, file, line, function, description, impact e remediation", strings.Join(missing, ", "))
	}
	return nil
}

// FindSemanticDuplicate detects duplicate findings targeting the same contract/root cause across waves.
func FindSemanticDuplicate(existing []graph.ExplorationNode, title, file, fn, desc string) (*graph.ExplorationNode, bool) {
	newBase := normalizedFileBase(file)
	newFn := strings.ToLower(strings.TrimSpace(fn))
	newTitleToks := tokenizeFindingText(title)
	newFullToks := tokenizeFindingText(title + " " + desc)

	for i := range existing {
		n := existing[i]
		if n.Kind != "finding" || n.Status == "discarded" || n.Status == "refuted_by_judge" {
			continue
		}
		exFile := fmt.Sprintf("%v", n.Evidence["file"])
		if exFile == "<nil>" {
			exFile = ""
		}
		exFn := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", n.Evidence["function"])))
		if exFn == "<nil>" {
			exFn = ""
		}
		exBase := normalizedFileBase(exFile)

		// Compare contract affinity: either same file basename, or one side omitted file, or anchor matches
		sameScope := newBase == "" || exBase == "" || newBase == exBase ||
			(newBase != "" && strings.Contains(strings.ToLower(n.AnchorAssetID+" "+n.Title+" "+n.Description), newBase)) ||
			(exBase != "" && strings.Contains(strings.ToLower(title+" "+desc), exBase))
		if !sameScope {
			continue
		}

		exTitleToks := tokenizeFindingText(n.Title)
		exFullToks := tokenizeFindingText(n.Title + " " + n.Description)

		titleOverlap := tokenOverlapCoeff(newTitleToks, exTitleToks)
		fullOverlap := tokenOverlapCoeff(newFullToks, exFullToks)
		fullJaccard := tokenJaccard(newFullToks, exFullToks)

		if titleOverlap >= 0.50 || fullJaccard >= 0.36 || (fullOverlap >= 0.55 && titleOverlap >= 0.30) {
			cp := n
			return &cp, true
		}
		if newFn != "" && exFn != "" && newFn == exFn && fullOverlap >= 0.35 {
			cp := n
			return &cp, true
		}
	}
	return nil, false
}

func normalizedFileBase(f string) string {
	f = strings.TrimSpace(f)
	if f == "" {
		return ""
	}
	base := strings.ToLower(filepath.Base(f))
	return strings.TrimSuffix(base, ".sol")
}

var findingStopwords = map[string]bool{
	"para": true, "com": true, "sem": true, "por": true, "uma": true, "que": true,
	"dos": true, "das": true, "nos": true, "nas": true, "pelo": true, "pela": true,
	"como": true, "mais": true, "pode": true, "permite": true, "quando": true,
	"the": true, "and": true, "for": true, "with": true, "from": true, "that": true,
	"this": true, "into": true, "when": true, "during": true, "allows": true, "via": true,
	"contrato": true, "contract": true, "funcao": true, "function": true, "estado": true,
}

func tokenizeFindingText(s string) map[string]bool {
	out := map[string]bool{}
	var cur strings.Builder
	flush := func() {
		if cur.Len() >= 3 {
			w := cur.String()
			if !findingStopwords[w] {
				// Light PT/EN stem normalization for high-signal security terms
				switch {
				case strings.HasPrefix(w, "sanduich") || strings.HasPrefix(w, "sandwich"):
					w = "sandwich"
				case strings.HasPrefix(w, "recompens") || strings.HasPrefix(w, "reward"):
					w = "reward"
				case strings.HasPrefix(w, "minamountout") || strings.HasPrefix(w, "minout"):
					w = "minamountout"
				case strings.HasPrefix(w, "rebalanc"):
					w = "rebalance"
				case strings.HasPrefix(w, "deleverage") || strings.HasPrefix(w, "desalavanc"):
					w = "deleverage"
				case strings.HasPrefix(w, "underflow"):
					w = "underflow"
				case strings.HasPrefix(w, "slippage"):
					w = "slippage"
				case strings.HasPrefix(w, "harvest"):
					w = "harvest"
				}
				out[w] = true
			}
		}
		cur.Reset()
	}
	for _, r := range strings.ToLower(s) {
		r = foldAccent(r)
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

func foldAccent(r rune) rune {
	switch r {
	case 'á', 'à', 'â', 'ã', 'ä':
		return 'a'
	case 'é', 'è', 'ê', 'ë':
		return 'e'
	case 'í', 'ì', 'î', 'ï':
		return 'i'
	case 'ó', 'ò', 'ô', 'õ', 'ö':
		return 'o'
	case 'ú', 'ù', 'û', 'ü':
		return 'u'
	case 'ç':
		return 'c'
	default:
		return r
	}
}

func tokenJaccard(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for k := range a {
		if b[k] {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

func tokenOverlapCoeff(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for k := range a {
		if b[k] {
			inter++
		}
	}
	minLen := len(a)
	if len(b) < minLen {
		minLen = len(b)
	}
	return float64(inter) / float64(minLen)
}
