package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"strings"

	norma "github.com/Autumn-27/norma/llm"
	"github.com/google/uuid"
)

// NormaProvider keeps the host's inference boundary (including provider routing
// and budget accounting) while delegating the tool/session loop to Norma.
// LegacyActions supports bounded role adapters during migration from action JSON.
type NormaProvider struct {
	Client   *Client
	Before   func(context.Context) error
	After    func(Response) error
	Finished func() bool

	Infer         func(context.Context, []Message) (Response, error)
	LegacyActions bool
}

func (p *NormaProvider) Stream(context.Context, norma.CompletionRequest) iter.Seq2[norma.StreamEvent, error] {
	return func(yield func(norma.StreamEvent, error) bool) {
		yield(norma.StreamEvent{}, fmt.Errorf("Norma bridge requires NonStreaming"))
	}
}
func (p *NormaProvider) Complete(ctx context.Context, req norma.CompletionRequest) (norma.Message, string, norma.Usage, error) {
	if p.Finished != nil && p.Finished() {
		return norma.Message{Role: norma.RoleAssistant, Content: []norma.ContentBlock{norma.TextBlock("Local task settled.")}}, "end_turn", norma.Usage{}, nil
	}
	if p.Before != nil {
		if err := p.Before(ctx); err != nil {
			return norma.Message{}, "", norma.Usage{}, err
		}
	}
	messages := NormaHistory(req)
	var response Response
	var err error
	if p.Infer != nil {
		response, err = p.Infer(ctx, messages)
	} else if p.Client != nil {
		client := p.Client.WithoutTools()
		for _, spec := range req.Tools {
			client.ToolSpecs = append(client.ToolSpecs, ToolSpec{Name: spec.Name, Description: spec.Description, Parameters: spec.InputSchema})
		}
		response, err = client.ChatHistory(ctx, messages)
	} else {
		err = fmt.Errorf("inference provider missing")
	}
	if p.After != nil {
		if afterErr := p.After(response); err == nil {
			err = afterErr
		}
	}
	// The legacy host reports total tokens only. Do not fabricate input/output splits.
	usage := norma.Usage{}
	if err != nil {
		return norma.Message{}, "", usage, err
	}
	calls := response.ToolCalls
	if len(calls) == 0 && p.LegacyActions {
		var action struct {
			Action string         `json:"action"`
			Args   map[string]any `json:"args"`
		}
		if json.Unmarshal([]byte(response.Content), &action) == nil && action.Action != "" {
			calls = []ToolCall{{Name: action.Action, Arguments: action.Args}}
		}
	}
	result := norma.Message{Role: norma.RoleAssistant}
	if len(calls) == 0 {
		result.Content = []norma.ContentBlock{norma.TextBlock(response.Content)}
		return result, "end_turn", usage, nil
	}
	if len(calls) > 4 {
		return norma.Message{}, "", usage, fmt.Errorf("tool batch exceeds four calls; none executed")
	}
	seen := map[string]bool{}
	for _, call := range calls {
		if strings.TrimSpace(call.Name) == "" {
			return norma.Message{}, "", usage, fmt.Errorf("empty tool name")
		}
		id := call.ID
		if id == "" {
			id = "host_" + uuid.NewString()
		}
		if seen[id] {
			return norma.Message{}, "", usage, fmt.Errorf("duplicate tool ID")
		}
		seen[id] = true
		raw := []byte(call.RawArgs)
		if len(raw) == 0 {
			if call.Arguments == nil {
				call.Arguments = map[string]any{}
			}
			raw, err = json.Marshal(call.Arguments)
			if err != nil {
				return norma.Message{}, "", usage, err
			}
		}
		result.Content = append(result.Content, norma.ContentBlock{Type: norma.BlockToolUse, ID: id, Name: call.Name, Input: raw})
	}
	return result, "tool_use", usage, nil
}

// NormaHistory preserves native pairs instead of flattening observations into
// user instructions. Tool data stays in the tool role at the host boundary.
func NormaHistory(req norma.CompletionRequest) []Message {
	out := []Message{{Role: "system", Content: strings.Join(req.System, "\n\n")}}
	for _, m := range req.Messages {
		message := Message{Role: string(m.Role)}
		var results []Message
		for _, b := range m.Content {
			switch b.Type {
			case norma.BlockText:
				message.Content += b.Text
			case norma.BlockToolUse:
				message.ToolCalls = append(message.ToolCalls, ToolCall{ID: b.ID, Name: b.Name, RawArgs: string(b.Input), Arguments: ParseRawToolArguments(string(b.Input))})
			case norma.BlockToolResult:
				var parts []string
				for _, part := range b.Content {
					if part.Type == norma.BlockText {
						parts = append(parts, part.Text)
					}
				}
				results = append(results, Message{Role: "tool", ToolCallID: b.ToolUseID, IsError: b.IsError, Content: strings.Join(parts, "\n")})
			}
		}
		// Tool results precede any independent user text in the same SDK message.
		out = append(out, results...)
		if message.Content != "" || len(message.ToolCalls) > 0 {
			out = append(out, message)
		}
	}
	return out
}

// Host total usage is accounted by its guard, not a fabricated SDK split.
func (*NormaProvider) KnownUsageBreakdown() bool { return false }
