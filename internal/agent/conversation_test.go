package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"chainartex/internal/config"
	"chainartex/internal/graph"
	"chainartex/internal/llm"
	"chainartex/internal/storage"
)

func conversationFixture(t *testing.T, reply func(int, []llm.Message) string) (*Engine, *storage.Store) {
	t.Helper()
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []llm.Message `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		step := reply(int(calls.Add(1)), request.Messages)
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": step}}}, "usage": map[string]int{"total_tokens": 100}})
	}))
	t.Cleanup(model.Close)
	store, err := storage.Open(filepath.Join(t.TempDir(), "conversation.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	cfg := config.Config{WorkspaceDir: t.TempDir(), LLMProvider: "openai", LLMBaseURL: model.URL, LLMAPIKey: "fixture", LLMModel: "fixture", MaxTurns: 4, MaxTokenBudget: 10000}
	return NewEngine(cfg, store), store
}

func completedFixture(summary string) string {
	b, _ := json.Marshal(map[string]any{"action": "finish", "args": map[string]any{"summary": summary, "objective_met": true, "evidence": "Verified synthetic result for the current request."}})
	return string(b)
}

func waitConversation(t *testing.T, e *Engine, id string) graph.AuditSnapshot {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for e.IsAuditActive(id) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if e.IsAuditActive(id) {
		e.StopAudit(id)
		t.Fatal("fixture did not finish")
	}
	snap, err := e.store.GetAuditSnapshot(id)
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func userTexts(snap graph.AuditSnapshot) []string {
	var result []string
	for _, m := range snap.Messages {
		if m.Role == "user" {
			result = append(result, m.Content)
		}
	}
	return result
}

func TestConversationFollowUpAndRestartPreserveDistinctRequests(t *testing.T) {
	requests := []string{"INITIAL_FIXTURE", "FOLLOWUP_FIXTURE", "AFTER_RESTART_FIXTURE"}
	e, store := conversationFixture(t, func(n int, messages []llm.Message) string {
		if n > len(requests) {
			t.Errorf("unexpected extra model call %d", n)
			return completedFixture("Unexpected")
		}
		if got := messages[len(messages)-1].Content; got != requests[n-1] {
			t.Errorf("current request = %q; want %q", got, requests[n-1])
		}
		if n > 1 {
			found := false
			for _, m := range messages {
				if m.Role == "assistant" && strings.Contains(m.Content, "ANSWER_") {
					found = true
				}
			}
			if !found {
				t.Error("previous answer lost from conversation")
			}
		}
		return completedFixture("ANSWER_" + requests[n-1])
	})
	snap, err := e.RunAuditSync(context.Background(), StartAuditRequest{Objective: requests[0]})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := e.SendChatMessage(context.Background(), snap.Session.ID, requests[1])
	if err != nil || msg.ID == 0 {
		t.Fatalf("follow-up was not saved: %v", err)
	}
	snap = waitConversation(t, e, snap.Session.ID)
	// Recreate the engine to ensure continuation is backed by the database.
	e = NewEngine(e.cfg, store)
	if _, err := e.SendChatMessage(context.Background(), snap.Session.ID, requests[2]); err != nil {
		t.Fatal(err)
	}
	snap = waitConversation(t, e, snap.Session.ID)
	if !reflect.DeepEqual(userTexts(snap), requests) || snap.Session.Objective != requests[0] {
		t.Fatalf("request replay or concatenation: %v", userTexts(snap))
	}
	if snap.Session.Summary != "ANSWER_"+requests[2] {
		t.Fatal("answered an old request")
	}
}

func TestConversationFollowUpWhileReplyIsInFlight(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	e, _ := conversationFixture(t, func(n int, messages []llm.Message) string {
		if n == 1 {
			close(entered)
			<-release
			return completedFixture("OLD_ANSWER")
		}
		if messages[len(messages)-1].Content != "NEW_REQUEST" {
			t.Error("new live request not prioritized")
		}
		return completedFixture("NEW_ANSWER")
	})
	sess, err := e.StartFromChat(ChatStartRequest{Message: "OLD_REQUEST"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("model not reached")
	}
	_, err = e.SendChatMessage(context.Background(), sess.ID, "NEW_REQUEST")
	close(release)
	if err != nil {
		t.Fatal(err)
	}
	snap := waitConversation(t, e, sess.ID)
	if snap.Session.Summary != "NEW_ANSWER" || !reflect.DeepEqual(userTexts(snap), []string{"OLD_REQUEST", "NEW_REQUEST"}) {
		t.Fatal("old response finished over a new request")
	}
}

func TestConversationFollowUpDuringStartup(t *testing.T) {
	e, store := conversationFixture(t, func(_ int, messages []llm.Message) string {
		if messages[len(messages)-1].Content != "EARLY_FOLLOWUP" {
			t.Error("startup follow-up missing")
		}
		count := 0
		for _, m := range messages {
			if m.Content == "EARLY_FOLLOWUP" {
				count++
			}
		}
		if count != 1 {
			t.Errorf("startup message delivered %d times", count)
		}
		return completedFixture("Ready")
	})
	sess, err := e.buildSession(StartAuditRequest{Objective: "INITIAL"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateAudit(sess); err != nil {
		t.Fatal(err)
	}
	e.postChat(sess.ID, "user", "user", "text", "", sess.Objective, nil)
	e.activeRuns[sess.ID] = true
	if _, err := e.SendChatMessage(context.Background(), sess.ID, "EARLY_FOLLOWUP"); err != nil {
		t.Fatal(err)
	}
	e.runClosedLoop(context.Background(), sess)
	snap := waitConversation(t, e, sess.ID)
	if len(userTexts(snap)) != 2 {
		t.Fatal("startup replayed the initial request")
	}
}

func TestConversationIgnoresLegacyRunnerReplays(t *testing.T) {
	messages := []graph.ChatMessage{
		{Role: "user", Content: "Initial", Metadata: map[string]any{"target": "research:"}},
		{Role: "assistant", Kind: "summary", Content: "Initial answer"},
		{Role: "user", Content: "Follow-up"},
		{Role: "user", Content: "Initial + Follow-up", Metadata: map[string]any{"target": "research:"}},
		{Role: "user", Content: "Initial"},
	}
	got := savedConversation(messages, "Initial + Follow-up")
	if len(got) != 4 || got[2].Content != "Follow-up" || got[3].Content != "Initial" {
		t.Fatalf("legacy filtering removed a real request: %+v", got)
	}
}

func TestContinuousMissionExceedsOldBudgetsAndRejectsPrematureFinish(t *testing.T) {
	var calls atomic.Int32
	e, _ := conversationFixture(t, func(n int, _ []llm.Message) string {
		calls.Add(1)
		if n == 1 {
			return `{"action":"finish","args":{"summary":"Ainda falta verificar a segunda fonte.","objective_met":false}}`
		}
		if n == 2 {
			return `{"action":"list_files","args":{}}`
		}
		return completedFixture("Both sources checked")
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	snap, err := e.RunAuditSync(ctx, StartAuditRequest{Objective: "Check two synthetic sources", MaxTurns: 1, MaxTokenBudget: 50})
	if err != nil || calls.Load() != 3 || snap.Session.CurrentTurn != 3 || snap.Session.TokensUsed != 300 || snap.Session.Status != graph.AuditCompleted || snap.Session.MaxTurns != 0 || snap.Session.MaxTokenBudget != 0 {
		t.Fatalf("continuous run stopped early: calls=%d session=%+v err=%v", calls.Load(), snap.Session, err)
	}
}

func TestContinuousBlockerAndBoundedExhaustionAreNotCompletion(t *testing.T) {
	for _, bounded := range []bool{false, true} {
		t.Run(map[bool]string{false: "blocker", true: "bounded"}[bounded], func(t *testing.T) {
			e, _ := conversationFixture(t, func(_ int, _ []llm.Message) string {
				if bounded {
					return `{"action":"list_files","args":{}}`
				}
				return `{"action":"finish","args":{"summary":"Missing required input","objective_met":false,"blocker":"Two synthetic contracts have identical names; owner must identify the intended network."}}`
			})
			hunt := !bounded
			snap, err := e.RunAuditSync(context.Background(), StartAuditRequest{Objective: "Fixture", HuntMode: &hunt, MaxTurns: 1, MaxTokenBudget: 10000})
			want := graph.AuditWaitingInput
			if bounded {
				want = graph.AuditPaused
			}
			if err != nil || snap.Session.Status != want {
				t.Fatalf("status=%s want=%s err=%v", snap.Session.Status, want, err)
			}
		})
	}
}

func TestContinuousStopRemainsEffective(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	e, _ := conversationFixture(t, func(_ int, _ []llm.Message) string {
		close(entered)
		<-release
		return completedFixture("Must not complete")
	})
	sess, err := e.StartFromChat(ChatStartRequest{Message: "Fixture"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("model not reached")
	}
	stopped := e.StopAudit(sess.ID)
	close(release)
	if !stopped {
		t.Fatal("stop not accepted")
	}
	snap := waitConversation(t, e, sess.ID)
	if snap.Session.Status != graph.AuditPaused {
		t.Fatalf("stopped mission marked %s", snap.Session.Status)
	}
}

func TestContinuousGuardCountsUsageWithoutCeilings(t *testing.T) {
	g := newExecutionGuardWithUsage(1, 50, 7, 900)
	g.EnableContinuous()
	turns, tokens, ok := g.Consume(1000, 2000000)
	if !ok || turns != 1007 || tokens != 2000900 {
		t.Fatal("continuous accounting failed")
	}
	if _, _, ok := g.ConsumeWorkerStep(2000000); !ok {
		t.Fatal("worker capped")
	}
	if _, _, ok := g.ConsumeVerificationTokens(2000000); !ok {
		t.Fatal("verification capped")
	}
	g.RequestStop()
	if a, b := g.BudgetRemaining(); a != 0 || b != 0 {
		t.Fatal("continuous ignored stop")
	}
	if _, _, ok := g.Consume(1, 1); ok {
		t.Fatal("planner ignored stop")
	}
	if _, _, ok := g.ConsumeWorkerStep(1); ok {
		t.Fatal("worker ignored stop")
	}
	if _, _, ok := g.ConsumeVerificationTokens(1); ok {
		t.Fatal("verifier ignored stop")
	}
}
