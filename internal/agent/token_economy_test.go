package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"chainartex/internal/llm"
)

func TestPlannerToolProjectionAndDiscovery(t *testing.T) {
	var received [][]llm.Message
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []llm.Message `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		received = append(received, request.Messages)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"choices":[{"message":{"content":"OK"}}],"usage":{"total_tokens":5}}`))
	}))
	defer server.Close()
	client := llm.NewClient("openai", server.URL, "test", "kimi").WithConversation()
	for _, query := range []string{"investigate_tx tx_hash ethereum", "run_stateful_fuzzer invariant solidity_code"} {
		history := []llm.Message{{Role: "system", Content: autonomousSystemPrompt}, {Role: "user", Content: query}}
		if _, err := client.ChatHistory(context.Background(), history); err != nil {
			t.Fatal(err)
		}
		if history[0].Content != autonomousSystemPrompt {
			t.Fatal("catalog changed in source history")
		}
	}
	schema := regexp.MustCompile(`(?m)^\d+\. "([a-z_]+)":`)
	for _, h := range received {
		prompt := h[0].Content
		found := schema.FindAllStringSubmatch(prompt, -1)
		if len(found) != 19 {
			t.Fatalf("projected tool count=%d", len(found))
		}
		for _, name := range []string{"read_code", "read_function", "list_files", "search_symbol", "confirm_finding", "discard_hypothesis", "finish"} {
			if !strings.Contains(prompt, `"`+name+`": {`) {
				t.Error("missing core", name)
			}
		}
		if !strings.Contains(prompt, `"describe_tools":`) {
			t.Error("catalog is not discoverable")
		}
		if len(prompt) >= len(autonomousSystemPrompt)+1534+2 {
			t.Fatal("projection did not reduce the prompt including English preamble")
		}
	}
	if !strings.Contains(received[0][0].Content, `"investigate_tx": {`) || !strings.Contains(received[1][0].Content, `"run_stateful_fuzzer": {`) {
		t.Fatal("explicit intent omitted")
	}
	prefix := func(s string) string { return strings.Split(s, "=== FERRAMENTAS AUTÔNOMAS ===")[0] }
	if prefix(received[0][0].Content) != prefix(received[1][0].Content) {
		t.Fatal("dynamic catalog changed stable role prefix")
	}
	t.Logf("planner prompt bytes including ARTEX English preamble: full=%d; projected=%d", len(autonomousSystemPrompt)+1534+2, len(received[0][0].Content))
	for _, entry := range schema.FindAllStringSubmatch(autonomousSystemPrompt, -1) {
		result := describePlannerTools(map[string]any{"names": []any{entry[1]}})
		if !strings.Contains(result, entry[0]) {
			t.Errorf("cannot retrieve %s", entry[1])
		}
	}
	if strings.Contains(llm.DescribeTools(autonomousSystemPrompt, []string{"unknown_tool"}), `"unknown_tool":`) {
		t.Fatal("invented capability")
	}
}

func TestObservationArchiveCanBeRead(t *testing.T) {
	dir := t.TempDir()
	original := "BEGIN\n" + strings.Repeat("evidência 🔍\n", 4000) + "END"
	msg := observationForHistory(dir, original)
	if utf8.RuneCountInString(msg) > llm.MaxToolOutputChars {
		t.Fatal("output too large")
	}
	paths, err := filepath.Glob(filepath.Join(dir, ".chainartex", "tool-output", "*.txt"))
	if err != nil || len(paths) != 1 {
		t.Fatal("missing archive", err, paths)
	}
	data, err := os.ReadFile(paths[0])
	if err != nil || string(data) != original {
		t.Fatal("evidence lost", err)
	}
	rel, _ := filepath.Rel(dir, paths[0])
	engine := &Engine{}
	if !strings.Contains(engine.toolReadCode(dir, rel, 1, 3), "BEGIN") {
		t.Fatal("archive unavailable via read_code")
	}
	info, _ := os.Stat(paths[0])
	if info.Mode().Perm() != 0600 {
		t.Fatal("archive mode")
	}
}

func TestObservationRefusesSymlinkArchive(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, ".chainartex")); err != nil {
		t.Fatal(err)
	}
	original := strings.Repeat("evidence ", 2000)
	if got := observationForHistory(dir, original); got != "OBSERVATION:\n"+original {
		t.Fatal("could not archive but lost output")
	}
	entries, _ := os.ReadDir(outside)
	if len(entries) > 0 {
		t.Fatal("wrote outside repository")
	}
}

func TestWorkerCatalogRemainsComplete(t *testing.T) {
	// Small specialist catalogs must remain byte-for-byte intact after preamble.
	var received []llm.Message
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []llm.Message `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&request)
		received = request.Messages
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"choices":[{"message":{"content":"OK"}}],"usage":{"total_tokens":5}}`))
	}))
	defer server.Close()
	client := llm.NewClient("openai", server.URL, "test", "kimi").WithConversation()
	history := []llm.Message{{Role: "system", Content: artexWorkerSystemPrompt}, {Role: "user", Content: "inspect fixture"}}
	_, err := client.ChatHistory(context.Background(), history)
	if err != nil || !strings.HasSuffix(received[0].Content, strings.TrimSpace(artexWorkerSystemPrompt)) || !reflect.DeepEqual(received[1:], history[1:]) {
		t.Fatal("specialist request changed", err)
	}
}
