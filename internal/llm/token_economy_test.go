package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

type economyRequest struct {
	Model     string    `json:"model"`
	MaxTokens int       `json:"max_tokens"`
	Messages  []Message `json:"messages"`
}

func longHistory() []Message {
	h := []Message{{Role: "system", Content: "Preserve the JSON action contract."}, {Role: "user", Content: "OBJECTIVE: audit only /fixtures/vault"}}
	for i := 0; i < 40; i++ {
		h = append(h, Message{Role: "assistant", Content: fmt.Sprintf(`{"action":"test_hypothesis_foundry","args":{"id":%d}}`, i)}, Message{Role: "user", Content: "OBSERVATION:\n" + strings.Repeat("Evidence compiler result. ", 480)})
		if i == 10 {
			h = append(h, Message{Role: "user", Content: "[DIRETRIZ AO VIVO DO OPERADOR — PRIORIDADE MÁXIMA]: preserve exact scope"})
		}
	}
	return h
}

func TestConversationSummaryReuseAndAccounting(t *testing.T) {
	var calls []economyRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req economyRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		calls = append(calls, req)
		w.Header().Set("Content-Type", "application/json")
		if req.MaxTokens == SummaryMaxTokens {
			if req.Model != "moonshotai/kimi-k3.1-pro" {
				t.Error("summary changed model")
			}
			w.Write([]byte(`{"choices":[{"message":{"content":"Scope /fixtures/vault. Confirmed result retained; next step verify."}}],"usage":{"total_tokens":300}}`))
		} else {
			w.Write([]byte(`{"choices":[{"message":{"content":"OK"}}],"usage":{"total_tokens":40}}`))
		}
	}))
	defer server.Close()
	client := NewClient("openai", server.URL, "test", "moonshotai/kimi-k3.1-pro").WithConversation()
	history := longHistory()
	original := append([]Message(nil), history...)
	resp, err := client.ChatHistory(context.Background(), history)
	if err != nil || resp.TokensUsed != 340 {
		t.Fatalf("response=%+v err=%v", resp, err)
	}
	if len(calls) != 2 {
		t.Fatalf("calls=%d", len(calls))
	}
	view := calls[1].Messages
	if view[0].Content != withSherlockSystemPrompt(history)[0].Content || !reflect.DeepEqual(view[1], history[1]) {
		t.Fatal("lost system or objective")
	}
	if !reflect.DeepEqual(view[len(view)-8:], history[len(history)-8:]) {
		t.Fatal("recent tail changed")
	}
	if !strings.Contains(fmt.Sprint(view), "[DIRETRIZ AO VIVO DO OPERADOR") {
		t.Fatal("operator directive lost")
	}
	if !reflect.DeepEqual(history, original) {
		t.Fatal("original history changed")
	}
	if estimateTokens(view) >= estimateTokens(history)/2 {
		t.Fatal("context did not shrink")
	}
	history = append(history, Message{Role: "assistant", Content: "OK"}, Message{Role: "user", Content: "continue"})
	resp, err = client.ChatHistory(context.Background(), history)
	if err != nil || resp.TokensUsed != 40 || len(calls) != 3 {
		t.Fatalf("summary repeated or charged twice: calls=%d resp=%+v err=%v", len(calls), resp, err)
	}
	t.Logf("synthetic history: estimated %d -> %d tokens (first summary costs 300 mock tokens; reused next turn)", estimateTokens(original), estimateTokens(view))
	// Reusing this client on a branch must not apply the old digest.
	history[1].Content = "NEW OBJECTIVE"
	if _, err = client.ChatHistory(context.Background(), history); err != nil || len(calls) != 5 {
		t.Fatal("branch digest not reset", err, len(calls))
	}
}

func TestCompactionRetainsLatestOperatorRequestVerbatim(t *testing.T) {
	history := []Message{
		{Role: "system", Content: "System"},
		{Role: "user", Content: "Environment"},
		{Role: "user", Content: "Initial request", Operator: true},
		{Role: "assistant", Content: "Previous result"},
		{Role: "user", Content: "LATEST_OPERATOR_REQUEST", Operator: true},
		{Role: "assistant", Content: "Pending action"},
		{Role: "user", Content: "OBSERVATION: fixture"},
	}
	state := conversationState{end: 5, summary: "Short summary without the latest instruction"}
	view := state.view(history)
	count := 0
	for _, m := range view {
		if m.Content == "LATEST_OPERATOR_REQUEST" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("latest operator request retained %d times", count)
	}
	history = append(history, Message{Role: "user", Content: "NEWER_REQUEST", Operator: true})
	view = state.view(history)
	for _, m := range view {
		if m.Content == "LATEST_OPERATOR_REQUEST" {
			t.Fatal("obsolete instruction reinserted ahead of newer request")
		}
	}
	if view[len(view)-1].Content != "NEWER_REQUEST" {
		t.Fatal("latest request lost")
	}
	wire, err := json.Marshal(Message{Role: "user", Content: "Fixture", Operator: true})
	if err != nil || strings.Contains(string(wire), "Operator") || strings.Contains(string(wire), "operator") {
		t.Fatal("internal marker leaked into provider request")
	}
}

