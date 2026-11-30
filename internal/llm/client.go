package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

var (
	paceMu      sync.Mutex
	lastReqTime time.Time
)

func paceRequest(ctx context.Context, minGap time.Duration) error {
	paceMu.Lock()
	wait := time.Until(lastReqTime.Add(minGap))
	if wait > 0 {
		lastReqTime = lastReqTime.Add(minGap)
	} else {
		lastReqTime = time.Now()
	}
	paceMu.Unlock()
	if wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

type Message struct {
	Role       string     `json:"role"` // system, user, assistant
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	IsError    bool       `json:"is_error,omitempty"`
	Operator   bool       `json:"-"` // Actual operator input, retained across context compaction.
}

type Response struct {
	Content      string
	Reasoning    string
	ToolCalls    []ToolCall
	TokensUsed   int
	ProviderUsed string
	ModelUsed    string
}

type ProviderTarget struct {
	Provider        string
	BaseURL         string
	APIKey          string
	Model           string
	ReasoningEffort string
}

type Client struct {
	Provider         string
	BaseURL          string
	APIKey           string
	Model            string
	FallbackModels   []string
	FallbackTargets  []ProviderTarget
	ReasoningEffort  string
	ReasoningBudget  int
	CompactionWindow int
	ToolSpecs        []ToolSpec
	HTTP             *http.Client
	OnStatus         func(RequestStatus)
	retryDelay       time.Duration
	maxOutputTokens  int
	conversation     *conversationState
}

func NewClient(provider, baseURL, apiKey, model string) *Client {
	p := strings.ToLower(strings.TrimSpace(provider))
	effort := "medium"
	if p == "nvidia" {
		effort = "high" // NVIDIA NIM supports low, high, max (not medium)
	}
	return &Client{
		Provider:        p,
		BaseURL:         strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		APIKey:          strings.TrimSpace(apiKey),
		Model:           strings.TrimSpace(model),
		ReasoningEffort: effort,
		HTTP:            newStreamHTTPClient(HeaderTimeout, IdleTimeout),
	}
}

// WithFastMode returns a cloned client configured with a faster model and/or lower reasoning effort
// for parallel Workers and Creative Mutators while keeping the heavy model for Planner, PoC-Prover, and Judge.
func (c *Client) WithFastMode(fastModel, fastEffort string) *Client {
	if c == nil {
		return nil
	}
	cp := *c
	cp.conversation = nil // Each worker starts its own history and summary boundary.
	if strings.TrimSpace(fastModel) != "" {
		cp.Model = strings.TrimSpace(fastModel)
	}
	if strings.TrimSpace(fastEffort) != "" {
		cp.ReasoningEffort = strings.ToLower(strings.TrimSpace(fastEffort))
	}
	cp.HTTP = newStreamHTTPClient(HeaderTimeout, IdleTimeout)
	return &cp
}

// WithOutputLimit returns an independent client with a per-response generation cap.
func (c *Client) WithOutputLimit(tokens int) *Client {
	cp := *c
	if tokens > 0 {
		cp.maxOutputTokens = tokens
	}
	return &cp
}

func (c *Client) Enabled() bool {
	if c.Provider == "" || c.Provider == "heuristic" {
		return false
	}
	if (c.Provider == "openai" || c.Provider == "anthropic" || c.Provider == "nvidia") && c.APIKey == "" {
		return false
	}
	return c.BaseURL != ""
}

// WithoutTools returns a cloned client with ToolSpecs cleared and a fresh conversation state,
// used for JSON-only evaluators (Judge, PoC-Prover, Economic Reasoner, Creative Mutator) so the provider
// never emits a tool call instead of the requested JSON payload.
func (c *Client) WithoutTools() *Client {
	if c == nil {
		return nil
	}
	cp := *c
	cp.ToolSpecs = nil
	cp.conversation = nil
	return &cp
}

func (c *Client) Chat(ctx context.Context, systemPrompt, userPrompt string) (Response, error) {
	return c.WithoutTools().ChatHistory(ctx, []Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userPrompt},
	})
}

