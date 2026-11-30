package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func pairedHistory() []Message {
	return []Message{
		{Role: "user", Content: "local fixture"},
		{Role: "assistant", ToolCalls: []ToolCall{{ID: "one", Name: "read_code", Arguments: map[string]any{"file": "A.sol"}}, {ID: "two", Name: "read_code", Arguments: map[string]any{"file": "B.sol"}}}},
		{Role: "tool", ToolCallID: "one", Content: "first"},
		{Role: "tool", ToolCallID: "two", Content: "failed", IsError: true},
	}
}
func TestNativeHistoryWireFormats(t *testing.T) {
	for _, provider := range []string{"openai", "anthropic"} {
		t.Run(provider, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req map[string]any
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
				}
				msgs := req["messages"].([]any)
				if provider == "openai" {
					last := msgs[len(msgs)-1].(map[string]any)
					if last["role"] != "tool" || last["tool_call_id"] != "two" {
						t.Errorf("lost result: %v", last)
					}
					calls := msgs[len(msgs)-3].(map[string]any)["tool_calls"].([]any)
					if len(calls) != 2 {
						t.Fatal("lost batch")
					}
					fn := calls[0].(map[string]any)["function"].(map[string]any)
					if fn["name"] != "read_code" || fn["arguments"] != "{\"file\":\"A.sol\"}" {
						t.Errorf("bad call: %v", fn)
					}
					w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
				} else {
					blocks := msgs[len(msgs)-1].(map[string]any)["content"].([]any)
					if len(blocks) != 2 || blocks[1].(map[string]any)["tool_use_id"] != "two" || blocks[1].(map[string]any)["is_error"] != true {
						t.Errorf("lost result: %v", blocks)
					}
					w.Write([]byte(`{"content":[{"type":"text","text":"ok"}]}`))
				}
			}))
			defer server.Close()
			c := NewClient(provider, server.URL, "test", "fixture")
			if _, err := c.ChatHistory(context.Background(), pairedHistory()); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestNativeHistoryRejectsOrphansAndDuplicates(t *testing.T) {
	h := pairedHistory()
	for _, bad := range [][]Message{h[:3], append(h, h[3]), {h[2]}, {h[0], h[1], {Role: "user", Content: "interleaved"}, h[2], h[3]}} {
		if ValidateToolHistory(bad) == nil {
			t.Fatal("accepted incomplete or duplicated history")
		}
	}
	if err := ValidateToolHistory(h); err != nil {
		t.Fatal(err)
	}
	for _, end := range []int{2, 3} {
		if got := AtomicHistoryBoundary(h, end); got != 1 {
			t.Fatalf("boundary %d = %d", end, got)
		}
	}
}
