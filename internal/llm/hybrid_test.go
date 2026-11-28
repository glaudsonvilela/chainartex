package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHybridNvidiaPayloads(t *testing.T) {
	for _, model := range []string{"nvidia/nemotron-3.5-lightning-30b-a3b", "moonshotai/kimi-k3.1-pro"} {
		t.Run(model, func(t *testing.T) {
			var payload map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer fixture-key" {
					t.Error("wrong credential")
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Error(err)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintln(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}")
				fmt.Fprintln(w, "data: [DONE]")
			}))
			defer server.Close()
			c := NewClient("nvidia", server.URL, "fixture-key", model)
			c.ReasoningEffort = "max"
			c.ReasoningBudget = 16384
			if _, err := c.Chat(context.Background(), "fixture", "hello"); err != nil {
				t.Fatal(err)
			}
			if model == "moonshotai/kimi-k3.1-pro" {
				if payload["reasoning_effort"] != "max" || payload["reasoning_budget"] != nil {
					t.Fatal("Kimi parameters changed")
				}
			} else {
				kwargs, ok := payload["chat_template_kwargs"].(map[string]any)
				if !ok || kwargs["enable_thinking"] != true || payload["reasoning_budget"] != float64(16384) || payload["reasoning_effort"] != nil || payload["max_tokens"].(float64) <= 16384 {
					t.Fatal("Nemotron thinking configuration invalid")
				}
			}
		})
	}
}