func TestSummaryFailureRetainsHistoryAndDoesNotRepeat(t *testing.T) {
	summaryCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req economyRequest
		json.NewDecoder(r.Body).Decode(&req)
		if req.MaxTokens == SummaryMaxTokens {
			summaryCalls++
			http.Error(w, "summary unavailable", 400)
			return
		}
		if len(req.Messages) != len(longHistory()) {
			t.Error("failure lost history")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"choices":[{"message":{"content":"OK"}}],"usage":{"total_tokens":40}}`))
	}))
	defer server.Close()
	client := NewClient("openai", server.URL, "test", "kimi").WithConversation()
	for i := 0; i < 2; i++ {
		if _, err := client.ChatHistory(context.Background(), longHistory()); err != nil {
			t.Fatal(err)
		}
	}
	if summaryCalls != 1 {
		t.Fatalf("repeated failed summary %d", summaryCalls)
	}
}

func TestReactiveCompactionAndShortHistory(t *testing.T) {
	history := longHistory()[:25] // Below proactive threshold.
	var calls []economyRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req economyRequest
		json.NewDecoder(r.Body).Decode(&req)
		calls = append(calls, req)
		if len(calls) == 1 {
			http.Error(w, "context_length exceeded", 413)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"choices":[{"message":{"content":"Concise summary"}}],"usage":{"total_tokens":10}}`))
	}))
	defer server.Close()
	client := NewClient("openai", server.URL, "test", "kimi").WithConversation()
	resp, err := client.ChatHistory(context.Background(), history)
	if err != nil || resp.TokensUsed != 20 || len(calls) != 3 || calls[1].MaxTokens != SummaryMaxTokens {
		t.Fatalf("reactive: calls=%d resp=%+v err=%v", len(calls), resp, err)
	}
	if len(calls[2].Messages) >= len(history) {
		t.Fatal("reactive retry was not compacted")
	}
}

func TestSummaryChargedWhenMainRequestFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req economyRequest
		json.NewDecoder(r.Body).Decode(&req)
		if req.MaxTokens != SummaryMaxTokens {
			http.Error(w, "main failure", 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"choices":[{"message":{"content":"Summary."}}],"usage":{"total_tokens":123}}`))
	}))
	defer server.Close()
	client := NewClient("openai", server.URL, "test", "kimi").WithConversation()
	resp, err := client.ChatHistory(context.Background(), longHistory())
	if err == nil || resp.TokensUsed != 123 {
		t.Fatalf("auxiliary usage lost: %+v %v", resp, err)
	}
	resp, err = client.ChatHistory(context.Background(), longHistory())
	if err == nil || resp.TokensUsed != 0 {
		t.Fatal("auxiliary usage counted twice")
	}
}

func TestConcurrentConversationsHaveIndependentSummaries(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req economyRequest
		json.NewDecoder(r.Body).Decode(&req)
		text := "OK"
		if req.MaxTokens == SummaryMaxTokens {
			text = req.Messages[1].Content
		} else if len(req.Messages) > 2 && strings.Contains(req.Messages[2].Content, "RESUMO") && !strings.Contains(req.Messages[2].Content, req.Messages[1].Content) {
			t.Error("cross-conversation summary")
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": text}}}, "usage": map[string]int{"total_tokens": 10}})
	}))
	defer server.Close()
	base := NewClient("openai", server.URL, "test", "kimi")
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			h := longHistory()
			h[1].Content = fmt.Sprintf("mission-%d", i)
			c := base.WithConversation()
			for j := 0; j < 2; j++ {
				if _, err := c.ChatHistory(context.Background(), h); err != nil {
					t.Error(err)
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestMicroCompactionKeepsEvidenceAndRecentReads(t *testing.T) {
	var h []Message
	for i := 0; i < 8; i++ {
		h = append(h, Message{Role: "assistant", Content: `{"action":"read_code"}`}, Message{Role: "user", Content: "OBSERVATION:\n" + strings.Repeat("code", 500)})
	}
	h = append(h, Message{Role: "assistant", Content: `{"action":"test_hypothesis_foundry"}`}, Message{Role: "user", Content: "OBSERVATION:\n" + strings.Repeat("test evidence", 500)})
	out := microCompactReads(h)
	if len(out[1].Content) >= len(h[1].Content) {
		t.Fatal("old reads retained")
	}
	if !reflect.DeepEqual(out[6:], h[6:]) {
		t.Fatal("recent reads or evidence changed")
	}
}

func TestObservationUnicodeHeadTail(t *testing.T) {
	original := "START " + strings.Repeat("ação 🔍\n", 4000) + " END"
	out := FormatToolObservation(original, ".chainartex/tool-output/example.txt")
	if !utf8.ValidString(out) || utf8.RuneCountInString(out) != MaxToolOutputChars || !strings.Contains(out, "START") || !strings.Contains(out, "END") || !strings.Contains(out, "example.txt") {
		t.Fatalf("invalid bounded output: chars=%d", utf8.RuneCountInString(out))
	}
}