func (c *Client) ChatHistory(ctx context.Context, messages []Message) (Response, error) {
	if !c.Enabled() {
		return Response{
			Content:      "",
			TokensUsed:   0,
			ProviderUsed: "heuristic",
		}, nil
	}
	messages = withSherlockSystemPrompt(messages)
	original := messages
	if c.conversation != nil {
		c.conversation.mu.Lock()
		defer c.conversation.mu.Unlock()
		messages = c.prepareHistory(ctx, messages, false)
	}
	resp, err := c.chatPrepared(ctx, projectToolCatalog(messages))
	if err != nil && c.conversation != nil && contextOverflow(err) {
		// One reactive retry, retaining the original history on summary failure.
		retry := c.prepareHistory(ctx, original, true)
		if estimateTokens(retry) < estimateTokens(messages) {
			resp, err = c.chatPrepared(ctx, projectToolCatalog(retry))
		}
	}
	if c.conversation != nil {
		resp.TokensUsed += c.conversation.pendingTokens
		c.conversation.pendingTokens = 0
	}
	return resp, err
}

func (c *Client) chatOpenAICompatHistory(ctx context.Context, messages []Message) (Response, error) {
	if err := ValidateToolHistory(messages); err != nil {
		return Response{}, err
	}
	cleanMsgs := openAIMessages(messages)

	useStream := c.Provider == "nvidia"
	payload := map[string]any{
		"model":       c.Model,
		"messages":    cleanMsgs,
		"temperature": 0.2,
		"max_tokens":  8192,
	}
	if c.maxOutputTokens > 0 {
		payload["max_tokens"] = c.maxOutputTokens
	}
	if len(c.ToolSpecs) > 0 {
		payload["tools"] = openAIToolsPayload(c.ToolSpecs)
		payload["tool_choice"] = "auto"
	}
	if useStream {
		payload["stream"] = true
	}
	modelLow := strings.ToLower(c.Model)
	if c.Provider == "nvidia" && c.ReasoningEffort != "" && (strings.Contains(modelLow, "kimi") || strings.Contains(modelLow, "deepseek") || strings.Contains(modelLow, "gpt-oss")) {
		eff := strings.ToLower(strings.TrimSpace(c.ReasoningEffort))
		if eff == "medium" {
			eff = "high" // NVIDIA NIM valid tiers: low, high, max
		}
		payload["reasoning_effort"] = eff
	}
	if c.Provider == "nvidia" && strings.HasPrefix(modelLow, "nvidia/nemotron-3.5-") {
		payload["chat_template_kwargs"] = map[string]any{"enable_thinking": true}
		if c.ReasoningBudget > 0 {
			payload["reasoning_budget"] = c.ReasoningBudget
			if c.ReasoningBudget >= payload["max_tokens"].(int) {
				payload["max_tokens"] = c.ReasoningBudget + 4096
			}
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return Response{}, err
	}

	if c.Provider == "nvidia" {
		if err := paceRequest(ctx, 1200*time.Millisecond); err != nil {
			return Response{}, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return Response{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if useStream {
		req.Header.Set("Accept", "text/event-stream")
	}
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Response{}, fmt.Errorf("llm request (%s/%s): %w", c.Provider, c.Model, err)
	}
	defer resp.Body.Close()
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	gotSSE := resp.StatusCode == http.StatusOK && (strings.Contains(ct, "text/event-stream") || useStream) && !strings.Contains(ct, "application/json")
	var raw []byte
	var streamedContent, streamedReasoning string
	var streamedTools []ToolCall
	var streamedTokens int
	if gotSSE {
		streamedContent, streamedReasoning, streamedTools, streamedTokens, err = readOpenAISSEStreamWithTools(resp.Body)
	} else {
		raw, err = io.ReadAll(resp.Body)
	}
	if err != nil {
		return Response{}, fmt.Errorf("llm response (%s/%s): %w", c.Provider, c.Model, err)
	}
	if resp.StatusCode >= 300 {
		return Response{}, &httpStatusError{code: resp.StatusCode, body: string(raw), retryAfter: resp.Header.Get("Retry-After")}
	}

	if gotSSE {
		outContent := strings.TrimSpace(streamedContent)
		if outContent == "" && len(streamedTools) == 0 {
			outContent = strings.TrimSpace(streamedReasoning)
		}
		if outContent == "" && len(streamedTools) == 0 {
			return Response{}, errEmptyResponse
		}
		tokens := streamedTokens
		if tokens == 0 {
			charSum := len(outContent) + len(streamedReasoning)
			for _, m := range cleanMsgs {
				encoded, _ := json.Marshal(m)
				charSum += len(encoded)
			}
			tokens = charSum / 4
		}
		return Response{
			Content:      outContent,
			Reasoning:    strings.TrimSpace(streamedReasoning),
			ToolCalls:    streamedTools,
			TokensUsed:   tokens,
			ProviderUsed: c.Provider,
			ModelUsed:    c.Model,
		}, nil
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
				ToolCalls        []struct {
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			TotalTokens int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return Response{}, fmt.Errorf("decode llm response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return Response{}, errEmptyResponse
	}

	var toolCalls []ToolCall
	for _, tc := range parsed.Choices[0].Message.ToolCalls {
		if strings.TrimSpace(tc.Function.Name) != "" {
			toolCalls = append(toolCalls, ToolCall{
				ID:        tc.ID,
				Name:      strings.TrimSpace(tc.Function.Name),
				Arguments: ParseRawToolArguments(tc.Function.Arguments),
				RawArgs:   tc.Function.Arguments,
			})
		}
	}

	outContent := strings.TrimSpace(parsed.Choices[0].Message.Content)
	if outContent == "" && len(toolCalls) == 0 {
		outContent = strings.TrimSpace(parsed.Choices[0].Message.ReasoningContent)
	}
	tokens := parsed.Usage.TotalTokens
	if tokens == 0 {
		charSum := len(outContent)
		for _, m := range cleanMsgs {
			encoded, _ := json.Marshal(m)
			charSum += len(encoded)
		}
		tokens = charSum / 4
	}
	return Response{
		Content:      outContent,
		Reasoning:    strings.TrimSpace(parsed.Choices[0].Message.ReasoningContent),
		ToolCalls:    toolCalls,
		TokensUsed:   tokens,
		ProviderUsed: c.Provider,
		ModelUsed:    c.Model,
	}, nil
}

func (c *Client) chatAnthropicHistory(ctx context.Context, messages []Message) (Response, error) {
	var systemParts []string
	if err := ValidateToolHistory(messages); err != nil {
		return Response{}, err
	}
	var convo []Message
	for _, m := range messages {
		if m.Role == "system" {
			systemParts = append(systemParts, m.Content)
		} else {
			convo = append(convo, m)
		}
	}

	payload := map[string]any{
		"model":      c.Model,
		"max_tokens": 3072,
		"system":     strings.Join(systemParts, "\n\n"),
		"messages":   anthropicMessages(convo),
	}
	if c.maxOutputTokens > 0 {
		payload["max_tokens"] = c.maxOutputTokens
	}
	if len(c.ToolSpecs) > 0 {
		payload["tools"] = anthropicToolsPayload(c.ToolSpecs)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return Response{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/messages", bytes.NewReader(body))
	if err != nil {
		return Response{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", c.APIKey)
	req.Header.Set("anthropic-version", "2023-06-01")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Response{}, fmt.Errorf("anthropic request: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return Response{}, err
	}
	if resp.StatusCode >= 300 {
		return Response{}, &httpStatusError{code: resp.StatusCode, body: string(raw), retryAfter: resp.Header.Get("Retry-After")}
	}

	var parsed struct {
		Content []struct {
			Type  string         `json:"type"`
			Text  string         `json:"text"`
			ID    string         `json:"id"`
			Name  string         `json:"name"`
			Input map[string]any `json:"input"`
		} `json:"content"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return Response{}, err
	}
	var out strings.Builder
	var toolCalls []ToolCall
	for _, block := range parsed.Content {
		if block.Type == "tool_use" && strings.TrimSpace(block.Name) != "" {
			args := block.Input
			if args == nil {
				args = map[string]any{}
			}
			toolCalls = append(toolCalls, ToolCall{ID: block.ID, Name: block.Name, Arguments: args})
		} else if block.Text != "" {
			out.WriteString(block.Text)
		}
	}
	return Response{
		Content:      out.String(),
		ToolCalls:    toolCalls,
		TokensUsed:   parsed.Usage.InputTokens + parsed.Usage.OutputTokens,
		ProviderUsed: "anthropic",
		ModelUsed:    c.Model,
	}, nil
}

// readOpenAISSEStream consumes an OpenAI/NVIDIA SSE stream ("data: {...}") incrementally,
// preventing header-wait timeouts on large reasoning models while collecting content, reasoning, and token usage.
func readOpenAISSEStream(r io.Reader) (content string, reasoning string, totalTokens int, err error) {
	c, rs, _, tok, e := readOpenAISSEStreamWithTools(r)
	return c, rs, tok, e
}

func readOpenAISSEStreamWithTools(r io.Reader) (content string, reasoning string, toolCalls []ToolCall, totalTokens int, err error) {
	scanner := bufio.NewScanner(r)
	buf := make([]byte, 0, 64*1024)
	scanner.Buffer(buf, 1024*1024)

	var contentBuf, reasoningBuf strings.Builder
	type partialTool struct {
		id   string
		name string
		args strings.Builder
	}
	toolMap := map[int]*partialTool{}
	var toolOrder []int
	completed := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			completed = true
			break
		}
		var chunk struct {
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
			Choices []struct {
				FinishReason *string `json:"finish_reason"`
				Delta        struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
					ToolCalls        []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
			Usage struct {
				TotalTokens int `json:"total_tokens"`
			} `json:"usage"`
		}
		if uErr := json.Unmarshal([]byte(data), &chunk); uErr != nil {
			continue
		}
		if chunk.Error != nil {
			return contentBuf.String(), reasoningBuf.String(), nil, totalTokens, errStreamFailure
		}
		if chunk.Usage.TotalTokens > 0 {
			totalTokens = chunk.Usage.TotalTokens
		}
		if len(chunk.Choices) > 0 {
			if reason := chunk.Choices[0].FinishReason; reason != nil && *reason != "" {
				completed = true
			}
			if chunk.Choices[0].Delta.Content != "" {
				contentBuf.WriteString(chunk.Choices[0].Delta.Content)
			}
			if chunk.Choices[0].Delta.ReasoningContent != "" {
				reasoningBuf.WriteString(chunk.Choices[0].Delta.ReasoningContent)
			}
			for _, tc := range chunk.Choices[0].Delta.ToolCalls {
				pt, ok := toolMap[tc.Index]
				if !ok {
					pt = &partialTool{}
					toolMap[tc.Index] = pt
					toolOrder = append(toolOrder, tc.Index)
				}
				if tc.ID != "" {
					pt.id = tc.ID
				}
				if tc.Function.Name != "" {
					pt.name += tc.Function.Name
				}
				if tc.Function.Arguments != "" {
					pt.args.WriteString(tc.Function.Arguments)
				}
			}
		}
	}
	if sErr := scanner.Err(); sErr != nil {
		return contentBuf.String(), reasoningBuf.String(), nil, totalTokens, sErr
	}
	if !completed {
		return contentBuf.String(), reasoningBuf.String(), nil, totalTokens, io.ErrUnexpectedEOF
	}
	for _, idx := range toolOrder {
		pt := toolMap[idx]
		if strings.TrimSpace(pt.name) != "" {
			rawArgs := pt.args.String()
			toolCalls = append(toolCalls, ToolCall{
				ID:        pt.id,
				Name:      strings.TrimSpace(pt.name),
				Arguments: ParseRawToolArguments(rawArgs),
				RawArgs:   rawArgs,
			})
		}
	}
	return contentBuf.String(), reasoningBuf.String(), toolCalls, totalTokens, nil
}
