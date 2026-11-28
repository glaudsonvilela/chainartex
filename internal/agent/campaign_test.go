package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"chainartex/internal/config"
	"chainartex/internal/graph"
	"chainartex/internal/storage"
)

func TestCampaignSquadPreservesAllQuestsAndHandsOff(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		prompt := ""
		for _, m := range req.Messages {
			prompt += m.Content
		}
		out := `{"action":"discard_hypothesis","args":{"reason":"Fixture: proteção de acesso observada no contrato; hipótese descartada, não prova de segurança universal."}}`
		if strings.Contains(prompt, "Papel cooperativo: explorer") || strings.Contains(prompt, "Papel cooperativo: modeler") {
			out = `{"action":"emit_hint","args":{"title":"Testar fronteira","description":"Comparar saldo após depósito e saque com valor de 1 wei."}}`
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": out}}}, "usage": map[string]any{"total_tokens": 10}})
	}))
	defer server.Close()
	s, err := storage.Open(filepath.Join(t.TempDir(), "campaign.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	e := NewEngine(config.Load(), s)
	target, _ := filepath.Abs("../../examples/vulnerable-vault")
	sess := graph.AuditSession{ID: "squad", Name: "fixture", TargetPath: target, Status: graph.AuditRunning, LLMProvider: "openai", LLMModel: "mock", MaxTurns: 100, MaxTokenBudget: 1000000}
	if err = s.CreateAudit(sess); err != nil {
		t.Fatal(err)
	}
	e.sessionKeys[sess.ID] = sessionLLMOverride{APIKey: "fixture", BaseURL: server.URL}
	raw := []any{}
	for i := 0; i < 7; i++ {
		raw = append(raw, map[string]any{"title": fmt.Sprintf("Quest %d", i), "focus": fmt.Sprintf("Experiment %d", i)})
	}
	raw = append(raw, map[string]any{"title": "Mapear fronteira", "focus": "Descobrir fronteira contábil", "role": "explorer"})
	obs, _, _ := e.toolSpawnWorkerSquad(context.Background(), &sess, "goal", target, map[string]any{"intents": raw}, e.clientForSession(sess), NewExecutionGuard(100, 1000000))
	qs, err := s.ListQuests(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(qs) != 10 {
		t.Fatalf("expected 8 original and 2 handoffs, got %d: %s", len(qs), obs)
	}
	for _, q := range qs {
		if q.Status != "refuted" && q.Status != "handed_off" {
			t.Errorf("quest abandoned: %+v", q)
		}
	}
	view, err := e.Campaign(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.TeamPoints != 0 || view.Validated != 0 {
		t.Fatalf("unreviewed claims earned credit: %+v", view)
	}
	snap, _ := s.GetAuditSnapshot(sess.ID)
	if ok, why := VerifyObjectiveCompletion(snap, "", "Sem falha comprovada", "Experimentos concluídos", true); !ok {
		t.Fatal(why)
	}
}
