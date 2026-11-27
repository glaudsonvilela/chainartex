package llm

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

var catalogEntry = regexp.MustCompile(`(?m)^\d+\. "([a-z_]+)": \{[^\n]*`)

const catalogStart = "=== FERRAMENTAS AUTÔNOMAS ==="
const catalogEnd = "MODO CAÇA CONTÍNUA"
const discoverSchema = `"describe_tools": {"names": ["nome_da_ferramenta"]} — Consulta o schema completo de ferramentas adicionais.`

var coreTools = map[string]bool{
	"list_files": true, "read_code": true, "read_function": true, "search_symbol": true,
	"confirm_finding": true, "discard_hypothesis": true, "finish": true,
}

type toolEntry struct {
	name, line string
	terms      map[string]int
	length     int
	score      float64
}

func toolTerms(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// projectToolCatalog adapts ARTEX's BM25 top-12 projection to ChainArtex's
// JSON-action prompt (there is no provider-native tools array). The stable role
// and English prompt stay before the dynamic catalog for provider prefix caching.
func projectToolCatalog(messages []Message) []Message {
	if len(messages) < 2 || messages[0].Role != "system" {
		return messages
	}
	prompt := messages[0].Content
	begin, end := strings.Index(prompt, catalogStart), strings.Index(prompt, catalogEnd)
	if begin < 0 || end <= begin {
		return messages
	}
	matches := catalogEntry.FindAllStringSubmatch(prompt[begin:end], -1)
	if len(matches) < 20 {
		return messages
	}
	query := messages[1].Content
	for i := max(2, len(messages)-4); i < len(messages); i++ {
		query += "\n" + messages[i].Content
	}
	if strings.TrimSpace(query) == "" {
		return messages
	}
	querySet := map[string]bool{}
	for _, term := range toolTerms(query) {
		querySet[term] = true
	}
	queryTerms := make([]string, 0, len(querySet))
	for term := range querySet {
		queryTerms = append(queryTerms, term)
	}
	sort.Strings(queryTerms)
	entries := make([]toolEntry, 0, len(matches))
	df := map[string]int{}
	total := 0
	for _, m := range matches {
		terms := map[string]int{}
		tokens := toolTerms(m[0])
		for _, term := range tokens {
			terms[term]++
		}
		for term := range terms {
			df[term]++
		}
		entries = append(entries, toolEntry{name: m[1], line: m[0], terms: terms, length: len(tokens)})
		total += len(tokens)
	}
	avg := float64(total) / float64(len(entries))
	var ranked []int
	for i := range entries {
		e := &entries[i]
		if coreTools[e.name] {
			continue
		}
		for _, term := range queryTerms {
			tf := float64(e.terms[term])
			if tf == 0 {
				continue
			}
			idf := math.Log(1 + (float64(len(entries)-df[term])+0.5)/(float64(df[term])+0.5))
			e.score += idf * (tf * 2.2) / (tf + 1.2*(0.25+0.75*float64(e.length)/avg))
		}
		// Exact action requests must beat incidental schema-word overlap.
		if strings.Contains(query, e.name) {
			e.score += 100
		}
		ranked = append(ranked, i)
	}
	sort.Slice(ranked, func(i, j int) bool {
		a, b := entries[ranked[i]], entries[ranked[j]]
		if a.score == b.score {
			return a.name < b.name
		}
		return a.score > b.score
	})
	selected := map[string]bool{}
	for name := range coreTools {
		selected[name] = true
	}
	for _, i := range ranked[:min(12, len(ranked))] {
		selected[entries[i].name] = true
	}
	var lines, deferred []string
	for _, e := range entries {
		if selected[e.name] {
			lines = append(lines, e.line)
		} else {
			deferred = append(deferred, e.name)
		}
	}
	static := strings.TrimSpace(prompt[:begin]) + "\n\n" + strings.TrimSpace(prompt[end:])
	dynamic := catalogStart + "\n" + strings.Join(lines, "\n") + "\n" + discoverSchema + "\nSchemas adicionais disponíveis via describe_tools: " + strings.Join(deferred, ", ")
	out := append([]Message(nil), messages...)
	out[0].Content = static + "\n\n" + dynamic
	return out
}

// DescribeTools only reveals actions already present in this agent's catalog.
func DescribeTools(prompt string, names []string) string {
	wanted := map[string]bool{}
	for _, name := range names {
		wanted[name] = true
	}
	var lines []string
	for _, m := range catalogEntry.FindAllStringSubmatch(prompt, -1) {
		if wanted[m[1]] {
			lines = append(lines, m[0])
			delete(wanted, m[1])
		}
	}
	if len(lines) == 0 {
		return "Nenhuma ferramenta com esses nomes no catálogo deste agente."
	}
	return strings.Join(lines, "\n")
}
