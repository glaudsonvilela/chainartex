package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"chainartex/internal/config"
	"chainartex/internal/graph"
	"chainartex/internal/llm"
	"chainartex/internal/storage"
)

func TestMarkdownAttachmentValidation(t *testing.T) {
	valid := MarkdownAttachment{Name: "NAVI.MD", Content: "# Análise\nhttps://example.org/contracts\n0x1234567890123456789012345678901234567890"}
	message, err := ComposeChatMessage("", []MarkdownAttachment{valid})
	if err != nil || !strings.Contains(message, valid.Content[0:10]) || !strings.Contains(message, "https://example.org/contracts") {
		t.Fatalf("attachment lost: %s %v", message, err)
	}
	cases := [][]MarkdownAttachment{
		{{Name: "../test.md", Content: "x"}}, {{Name: "test.sol", Content: "x"}}, {{Name: "test.md", Content: " \n"}},
		{{Name: "test.md", Content: "a\x00b"}}, {{Name: "test.md", Content: string([]byte{255})}},
		{{Name: "test.md", Content: strings.Repeat("x", MaxMarkdownFileBytes+1)}},
		{valid, valid, valid, valid, valid, valid},
	}
	for _, files := range cases {
		if _, err := ComposeChatMessage("test", files); err == nil {
			t.Fatalf("accepted invalid files: %s", files[0].Name)
		}
	}
	big := MarkdownAttachment{Name: "big.md", Content: strings.Repeat("x", MaxMarkdownFileBytes)}
	if _, err := ComposeChatMessage("test", []MarkdownAttachment{big, big, big, big, big}); err == nil {
		t.Fatal("accepted excessive total")
	}
}

func TestAutoHuntPersistsAndDoesNotForceToolSequence(t *testing.T) {
	var calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		var req struct {
			Messages []llm.Message `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		if !strings.Contains(req.Messages[1].Content, "Auto + Caça contínua") {
			t.Error("continuous Auto context missing")
		}
		step := `{"thought":"Inspeção sintética","action":"list_files","args":{}}`
		if n >= 9 {
			step = `{"thought":"Objetivo atendido","action":"finish","args":{"summary":"Fontes conferidas; objetivo atendido.","objective_met":true,"evidence":"Arquivos disponíveis conferidos."}}`
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": step}}}, "usage": map[string]int{"total_tokens": 10}})
	}))
	defer mock.Close()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Fixture.sol"), []byte("pragma solidity ^0.8.20; contract Fixture {}"), 0600); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "fixture.db")
	store, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{WorkspaceDir: dir, LLMProvider: "openai", LLMBaseURL: mock.URL, LLMAPIKey: "fixture", LLMModel: "fixture", MaxTurns: 20, MaxTokenBudget: 200000, FoundryBinDir: "/nonexistent-fixture"}
	e := NewEngine(cfg, store)
	snap, err := e.RunAuditSync(context.Background(), StartAuditRequest{TargetPath: dir, Objective: "Confira os arquivos disponíveis, sem executar análise de código."})
	if err != nil || snap.Session.Status != graph.AuditCompleted || calls.Load() != 9 || !snap.Session.HuntMode {
		t.Fatalf("unexpected run: calls=%d status=%s hunt=%t err=%v", calls.Load(), snap.Session.Status, snap.Session.HuntMode, err)
	}
	store.Close()
	reopened, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if !NewEngine(cfg, reopened).isHuntMode(snap.Session.ID) {
		t.Fatal("hunt mode lost after reopening")
	}
}
