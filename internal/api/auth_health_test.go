package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"chainartex/internal/agent"
	"chainartex/internal/config"
	"chainartex/internal/graph"
	"chainartex/internal/storage"
)

func TestAPITokenAuthAndDeepHealthAndDelta(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	cfg := config.Config{
		WorkspaceDir: t.TempDir(),
		APIToken:     "military-grade-token-123",
		LLMProvider:  "nvidia",
		LLMModel:     "moonshotai/kimi-k3.1-pro",
		SandboxMode:  "strict",
	}
	eng := agent.NewEngine(cfg, store)
	srv := NewServer(cfg, store, eng).Handler()

	// 1. /api/health must be reachable without token and report deep diagnostics
	reqHealth := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	recHealth := httptest.NewRecorder()
	srv.ServeHTTP(recHealth, reqHealth)
	if recHealth.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/health, got %d", recHealth.Code)
	}
	var healthBody map[string]any
	if err := json.Unmarshal(recHealth.Body.Bytes(), &healthBody); err != nil {
		t.Fatal(err)
	}
	if healthBody["db_ok"] != true || healthBody["auth_enabled"] != true || healthBody["sandbox_mode"] != "strict" {
		t.Fatalf("unexpected health body: %+v", healthBody)
	}

	// 2. /api/audits without token must return 401 Unauthorized
	reqUnauth := httptest.NewRequest(http.MethodGet, "/api/audits", nil)
	recUnauth := httptest.NewRecorder()
	srv.ServeHTTP(recUnauth, reqUnauth)
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", recUnauth.Code)
	}

	// 3. /api/audits with X-ChainArtex-Token must return 200 OK
	reqAuth := httptest.NewRequest(http.MethodGet, "/api/audits", nil)
	reqAuth.Header.Set("X-ChainArtex-Token", "military-grade-token-123")
	recAuth := httptest.NewRecorder()
	srv.ServeHTTP(recAuth, reqAuth)
	if recAuth.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid X-ChainArtex-Token, got %d", recAuth.Code)
	}

	// 4. Create an audit and test /api/audits/{id}/delta
	_ = store.CreateAudit(graph.AuditSession{
		ID:         "audit-delta-1",
		Name:       "Delta Test",
		TargetPath: "research:",
		Status:     graph.AuditRunning,
	})
	m1, _ := store.AppendChatMessage(graph.ChatMessage{AuditID: "audit-delta-1", Role: "user", Agent: "user", Kind: "text", Content: "Msg 1"})
	_, _ = store.AppendChatMessage(graph.ChatMessage{AuditID: "audit-delta-1", Role: "assistant", Agent: "planner", Kind: "text", Content: "Msg 2"})

	reqDelta := httptest.NewRequest(http.MethodGet, "/api/audits/audit-delta-1/delta?since_msg_id=1", nil)
	reqDelta.Header.Set("Authorization", "Bearer military-grade-token-123")
	recDelta := httptest.NewRecorder()
	srv.ServeHTTP(recDelta, reqDelta)
	if recDelta.Code != http.StatusOK {
		t.Fatalf("expected 200 on delta endpoint, got %d (m1=%d)", recDelta.Code, m1.ID)
	}
	var delta graph.AuditDelta
	if err := json.Unmarshal(recDelta.Body.Bytes(), &delta); err != nil {
		t.Fatal(err)
	}
	if len(delta.Messages) != 1 || delta.Messages[0].Content != "Msg 2" {
		t.Fatalf("expected only incremental Msg 2 in delta, got %+v", delta.Messages)
	}
}
