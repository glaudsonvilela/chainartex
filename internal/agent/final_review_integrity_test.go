package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"chainartex/internal/config"
	"chainartex/internal/graph"
	"chainartex/internal/llm"
	"chainartex/internal/storage"
)

const fixtureJudgeApproval = `{"approved":true,"calibrated_severity":"low","proof_status":"CODE-VERIFIED","economic_feasibility":"No funds or external calls in this local fixture.","confidence":0.8,"critique":"Source-only review; no executable security proof."}`

func TestJudgeResponseRequiresIndependentCompleteRecord(t *testing.T) {
	var valid map[string]any
	if err := json.Unmarshal([]byte(fixtureJudgeApproval), &valid); err != nil {
		t.Fatal(err)
	}
	for key := range valid {
		t.Run("missing_"+key, func(t *testing.T) {
			clone := map[string]any{}
			for k, v := range valid {
				if k != key {
					clone[k] = v
				}
			}
			raw, _ := json.Marshal(clone)
			if _, err := parseJudgeVerdict(string(raw)); err == nil {
				t.Fatal("incomplete review accepted")
			}
		})
	}
	for _, patch := range []map[string]any{
		{"approved": nil}, {"approved": "true"}, {"confidence": -0.1}, {"confidence": 1.1},
		{"calibrated_severity": "catastrophic"}, {"proof_status": "TRUST_ME"}, {"proof_status": "REFUTED"},
		{"critique": " "}, {"economic_feasibility": ""},
	} {
		clone := map[string]any{}
		for k, v := range valid {
			clone[k] = v
		}
		for k, v := range patch {
			clone[k] = v
		}
		raw, _ := json.Marshal(clone)
		if _, err := parseJudgeVerdict(string(raw)); err == nil {
			t.Fatalf("invalid review accepted: %s", raw)
		}
	}
	result, err := parseJudgeVerdict(fixtureJudgeApproval)
	if err != nil || !result.Approved || result.JudgeAvailable {
		t.Fatalf("valid record or host availability broken: %+v %v", result, err)
	}
}

func TestJudgeRetriesDoNotMergePartialApprovals(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		content := `{"approved":true,"confidence":"invalid"}`
		if calls > 1 {
			content = `{"calibrated_severity":"high"}`
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": content}}}})
	}))
	defer server.Close()
	verdict, _ := RunLLMJudgeReviewWithContext(context.Background(), llm.NewClient("openai", server.URL, "synthetic", "fixture"), graph.ExplorationNode{}, "", "", false)
	if calls != 2 || verdict.Approved || verdict.JudgeAvailable || verdict.ProofStatus != "REVIEW_UNAVAILABLE" {
		t.Fatalf("partial replies produced review: calls=%d %+v", calls, verdict)
	}
}

func TestJudgeUnavailableCannotRefuteFromTextualKnownIssue(t *testing.T) {
	f := graph.ExplorationNode{Description: "A documented known issue is mentioned without an adjudication."}
	v, _ := RunLLMJudgeReviewWithContext(context.Background(), nil, f, "", "", false)
	if v.JudgeAvailable || v.Approved || v.ProofStatus != "REVIEW_UNAVAILABLE" {
		t.Fatalf("unavailable judge became review: %+v", v)
	}
}

func TestFinalReviewSnapshotFailClosed(t *testing.T) {
	loadError := func() (graph.AuditSnapshot, error) {
		return graph.AuditSnapshot{}, errors.New("fixture storage outage")
	}
	if ok, _ := verifyFinalReviewSnapshot(loadError); ok {
		t.Fatal("storage failure accepted")
	}
	for _, n := range []graph.ExplorationNode{
		{ID: "pending", Kind: "finding", Status: "candidate"},
		{ID: "unavailable", Kind: "finding", Status: "review_unavailable"},
		{ID: "no-review", Kind: "finding", Status: "confirmed"},
		{ID: "string-flags", Kind: "finding", Status: "confirmed", Evidence: map[string]any{"judge_approved": "true", "judge_available": "true"}},
		{ID: "no-proof", Kind: "finding", Status: "confirmed", Evidence: map[string]any{"judge_approved": true, "judge_available": true, "proof_status": "VERIFIED-POC"}},
	} {
		t.Run(n.ID, func(t *testing.T) {
			snap := graph.AuditSnapshot{ExplorationNodes: []graph.ExplorationNode{n}}
			if ok, _ := verifyFinalReviewSnapshot(func() (graph.AuditSnapshot, error) { return snap, nil }); ok {
				t.Fatal("unreviewed evidence accepted")
			}
		})
	}
}

