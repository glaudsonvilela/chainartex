package agent

import (
	"chainartex/internal/llm"
	"strings"
	"testing"
)

func TestNativeToolMalformedArgumentsAreNotExecuted(t *testing.T) {
	for _, raw := range []string{`{"file":`, `null`, `[]`, `{"file":{}}`, `{}`, `{"file":"Fixture.sol","start_line":1.5}`} {
		steps, err := parsePlannerStepsFromResponse(llm.Response{ToolCalls: []llm.ToolCall{{Name: "read_code", RawArgs: raw, Arguments: map[string]any{}}}})
		if err == nil || len(steps) != 0 {
			t.Fatalf("accepted %q: %+v", raw, steps)
		}
		if !strings.Contains(plannerToolRepairFeedback(err), "CHAMADA NÃO EXECUTADA") {
			t.Fatal("missing actionable feedback")
		}
	}
	steps, err := parsePlannerStepsFromResponse(llm.Response{ToolCalls: []llm.ToolCall{{Name: "read_code", RawArgs: `{"file":"Fixture.sol","start_line":1,"end_line":10}`}}})
	if err != nil || len(steps) != 1 || steps[0].Args["file"] != "Fixture.sol" {
		t.Fatalf("corrected call rejected: %v %+v", err, steps)
	}
}

func TestNativeToolBatchRejectsMalformedBeforeDispatch(t *testing.T) {
	steps, err := parsePlannerStepsFromResponse(llm.Response{ToolCalls: []llm.ToolCall{
		{Name: "list_files", RawArgs: `{}`},
		{Name: "read_code", RawArgs: `{"file":null}`},
	}})
	if err == nil || len(steps) != 0 {
		t.Fatal("partially accepted malformed batch")
	}
}
