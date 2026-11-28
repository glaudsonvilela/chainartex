package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOutputLimitSentWithoutMutatingPrimary(t *testing.T) {
	limits := []int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			MaxTokens int `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		limits = append(limits, body.MaxTokens)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer server.Close()
	primary := NewClient("openai", server.URL, "fixture", "fixture")
	fast := primary.WithOutputLimit(4096)
	for _, c := range []*Client{fast, primary, primary.WithOutputLimit(-1)} {
		if _, err := c.ChatHistory(context.Background(), []Message{{Role: "user", Content: "fixture"}}); err != nil {
			t.Fatal(err)
		}
	}
	if len(limits) != 3 || limits[0] != 4096 || limits[1] != 8192 || limits[2] != 8192 {
		t.Fatal("incorrect output caps", limits)
	}
}
