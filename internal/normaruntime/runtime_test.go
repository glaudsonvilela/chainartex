package normaruntime

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
	"iter"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type script struct {
	t        *testing.T
	n        int
	requests []llm.CompletionRequest
	messages []llm.Message
}

func (p *script) Stream(context.Context, llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		yield(llm.StreamEvent{}, errors.New("unexpected stream"))
	}
}
func (p *script) Complete(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	if err := ctx.Err(); err != nil {
		return llm.Message{}, "", llm.Usage{}, err
	}
	p.requests = append(p.requests, req)
	p.n++
	if p.n <= len(p.messages) {
		return p.messages[p.n-1], "tool_use", llm.Usage{}, nil
	}
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock("Source reviewed; no execution evidence.")}}, "end_turn", llm.Usage{}, nil
}
func calls(blocks ...llm.ContentBlock) llm.Message {
	return llm.Message{Role: llm.RoleAssistant, Content: blocks}
}
func call(id, name, args string) llm.ContentBlock {
	return llm.ContentBlock{Type: llm.BlockToolUse, ID: id, Name: name, Input: json.RawMessage(args)}
}
func TestNormaLocalRecoveryAndResume(t *testing.T) {
	root := t.TempDir()
	state := t.TempDir()
	os.WriteFile(filepath.Join(root, "Fixture.sol"), []byte("pragma solidity ^0.8.23; contract Fixture {}"), 0600)
	p := &script{t: t, messages: []llm.Message{
		calls(call("invalid", "read_solidity", `{}`)),
		calls(call("valid", "read_solidity", `{"path":"Fixture.sol"}`), call("escape", "read_solidity", `{"path":"../Secret.sol"}`)),
	}}
	out, err := Run(context.Background(), Options{Provider: p, Root: root, StateDir: state}, "review local fixture")
	if err != nil {
		t.Fatal(err)
	}
	if out.Reason != harness.ReasonCompleted || out.ToolCalls != 3 || out.ToolErrors != 2 {
		t.Fatalf("unexpected outcome: %+v", out)
	}
	// The next model request must contain all results under their original IDs.
	results := map[string]bool{}
	for _, m := range p.requests[len(p.requests)-1].Messages {
		for _, b := range m.Content {
			if b.Type == llm.BlockToolResult {
				results[b.ToolUseID] = b.IsError
			}
		}
	}
	if len(results) != 3 || !results["invalid"] || !results["escape"] || results["valid"] {
		t.Fatalf("results lost: %v", results)
	}
	resumed := &script{t: t}
	next, err := Run(context.Background(), Options{Provider: resumed, Root: root, StateDir: state, ResumeID: out.SessionID}, "summarize prior observations")
	if err != nil {
		t.Fatal(err)
	}
	if next.SessionID != out.SessionID || next.ToolCalls != 0 {
		t.Fatalf("resume repeated tools: %+v", next)
	}
	t.Logf("3 calls: invalid rejected, valid fixture read, traversal rejected; persisted resume: 0 tool replays")
}
func TestNormaLimitsAndNoDefaultTools(t *testing.T) {
	p := &script{t: t, messages: []llm.Message{calls(call("denied", "Bash", `{"command":"true"}`))}}
	out, err := Run(context.Background(), Options{Provider: p, Root: t.TempDir(), MaxTurns: 1}, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if out.Reason != harness.ReasonMaxTurns || out.ToolErrors != 1 {
		t.Fatalf("limits: %+v", out)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = Run(ctx, Options{Provider: &script{t: t}, Root: t.TempDir(), Timeout: time.Second}, "fixture")
	if err == nil {
		t.Fatal("cancelled run succeeded")
	}
}
func TestNormaSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "Secret.sol")
	os.WriteFile(outside, []byte("must not be read"), 0600)
	os.Symlink(outside, filepath.Join(root, "Link.sol"))
	p := &script{t: t, messages: []llm.Message{calls(call("link", "read_solidity", `{"path":"Link.sol"}`))}}
	out, err := Run(context.Background(), Options{Provider: p, Root: root}, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if out.ToolErrors != 1 {
		t.Fatal("escaped root")
	}
}

func TestNormaResumeRejectsDifferentRoot(t *testing.T) {
	state := t.TempDir()
	out, err := Run(context.Background(), Options{Provider: &script{t: t}, Root: t.TempDir(), StateDir: state}, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	_, err = Run(context.Background(), Options{Provider: &script{t: t}, Root: t.TempDir(), StateDir: state, ResumeID: out.SessionID}, "another fixture")
	if err == nil {
		t.Fatal("reused transcript for another source root")
	}
}