func TestFinishChecksPersistedProofEvenWithoutMarkerInProse(t *testing.T) {
	snap := graph.AuditSnapshot{ExplorationNodes: []graph.ExplorationNode{{ID: "unsupported", Kind: "finding", Evidence: map[string]any{"proof_status": "VERIFIED-POC"}}}}
	if ok, _ := VerifyObjectiveCompletion(snap, "", "Local review ended.", "", false); ok {
		t.Fatal("unsupported claim hidden by neutral summary")
	}
}

func TestFinalPhaseReturnsStorageFailure(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "fixture.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	e := NewEngine(config.Config{WorkspaceDir: t.TempDir()}, store)
	store.Close()
	_, _, _, _, err = e.RunFinalVerificationAndJudgePhase(context.Background(), &graph.AuditSession{ID: "fixture"}, t.TempDir(), nil, NewExecutionGuard(3, 1000))
	if err == nil {
		t.Fatal("storage failure hidden as empty review")
	}
}

// Real local planner/Norma session, tool journal, SQLite, final judge and status
// publication; only inference is mocked. No generated tests or external targets.
func TestLocalAuditCompletionDependsOnPersistedFinalReview(t *testing.T) {
	for _, tc := range []struct {
		name, reply   string
		status        graph.AuditStatus
		findingStatus string
	}{
		{"invalid", `{"calibrated_severity":"low"}`, graph.AuditPaused, "review_unavailable"},
		{"source_review", fixtureJudgeApproval, graph.AuditCompleted, "confirmed"},
		{"write_failure", fixtureJudgeApproval, graph.AuditPaused, "candidate"},
		{"refuted", strings.Replace(strings.Replace(fixtureJudgeApproval, `"approved":true`, `"approved":false`, 1), `"CODE-VERIFIED"`, `"REFUTED"`, 1), graph.AuditCompleted, "refuted_by_judge"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "Fixture.sol"), []byte("pragma solidity ^0.8.20; contract Fixture { function answer() external pure returns(uint256) {return 42;} }"), 0600); err != nil {
				t.Fatal(err)
			}
			dbPath := filepath.Join(t.TempDir(), "fixture.sqlite")
			store, err := storage.Open(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			plannerCalls, judgeCalls := 0, 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Messages []struct{ Role, Content string }
					Tools    []json.RawMessage
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					http.Error(w, "fixture decode failed", 500)
					return
				}
				if len(req.Tools) == 0 {
					judgeCalls++
					json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": tc.reply}}}, "usage": map[string]any{"total_tokens": 1}})
					return
				}
				plannerCalls++
				audits, err := store.ListAudits()
				if err != nil || len(audits) != 1 {
					t.Error("fixture audit unavailable")
					http.Error(w, "fixture audit missing", 500)
					return
				}
				f := graph.ExplorationNode{ID: "fixture-finding", AuditID: audits[0].ID, Kind: "finding", Status: "candidate", Severity: "low", Title: "Synthetic source-review candidate", Description: "Fixture.answer returns 42; no security impact claimed.", Evidence: map[string]any{"file": "Fixture.sol", "function": "answer", "poc_attempted": true}}
				if err := store.UpsertExplorationNode(f); err != nil {
					t.Error(err)
					http.Error(w, "fixture write failed", 500)
					return
				}
				if tc.name == "write_failure" {
					db, err := sql.Open("sqlite3", dbPath)
					if err != nil {
						t.Error(err)
						http.Error(w, "fixture database unavailable", 500)
						return
					}
					_, err = db.Exec(`CREATE TRIGGER fixture_reject_review BEFORE UPDATE ON exploration_nodes WHEN NEW.id = 'fixture-finding' BEGIN SELECT RAISE(ABORT, 'synthetic review write failure'); END`)
					db.Close()
					if err != nil {
						t.Error(err)
						http.Error(w, "fixture trigger failed", 500)
						return
					}
				}
				w.Write([]byte(`{"choices":[{"message":{"tool_calls":[{"id":"finish","type":"function","function":{"name":"finish","arguments":"{\"summary\":\"Source review only; no executable security proof.\"}"}}]}}],"usage":{"total_tokens":1}}`))
			}))
			defer server.Close()
			cfg := config.Config{LLMProvider: "openai", LLMBaseURL: server.URL, LLMModel: "fixture", LLMAPIKey: "synthetic", WorkspaceDir: t.TempDir(), MaxTurns: 4, MaxTokenBudget: 10000, DisableModelFallback: true}
			e := NewEngine(cfg, store)
			noHunt := false
			snap, err := e.RunAuditSync(context.Background(), StartAuditRequest{TargetPath: root, Objective: "Review this synthetic local source without running tests", HuntMode: &noHunt})
			if err != nil {
				t.Fatal(err)
			}
			if snap.Session.Status != tc.status || plannerCalls != 1 || judgeCalls < 1 || judgeCalls > 2 {
				t.Fatalf("status=%s planner=%d judge=%d summary=%s", snap.Session.Status, plannerCalls, judgeCalls, snap.Session.Summary)
			}
			seen := false
			for _, n := range snap.ExplorationNodes {
				if n.ID == "fixture-finding" {
					seen = true
					if n.Status != tc.findingStatus || evidenceString(n.Evidence, "proof_status") == "VERIFIED-POC" {
						t.Fatalf("unexpected record: %+v", n)
					}
				}
			}
			if !seen {
				t.Fatal("fixture review missing")
			}
		})
	}
}

