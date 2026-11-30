package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRadarCannotLaunchAudit(t *testing.T) {
	// No engine: calling it would panic. The route must reject before orchestration.
	s := &Server{}
	w := httptest.NewRecorder()
	s.handleRadarAudit(w, httptest.NewRequest(http.MethodPost, "/api/radar/audit", nil))
	if w.Code != http.StatusGone {
		t.Fatalf("status %d", w.Code)
	}
}
