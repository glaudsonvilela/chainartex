package api

import (
	"encoding/json"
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

func TestDeleteAuditHTTP(t *testing.T) {
	s, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.CreateAudit(graph.AuditSession{ID: "old", Status: graph.AuditRunning}); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{}
	h := NewServer(cfg, s, agent.NewEngine(cfg, s)).Handler()
	call := func(method, url string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, url, nil))
		return w
	}
	preflight := call(http.MethodOptions, "/api/audits/old")
	if !strings.Contains(preflight.Header().Get("Access-Control-Allow-Methods"), "DELETE") {
		t.Fatal("missing DELETE CORS method")
	}
	var list struct {
		Audits []struct {
			CanDelete bool `json:"can_delete"`
		} `json:"audits"`
	}
	if err := json.Unmarshal(call(http.MethodGet, "/api/audits").Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Audits) != 1 || !list.Audits[0].CanDelete {
		t.Fatalf("old mission not deletable: %+v", list)
	}
	if w := call(http.MethodDelete, "/api/audits/old"); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	if w := call(http.MethodGet, "/api/audits/old"); w.Code != http.StatusNotFound {
		t.Fatalf("get after delete: %d", w.Code)
	}
	if w := call(http.MethodDelete, "/api/audits/old"); w.Code != http.StatusNotFound {
		t.Fatalf("repeat delete: %d", w.Code)
	}
}