func TestProofBindingRejectsAmbiguousOrForeignEvidence(t *testing.T) {
	for _, tc := range []string{"typed_flags", "foreign_audit", "duplicate_id"} {
		t.Run(tc, func(t *testing.T) {
			run := graph.ExplorationNode{ID: "run", AuditID: "local", Kind: "invariant_run", Evidence: map[string]any{"compiled": true, "passed": true, "solidity_code": "contract FixtureTest { function testAnswer() public { Fixture f = new Fixture(); assert(f.answer() == 42); } }"}}
			snap := graph.AuditSnapshot{Session: graph.AuditSession{ID: "local"}, ExplorationNodes: []graph.ExplorationNode{run}}
			switch tc {
			case "typed_flags":
				run.Evidence["compiled"] = "true"
			case "foreign_audit":
				snap.ExplorationNodes[0].AuditID = "foreign"
			case "duplicate_id":
				snap.ExplorationNodes = append(snap.ExplorationNodes, run)
			}
			if ok, _, _ := ValidatePoCExecutionBinding(snap, "run", "", "Fixture.sol", "answer", "Synthetic answer property"); ok {
				t.Fatal("invalid execution identity/types accepted")
			}
		})
	}
}

func TestJudgeWrapperCannotPromoteUnverifiedLabel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := strings.Replace(fixtureJudgeApproval, "CODE-VERIFIED", "VERIFIED-POC", 1)
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": reply}}}})
	}))
	defer server.Close()
	f := graph.ExplorationNode{Evidence: map[string]any{"proof_status": "VERIFIED-POC", "poc_run_id": "nonexistent"}}
	v, _ := RunLLMJudgeReview(context.Background(), llm.NewClient("openai", server.URL, "synthetic", "fixture"), f)
	if !v.JudgeAvailable || v.ProofStatus == "VERIFIED-POC" {
		t.Fatalf("label became executable proof: %+v", v)
	}
}
