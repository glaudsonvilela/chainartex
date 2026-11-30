package agent

import (
	"chainartex/internal/llm"
	"encoding/json"
	"github.com/google/uuid"
)

func normalizeCallIDs(response *llm.Response) {
	for i := range response.ToolCalls {
		if response.ToolCalls[i].ID == "" {
			response.ToolCalls[i].ID = "local_" + uuid.NewString()
		}
	}
}

// legacyNativeBatch preserves every invocation. Legacy string-only handlers do
// not expose reliable execution status: never infer success from their prose.
func legacyNativeBatch(response llm.Response, observations map[string][]string, workDir string) []llm.Message {
	messages := []llm.Message{{Role: "assistant", Content: response.Content, ToolCalls: response.ToolCalls}}
	for _, call := range response.ToolCalls {
		outputs, ok := observations[call.ID]
		status := "indeterminate"
		if !ok {
			status = "not_executed"
			outputs = []string{"Execution interrupted before a result was recorded; do not assume success or automatically repeat side effects."}
		}
		b, _ := json.Marshal(map[string]any{"status": status, "observations": outputs})
		messages = append(messages, llm.Message{Role: "tool", ToolCallID: call.ID, IsError: !ok, Content: observationForHistory(workDir, string(b))})
	}
	return messages
}
