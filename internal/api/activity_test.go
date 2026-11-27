package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"chainartex/internal/agent"
	"chainartex/internal/config"
	"chainartex/internal/graph"
	"chainartex/internal/storage"
)

func TestActivityEndpointDoesNotExposeTranscript(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.CreateAudit(graph.AuditSession{ID: "fixture", Objective: "PRIVATE_OBJECTIVE", Status: graph.AuditRunning})
	store.AppendChatMessage(graph.ChatMessage{AuditID: "fixture", Role: "user", Content: "PRIVATE_CHAT"})
	h := NewServer(config.Config{}, store, agent.NewEngine(config.Config{}, store)).Handler()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/audits/fixture/activity", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"requests":[]`) || strings.Contains(w.Body.String(), "PRIVATE_") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unsafe/invalid activity response: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/audits/missing/activity", nil))
	if w.Code != 404 {
		t.Fatal("missing audit accepted")
	}
}
