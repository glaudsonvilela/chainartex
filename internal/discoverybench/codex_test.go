package discoverybench

import (
	"chainartex/internal/llm"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeCodex(t *testing.T, event string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "codex")
	script := `#!/bin/sh
while [ "$#" -gt 0 ]; do
 if [ "$1" = "--output-last-message" ]; then shift; answer="$1"; fi
 shift
done
cat >/dev/null
printf '%s' '{"thought":"","action":"finish","args":{"decision":"no_finding"}}' > "$answer"
printf '%s\n' '` + event + `'
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return path
}
func TestCodexAdapterUsageAndNoTools(t *testing.T) {
	c := Codex{Binary: fakeCodex(t, `{"type":"turn.completed","usage":{"input_tokens":20,"cached_input_tokens":5,"output_tokens":7}}`), Model: "fixture", Effort: "medium"}
	response, err := c.Infer(context.Background(), []llm.Message{{Role: "system", Content: "local"}})
	if err != nil || response.TokensUsed != 27 || len(c.Records) != 1 || c.Records[0].CachedTokens != 5 || c.IncompleteUsage {
		t.Fatal(response, err, c)
	}
	c = Codex{Binary: fakeCodex(t, `{"type":"item.completed","item":{"type":"command_execution"}}`), Model: "fixture", Effort: "medium"}
	if _, err := c.Infer(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "unexpected") || !c.IncompleteUsage {
		t.Fatal("native tool event accepted", err)
	}
}
