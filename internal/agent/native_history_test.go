package agent

import (
	"chainartex/internal/llm"
	"encoding/json"
	"testing"
)

func TestNativeBatchPreservesEveryCallAndUncertainty(t *testing.T) {
	r := llm.Response{ToolCalls: []llm.ToolCall{{ID: "a", Name: "read_code"}, {ID: "b", Name: "read_code"}, {ID: "c", Name: "read_code"}}}
	h := legacyNativeBatch(r, map[string][]string{"a": {"local source"}, "b": {"compiler unavailable"}}, t.TempDir())
	if err := llm.ValidateToolHistory(h); err != nil {
		t.Fatal(err)
	}
	if len(h) != 4 || !h[3].IsError {
		t.Fatal("missing interrupted call")
	}
	for i := 1; i < 3; i++ {
		var payload map[string]any
		if err := json.Unmarshal([]byte(h[i].Content[len("OBSERVATION:\n"):]), &payload); err != nil {
			t.Fatal(err)
		}
		if payload["status"] != "indeterminate" {
			t.Fatal("invented successful execution")
		}
	}
}
func TestNativeBatchRejectsOversize(t *testing.T) {
	calls := make([]llm.ToolCall, 5)
	for i := range calls {
		calls[i] = llm.ToolCall{Name: "list_files", Arguments: map[string]any{}}
	}
	if _, err := parsePlannerStepsFromResponse(llm.Response{ToolCalls: calls}); err == nil {
		t.Fatal("silently discarded calls")
	}
}
