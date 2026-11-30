package discoverybench

import (
	"bytes"
	"chainartex/internal/llm"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type InferenceRecord struct {
	PromptSHA256 string `json:"prompt_sha256"`
	InputTokens  int    `json:"input_tokens"`
	CachedTokens int    `json:"cached_input_tokens"`
	OutputTokens int    `json:"output_tokens"`
	Response     string `json:"response"`
}
type Codex struct {
	Binary, Model, Effort string
	Records               []InferenceRecord
	IncompleteUsage       bool
}

func (c *Codex) Infer(ctx context.Context, history []llm.Message) (response llm.Response, err error) {
	defer func() {
		if err != nil {
			c.IncompleteUsage = true
		}
	}()
	dir, err := os.MkdirTemp("", "chainartex-inference-")
	if err != nil {
		return response, err
	}
	defer os.RemoveAll(dir)
	fields := map[string]any{}
	for _, key := range []string{"file", "solidity_code", "decision", "proof_id", "summary"} {
		fields[key] = map[string]string{"type": "string"}
	}
	schema := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"thought", "action", "args"}, "properties": map[string]any{
		"thought": map[string]string{"type": "string"}, "action": map[string]string{"type": "string"},
		"args": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"file", "solidity_code", "decision", "proof_id", "summary"}, "properties": fields},
	}}
	schemaBytes, _ := json.Marshal(schema)
	schemaPath := filepath.Join(dir, "schema.json")
	if err := os.WriteFile(schemaPath, schemaBytes, 0600); err != nil {
		return response, err
	}
	prompt, _ := json.Marshal(history)
	prefix := "You are an inference-only adapter. Do not use any Codex tools. Return the next ChainArtex planner action for this serialized conversation, obeying its evaluation system instructions. This is local synthetic Solidity evaluation, with no external targets.\n"
	args := []string{"--no-daemon", "exec", "--ignore-user-config", "--ephemeral", "--skip-git-repo-check", "--sandbox", "read-only", "--json", "--output-schema", schemaPath, "--output-last-message", filepath.Join(dir, "answer.json"), "-C", dir, "-m", c.Model, "-c", "model_reasoning_effort=" + c.Effort, "-c", `web_search="disabled"`, "-c", "project_doc_max_bytes=0"}
	for _, feature := range []string{"shell_tool", "apps", "plugins", "remote_plugin", "hooks", "multi_agent", "browser_use", "computer_use", "image_generation", "view_image", "skill_search"} {
		args = append(args, "-c", "features."+feature+"=false")
	}
	args = append(args, "-")
	cmd := exec.CommandContext(ctx, c.Binary, args...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(prefix + string(prompt))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return response, fmt.Errorf("Codex inference failed (%v); no score assigned", err)
	}
	record := InferenceRecord{PromptSHA256: fmt.Sprintf("%x", sha256.Sum256(append([]byte(prefix), prompt...)))}
	completed := false
	for _, line := range bytes.Split(stdout.Bytes(), []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var event struct {
			Type string `json:"type"`
			Item struct {
				Type string `json:"type"`
			} `json:"item"`
			Usage struct {
				Input  int `json:"input_tokens"`
				Cached int `json:"cached_input_tokens"`
				Output int `json:"output_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal(line, &event) != nil {
			return response, fmt.Errorf("malformed Codex event")
		}
		if event.Type == "turn.failed" || event.Type == "error" {
			return response, fmt.Errorf("Codex returned an error event")
		}
		if event.Item.Type != "" && event.Item.Type != "agent_message" && event.Item.Type != "reasoning" {
			return response, fmt.Errorf("unexpected Codex tool/event %s; evaluation invalid", event.Item.Type)
		}
		if event.Type == "turn.completed" {
			completed = true
			record.InputTokens += event.Usage.Input
			record.CachedTokens += event.Usage.Cached
			record.OutputTokens += event.Usage.Output
		}
	}
	answer, err := os.ReadFile(filepath.Join(dir, "answer.json"))
	if err != nil {
		return response, err
	}
	if !completed || !json.Valid(answer) || record.InputTokens+record.OutputTokens == 0 {
		return response, fmt.Errorf("missing completed inference/usage evidence")
	}
	record.Response = string(answer)
	c.Records = append(c.Records, record)
	response.Content = string(answer)
	response.TokensUsed = record.InputTokens + record.OutputTokens
	response.ProviderUsed = "codex-cli"
	response.ModelUsed = c.Model
	return response, nil
}
