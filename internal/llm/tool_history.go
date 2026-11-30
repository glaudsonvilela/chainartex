package llm

import (
	"encoding/json"
	"fmt"
)

// Provider serialization lives here so compaction and orchestration share one
// lossless internal representation instead of encoding tool results as user text.
func openAIMessages(messages []Message) []map[string]any {
	out := make([]map[string]any, 0, len(messages))
	for _, m := range messages {
		row := map[string]any{"role": m.Role, "content": m.Content}
		if m.Content == "" && len(m.ToolCalls) == 0 {
			row["content"] = "(sem conteúdo)"
		}
		if len(m.ToolCalls) > 0 {
			calls := make([]map[string]any, 0, len(m.ToolCalls))
			for _, c := range m.ToolCalls {
				args := c.RawArgs
				if args == "" {
					b, _ := json.Marshal(c.Arguments)
					args = string(b)
				}
				calls = append(calls, map[string]any{"id": c.ID, "type": "function", "function": map[string]any{"name": c.Name, "arguments": args}})
			}
			row["tool_calls"] = calls
		}
		if m.Role == "tool" {
			row["tool_call_id"] = m.ToolCallID
		}
		out = append(out, row)
	}
	return out
}

func anthropicMessages(messages []Message) []map[string]any {
	var out []map[string]any
	for _, m := range messages {
		if m.Role == "system" {
			continue
		}
		role := m.Role
		blocks := []map[string]any{}
		if role == "tool" {
			role = "user"
			blocks = append(blocks, map[string]any{"type": "tool_result", "tool_use_id": m.ToolCallID, "content": m.Content, "is_error": m.IsError})
		} else {
			if m.Content != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
			}
			for _, c := range m.ToolCalls {
				blocks = append(blocks, map[string]any{"type": "tool_use", "id": c.ID, "name": c.Name, "input": c.Arguments})
			}
			if len(blocks) == 0 {
				blocks = append(blocks, map[string]any{"type": "text", "text": "(sem conteúdo)"})
			}
		}
		if len(out) > 0 && out[len(out)-1]["role"] == role {
			last := out[len(out)-1]
			last["content"] = append(last["content"].([]map[string]any), blocks...)
		} else {
			out = append(out, map[string]any{"role": role, "content": blocks})
		}
	}
	return out
}

// ValidateToolHistory rejects incomplete/duplicate pairs before contacting a
// provider. Interrupted calls must be settled explicitly, never replayed here.
func ValidateToolHistory(messages []Message) error {
	pending := map[string]bool{}
	seen := map[string]bool{}
	for _, m := range messages {
		if m.Role == "tool" {
			if !pending[m.ToolCallID] {
				return fmt.Errorf("unmatched tool result %q", m.ToolCallID)
			}
			delete(pending, m.ToolCallID)
			continue
		}
		if len(pending) > 0 {
			return fmt.Errorf("missing tool results before %s message", m.Role)
		}
		for _, c := range m.ToolCalls {
			if c.ID == "" || seen[c.ID] {
				return fmt.Errorf("missing or duplicate tool call ID %q", c.ID)
			}
			seen[c.ID] = true
			pending[c.ID] = true
		}
	}
	if len(pending) > 0 {
		return fmt.Errorf("unfinished tool batch")
	}
	return nil
}

// AtomicHistoryBoundary prevents summaries from separating calls and results.
func AtomicHistoryBoundary(messages []Message, end int) int {
	for end > 0 && end < len(messages) && messages[end].Role == "tool" {
		end--
	}
	return end
}
