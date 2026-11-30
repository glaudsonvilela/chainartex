package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestSystemPromptMatchesARTEX(t *testing.T) {
	if got := SystemPromptSHA256(); got != "374631215d8ffbb2ee25aa4b2f0d051542126289c94cd3eaabb689b201435a6b" {
		t.Fatalf("English prompt differs from the verified VM copy: %s", got)
	}
}

func TestSystemPromptInOutgoingRequests(t *testing.T) {
	for _, provider := range []string{"nvidia", "openai", "anthropic"} {
		t.Run(provider, func(t *testing.T) {
			var captured struct {
				Model    string `json:"model"`
				System   string `json:"system"`
				Messages []struct {
					Role    string          `json:"role"`
					Content json.RawMessage `json:"content"`
				} `json:"messages"`
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
					t.Error(err)
				}
				w.Header().Set("Content-Type", "application/json")
				if provider == "anthropic" {
					w.Write([]byte(`{"content":[{"text":"OK"}],"usage":{"input_tokens":3,"output_tokens":1}}`))
				} else {
					w.Write([]byte(`{"choices":[{"message":{"content":"OK"}}],"usage":{"total_tokens":4}}`))
				}
			}))
			defer server.Close()
			messages := []Message{{Role: "system", Content: `Return valid JSON with a "findings" array.`}, {Role: "user", Content: "Inspect the local fixture."}}
			original := append([]Message(nil), messages...)
			client := NewClient(provider, server.URL, "test-key", "moonshotai/kimi-k3.1-pro").WithFastMode("", "low")
			resp, err := client.ChatHistory(context.Background(), messages)
			if err != nil || resp.Content != "OK" {
				t.Fatalf("response: %+v, %v", resp, err)
			}
			if !reflect.DeepEqual(messages, original) {
				t.Fatal("input history was modified")
			}
			if captured.Model != "moonshotai/kimi-k3.1-pro" {
				t.Fatalf("model: %s", captured.Model)
			}
			prompt := captured.System
			if provider != "anthropic" {
				if len(captured.Messages) != 2 || captured.Messages[0].Role != "system" {
					t.Fatalf("messages: %+v", captured.Messages)
				}
				if err := json.Unmarshal(captured.Messages[0].Content, &prompt); err != nil {
					t.Fatal(err)
				}
			}
			if prompt != strings.TrimSpace(sherlockSystemPrompt)+"\n\n"+messages[0].Content {
				t.Fatal("outgoing prompt does not preserve ARTEX and role instructions")
			}
		})
	}
}

func TestSystemPromptDoesNotAccumulateAcrossTurns(t *testing.T) {
	input := []Message{{Role: "system", Content: "Return JSON."}, {Role: "user", Content: "Hello"}}
	once := withSherlockSystemPrompt(input)
	if twice := withSherlockSystemPrompt(once); !reflect.DeepEqual(once, twice) {
		t.Fatal("system preamble duplicated")
	}
	withoutSystem := withSherlockSystemPrompt([]Message{{Role: "user", Content: "Hello"}})
	if len(withoutSystem) != 2 || withoutSystem[0].Content != strings.TrimSpace(sherlockSystemPrompt) {
		t.Fatal("missing default system prompt")
	}
}
