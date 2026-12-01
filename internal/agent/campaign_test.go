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
	for _, fast := range []bool{false, true} {
		t.Run(fmt.Sprintf("fast_workers=%t", fast), func(t *testing.T) { testCampaignRouting(t, fast) })
	}
}

func testCampaignRouting(t *testing.T, fastWorkers bool) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model    string `json:"model"`
			Tools    []any  `json:"tools"`
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Tools) == 0 {
			t.Error("Norma local worker did not receive its bound tool registry")
		}
		allowed := map[string]bool{}
		for _, spec := range workerNormaSpecs() {
			allowed[spec.Name] = true
		}
		for _, entry := range req.Tools {
			definition := entry.(map[string]any)["function"].(map[string]any)
			if !allowed[definition["name"].(string)] {
				t.Error("worker received unbound planner tool")
			}
		}
		prompt := ""
		for _, m := range req.Messages {
			prompt += m.Content
		}
		if fastWorkers || strings.Contains(prompt, "Papel cooperativo: explorer") {
			if req.Model != "fast-fixture" || r.Header.Get("Authorization") != "Bearer fast-key" {
				t.Error("routine worker routing failed")
			}
		} else if req.Model != "mock" || r.Header.Get("Authorization") != "Bearer primary-key" {
			t.Error("deep role routing failed")
		}
		if strings.Contains(prompt, "Papel cooperativo: modeler") && (!strings.Contains(prompt, "Fonte: nó") || !strings.Contains(prompt, "Comparar saldo")) {
			t.Error("handoff evidence lost")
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
	e := NewEngine(config.Config{LLMProvider: "openai", LLMBaseURL: server.URL, LLMAPIKey: "primary-key", FastLLMModel: "fast-fixture", FastLLMAPIKey: "fast-key", FastWorkers: fastWorkers}, s)
	target, _ := filepath.Abs("../../examples/vulnerable-vault")
	sess := graph.AuditSession{ID: "squad", Name: "fixture", TargetPath: target, Status: graph.AuditRunning, LLMProvider: "openai", LLMModel: "mock", MaxTurns: 100, MaxTokenBudget: 1000000}
	if err = s.CreateAudit(sess); err != nil {
		t.Fatal(err)
	}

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
	for _, n := range snap.ExplorationNodes {
		if n.Kind != "intent" {
			continue
		}
		if evidenceString(n.Evidence, "terminal_reason") == "" {
			t.Errorf("intent lacks observed terminal reason: %s", n.ID)
		}
		steps, ok := n.Evidence["steps_used"].(float64)
		if !ok || steps < 0 || steps >= 12 {
			t.Errorf("intent reports invalid steps for a one-response fixture: %s: %v", n.ID, n.Evidence["steps_used"])
		}
	}
	if ok, why := VerifyObjectiveCompletion(snap, "", "Sem falha comprovada", "Experimentos concluídos", true); !ok {
		t.Fatal(why)
	}
}

func TestCampaignCreditNeedsBindingReviewAndIsRevocable(t *testing.T) {
	s, err := storage.Open(filepath.Join(t.TempDir(), "score.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.CreateAudit(graph.AuditSession{ID: "score", Name: "test"}); err != nil {
		t.Fatal(err)
	}
	e := NewEngine(config.Load(), s)
	run := graph.ExplorationNode{ID: "run", AuditID: "score", Kind: "invariant_run", Evidence: map[string]any{"compiled": true, "passed": true, "solidity_code": "contract TestVault { function testCheck() public { Vault v = new Vault(); assertEq(v.balance(), 0); } }"}}
	if err = s.UpsertExplorationNode(run); err != nil {
		t.Fatal(err)
	}
	finding := graph.ExplorationNode{ID: "f", AuditID: "score", Kind: "finding", Status: "confirmed", Evidence: map[string]any{"judge_approved": true, "judge_available": true, "poc_run_id": "run", "file": "Vault.sol", "proof_status": "VERIFIED-POC"}}
	if err = s.UpsertExplorationNode(finding); err != nil {
		t.Fatal(err)
	}
	view, _ := e.Campaign("score")
	if view.TeamPoints != 10 {
		t.Fatalf("expected reviewed credit: %+v", view)
	}
	finding.Evidence["judge_available"] = false
	if err = s.UpsertExplorationNode(finding); err != nil {
		t.Fatal(err)
	}
	view, _ = e.Campaign("score")
	if view.Validated != 0 || view.TeamPoints != 0 {
		t.Fatal("unavailable judge retained validation credit")
	}
	finding.Evidence["judge_available"] = true
	if err = s.UpsertExplorationNode(finding); err != nil {
		t.Fatal(err)
	}
	dup := finding
	dup.ID = "dup"
	if err = s.UpsertExplorationNode(dup); err != nil {
		t.Fatal(err)
	}
	view, _ = e.Campaign("score")
	if view.TeamPoints != 10 {
		t.Fatal("same execution rewarded twice")
	}
	run.Evidence["passed"] = false
	_ = s.UpsertExplorationNode(run)
	view, _ = e.Campaign("score")
	if view.TeamPoints != 0 {
		t.Fatal("invalidated evidence retained credit")
	}
	finding.Status = "refuted_by_judge"
	finding.Evidence["judge_approved"] = false
	_ = s.UpsertExplorationNode(finding)
	view, _ = e.Campaign("score")
	if view.TeamPoints != 3 || view.Validated != 0 {
		t.Fatal("review revocation not reflected")
	}
}
