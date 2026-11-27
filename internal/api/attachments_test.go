package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"chainartex/internal/agent"
	"chainartex/internal/config"
	"chainartex/internal/graph"
	"chainartex/internal/llm"
	"chainartex/internal/storage"
)

func TestMarkdownUploadReachesPlannerAndFollowUp(t *testing.T) {
	seen := make(chan string, 4)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []llm.Message `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		seen <- req.Messages[len(req.Messages)-1].Content
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"thought":"fixture","action":"finish","args":{"summary":"Fixture analyzed","objective_met":true,"evidence":"Synthetic document was read."}}`}}}, "usage": map[string]int{"total_tokens": 10}})
	}))
	defer model.Close()
	store, err := storage.Open(filepath.Join(t.TempDir(), "fixture.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cfg := config.Config{WorkspaceDir: t.TempDir(), LLMProvider: "openai", LLMAPIKey: "fixture", LLMBaseURL: model.URL, LLMModel: "fixture", MaxTurns: 10, MaxTokenBudget: 100000}
	e := agent.NewEngine(cfg, store)
	h := NewServer(cfg, store, e).Handler()
	post := func(url string, body any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", url, bytes.NewReader(b)))
		return w
	}
	w := post("/api/chat/start", map[string]any{"message": "", "attachments": []agent.MarkdownAttachment{{Name: "NAVI.md", Content: "# Referência sintética\nhttps://example.org\n/root/not-a-target\n0x1234567890123456789012345678901234567890"}}})
	if w.Code != 201 {
		t.Fatal(w.Code, w.Body.String())
	}
	var sess graph.AuditSession
	json.Unmarshal(w.Body.Bytes(), &sess)
	if sess.TargetPath != "research:" || !sess.HuntMode {
		t.Fatalf("attachment hijacked target or disabled hunt: %+v", sess)
	}
	wait := func() {
		t.Helper()
		until := time.Now().Add(3 * time.Second)
		for e.IsAuditActive(sess.ID) && time.Now().Before(until) {
			time.Sleep(10 * time.Millisecond)
		}
		if e.IsAuditActive(sess.ID) {
			t.Fatal("fixture did not finish")
		}
	}
	wait()
	select {
	case text := <-seen:
		if !strings.Contains(text, "NAVI.md") || !strings.Contains(text, "https://example.org") {
			t.Fatal("attachment not delivered")
		}
	default:
		t.Fatal("model not called")
	}
	w = post("/api/audits/"+sess.ID+"/chat", map[string]any{"message": "Confira o complemento", "attachments": []agent.MarkdownAttachment{{Name: "extra.md", Content: "# Evidência EXTRA_UPLOAD_FIXTURE"}}})
	if w.Code != 202 {
		t.Fatal(w.Code, w.Body.String())
	}
	wait()
	select {
	case text := <-seen:
		if !strings.Contains(text, "EXTRA_UPLOAD_FIXTURE") {
			t.Fatal("follow-up lost")
		}
	default:
		t.Fatal("follow-up did not reach model")
	}
	saved, err := store.GetAuditSnapshot(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	var users []graph.ChatMessage
	for _, m := range saved.Messages {
		if m.Role == "user" {
			users = append(users, m)
		}
	}
	if len(users) != 2 || !strings.Contains(users[1].Content, "EXTRA_UPLOAD_FIXTURE") || saved.Session.Objective != sess.Objective {
		t.Fatal("follow-up must be saved as a separate message, without replaying or changing the initial request")
	}
}

func TestUploadRejectsInvalidBodiesAndExternalOrigins(t *testing.T) {
	h := NewServer(config.Config{}, nil, nil).Handler()
	cases := []struct {
		body   string
		status int
	}{
		{`{"attachments":[{"name":"x.sol","content":"text"}]}`, 400},
		{`{"message":"a"} {"message":"b"}`, 400},
		{`{"message":"` + strings.Repeat("x", 2*1024*1024) + `"}`, 413},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/audits/test/chat", strings.NewReader(tc.body))
		h.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	for _, origin := range []string{"https://external.example", "null", "http://localhost.evil.example"} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/chat/start", strings.NewReader(`{}`))
		req.Header.Set("Origin", origin)
		h.ServeHTTP(w, req)
		if w.Code != 403 {
			t.Fatal("accepted external origin", origin)
		}
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest("OPTIONS", "/api/chat/start", nil)
	req.Header.Set("Origin", "http://127.0.0.1:3000")
	h.ServeHTTP(w, req)
	if w.Code != 204 || w.Header().Get("Access-Control-Allow-Origin") != "http://127.0.0.1:3000" {
		t.Fatal("local frontend rejected")
	}
}
