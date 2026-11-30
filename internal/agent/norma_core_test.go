package agent

import (
	"chainartex/internal/config"
	"chainartex/internal/graph"
	"chainartex/internal/llm"
	"chainartex/internal/storage"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormaPlannerNativeBatchAndValidatedFinish(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "Fixture.sol"), []byte("pragma solidity ^0.8.23; contract Fixture {}"), 0600)
	calls := 0
	paired := false
	typedRead := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				ID      string `json:"tool_call_id"`
				Content string `json:"content"`
			} `json:"messages"`
			Tools []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		for _, tool := range req.Tools {
			switch tool.Function.Name {
			case "search_web", "test_on_anvil_fork", "inspect_onchain_contract", "run_terminal":
				t.Fatal("external capability leaked into local core")
			}
		}
		if calls == 1 {
			w.Write([]byte(`{"choices":[{"message":{"tool_calls":[{"id":"invalid","type":"function","function":{"name":"read_code","arguments":"{\"file\":true}"}},{"id":"valid","type":"function","function":{"name":"read_code","arguments":"{\"file\":\"Fixture.sol\"}"}}]}}],"usage":{"total_tokens":10}}`))
			return
		}
		ids := map[string]bool{}
		for _, m := range req.Messages {
			if m.Role == "tool" {
				ids[m.ID] = true
				if m.ID == "valid" {
					typedRead = strings.Contains(m.Content, `"execution_status":"succeeded"`) && strings.Contains(m.Content, `"code":"source_read"`)
				}
			}
		}
		paired = ids["invalid"] && ids["valid"]
		w.Write([]byte(`{"choices":[{"message":{"tool_calls":[{"id":"finish","type":"function","function":{"name":"finish","arguments":"{\"summary\":\"Fonte local examinada. Nenhum teste foi executado e nenhuma vulnerabilidade foi confirmada.\"}"}}]}}],"usage":{"total_tokens":10}}`))
	}))
	defer server.Close()
	store, err := storage.Open(filepath.Join(t.TempDir(), "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cfg := config.Config{LLMProvider: "openai", LLMBaseURL: server.URL, LLMModel: "fixture", LLMAPIKey: "test", WorkspaceDir: t.TempDir(), MaxTurns: 5, MaxTokenBudget: 10000}
	engine := NewEngine(cfg, store)
	noHunt := false
	snap, err := engine.RunAuditSync(context.Background(), StartAuditRequest{TargetPath: root, Objective: "Descreva a fonte local, sem alegar prova de segurança", HuntMode: &noHunt})
	if err != nil {
		t.Fatal(err)
	}
	if !typedRead {
		t.Fatal("typed source result did not reach the provider")
	}
	if calls != 2 || !paired || snap.Session.Status != graph.AuditCompleted {
		t.Fatalf("calls=%d paired=%v status=%s summary=%s", calls, paired, snap.Session.Status, snap.Session.Summary)
	}
	for _, n := range snap.ExplorationNodes {
		if n.Kind == "finding" && n.Status == "confirmed" {
			t.Fatal("source read created confirmed finding")
		}
	}
}
func TestNormaScopeRejectsExternalOrContinuousTargets(t *testing.T) {
	root := t.TempDir()
	for _, s := range []graph.AuditSession{{TargetPath: "research:"}, {TargetPath: "addr:0x123"}, {TargetPath: root, HuntMode: true}, {TargetPath: t.TempDir()}} {
		if useNormaLocalWorker(s, root) {
			t.Fatalf("invalid local scope: %+v", s)
		}
	}
	if !useNormaLocalWorker(graph.AuditSession{TargetPath: root}, root) {
		t.Fatal("local root rejected")
	}
}
func TestNormaProverCannotCallFork(t *testing.T) {
	root := t.TempDir()
	store, err := storage.Open(filepath.Join(t.TempDir(), "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sess := graph.AuditSession{ID: "prover-fixture", TargetPath: root, Status: graph.AuditRunning, MaxTurns: 20, MaxTokenBudget: 100000}
	store.CreateAudit(sess)
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		action := "test_on_anvil_fork"
		args := map[string]any{"test_name": "NoRPC", "solidity_code": "irrelevant"}
		if calls == 2 {
			action = "conclude_unverifiable"
			args = map[string]any{"reason": "Only local evidence is available"}
		}
		b, _ := json.Marshal(map[string]any{"action": action, "args": args})
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": string(b)}}}, "usage": map[string]any{"total_tokens": 10}})
	}))
	defer server.Close()
	e := NewEngine(config.Config{WorkspaceDir: t.TempDir()}, store)
	dispatches := 0
	err = e.runNormaLocalProver(context.Background(), &sess, root, llm.NewClient("openai", server.URL, "test", "fixture"), NewExecutionGuard(20, 100000), "local fixture", func(_ context.Context, s plannerStep) (string, bool) {
		dispatches++
		if s.Action != "conclude_unverifiable" {
			t.Fatal("fork escaped tool registry")
		}
		return "local only", true
	})
	if err != nil || dispatches != 1 || calls != 2 {
		t.Fatalf("err=%v dispatches=%d calls=%d", err, dispatches, calls)
	}
}

func TestNormaPlannerDoesNotExecuteSupersededResponse(t *testing.T) {
	root := t.TempDir()
	guard := NewExecutionGuard(10, 100000)
	store, err := storage.Open(filepath.Join(t.TempDir(), "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sess := graph.AuditSession{ID: "steering-fixture", TargetPath: root, Status: graph.AuditRunning, MaxTurns: 10, MaxTokenBudget: 100000}
	store.CreateAudit(sess)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		guard.InjectUserHint("Stop this action and inspect another local property")
		w.Write([]byte(`{"choices":[{"message":{"tool_calls":[{"id":"stale","type":"function","function":{"name":"finish","arguments":"{\"summary\":\"stale conclusion\"}"}}]}}],"usage":{"total_tokens":10}}`))
	}))
	defer server.Close()
	engine := NewEngine(config.Config{WorkspaceDir: t.TempDir()}, store)
	executed := false
	_, err = engine.runNormaLocalPlanner(context.Background(), &sess, root, llm.NewClient("openai", server.URL, "test", "fixture"), guard, nil, func(context.Context, plannerStep, string) (string, bool) { executed = true; return "stale", true })
	if err == nil || executed {
		t.Fatal("superseded action executed")
	}
	if len(guard.DrainUserHints()) != 1 {
		t.Fatal("operator steering was lost")
	}
}
