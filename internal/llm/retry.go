package llm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var (
	errEmptyResponse = errors.New("LLM returned empty content")
	errStreamFailure = errors.New("LLM provider reported a stream failure")
)

type httpStatusError struct {
	code       int
	body       string
	retryAfter string
}

func (e *httpStatusError) Error() string { return fmt.Sprintf("llm status %d: %s", e.code, e.body) }

// One shared attempt budget covers network errors, HTTP retries and fallbacks.
// When cross-provider FallbackTargets are configured (e.g. OpenAI/Anthropic/Ollama
// backing up NVIDIA), they are attempted after primary provider exhaustion.
func (c *Client) chatPrepared(ctx context.Context, messages []Message) (resp Response, err error) {
	p := newProgress(c)
	ctx = context.WithValue(ctx, progressKey{}, p)

	var targets []ProviderTarget
	primaryTarget := ProviderTarget{
		Provider:        c.Provider,
		BaseURL:         c.BaseURL,
		APIKey:          c.APIKey,
		Model:           c.Model,
		ReasoningEffort: c.ReasoningEffort,
	}
	targets = append(targets, primaryTarget)
	if c.Provider != "anthropic" {
		seen := map[string]bool{c.Model: true}
		// Include backup API keys on the same provider (e.g. multiple NVIDIA NIM keys) FIRST so a 429 on key #1 immediately retries the same primary model (Kimi K3.1 Pro) on key #2!
		for _, fb := range c.FallbackTargets {
			if strings.EqualFold(fb.Provider, c.Provider) && strings.TrimSpace(fb.APIKey) != "" && fb.APIKey != c.APIKey {
				t := primaryTarget
				t.APIKey = strings.TrimSpace(fb.APIKey)
				if strings.TrimSpace(fb.Model) != "" {
					t.Model = strings.TrimSpace(fb.Model)
				}
				if strings.TrimSpace(fb.ReasoningEffort) != "" {
					t.ReasoningEffort = strings.TrimSpace(fb.ReasoningEffort)
				}
				targets = append(targets, t)
			}
		}
		for _, model := range c.FallbackModels {
			model = strings.TrimSpace(model)
			if model != "" && !seen[model] {
				t := primaryTarget
				t.Model = model
				targets = append(targets, t)
				seen[model] = true
			}
		}
	}

	attempt, model := 0, c.Model
	defer func() {
		stage, reason := "succeeded", ""
		if err != nil {
			stage, reason = "failed", errorReason(err)
		}
		if ctx.Err() != nil {
			stage, reason = "cancelled", "cancelled"
		}
		p.update(stage, model, reason, attempt, time.Time{})
	}()
	for attempt = 1; attempt <= MaxAttempts; attempt++ {
		if ctx.Err() != nil {
			return Response{}, ctx.Err()
		}
		tgt := targets[(attempt-1)%len(targets)]
		model = tgt.Model
		p.update("waiting", model, "", attempt, time.Time{})
		alt := *c
		alt.Provider = tgt.Provider
		alt.BaseURL = tgt.BaseURL
		alt.APIKey = tgt.APIKey
		alt.Model = tgt.Model
		if tgt.ReasoningEffort != "" {
			alt.ReasoningEffort = tgt.ReasoningEffort
		}
		if alt.Provider == "anthropic" {
			resp, err = alt.chatAnthropicHistory(ctx, messages)
		} else {
			resp, err = alt.chatOpenAICompatHistory(ctx, messages)
		}
		if err == nil {
			return resp, nil
		}
		if ctx.Err() != nil {
			return resp, ctx.Err()
		}
		log.Printf("[llm:%s:%s] attempt=%d/%d failed reason=%s", alt.Provider, model, attempt, MaxAttempts, errorReason(err))
		if attempt == MaxAttempts || !retryable(err) {
			break
		}
		wait := c.retryDelay
		if wait <= 0 {
			wait = time.Duration(attempt*4) * time.Second
		}
		var status *httpStatusError
		if errors.As(err, &status) {
			if sec, parseErr := strconv.Atoi(strings.TrimSpace(status.retryAfter)); parseErr == nil && sec >= 0 {
				if sec == 0 {
					wait = 5 * time.Millisecond
				} else {
					wait = time.Duration(min(sec, 30)) * time.Second
				}
			} else if when, parseErr := http.ParseTime(status.retryAfter); parseErr == nil && time.Until(when) > 0 {
				wait = min(time.Until(when), 30*time.Second)
			}
		}
		nextModel := targets[attempt%len(targets)].Model
		p.update("retrying", nextModel, errorReason(err), attempt+1, time.Now().UTC().Add(wait))
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return resp, ctx.Err()
		}
	}

	// Cross-provider failover when independent backup providers are configured
	if err != nil && !contextOverflow(err) && len(c.FallbackTargets) > 0 && ctx.Err() == nil {
		for _, fb := range c.FallbackTargets {
			if strings.EqualFold(fb.Provider, c.Provider) && fb.BaseURL == c.BaseURL {
				continue
			}
			if fb.BaseURL == "" {
				continue
			}
			attempt++
			model = fb.Provider + ":" + fb.Model
			p.update("waiting", model, "provider_failover", attempt, time.Time{})
			alt := *c
			alt.Provider = strings.ToLower(strings.TrimSpace(fb.Provider))
			alt.BaseURL = strings.TrimRight(strings.TrimSpace(fb.BaseURL), "/")
			alt.APIKey = strings.TrimSpace(fb.APIKey)
			alt.Model = strings.TrimSpace(fb.Model)
			if fb.ReasoningEffort != "" {
				alt.ReasoningEffort = fb.ReasoningEffort
			}
			var fbResp Response
			var fbErr error
			if alt.Provider == "anthropic" {
				fbResp, fbErr = alt.chatAnthropicHistory(ctx, messages)
			} else {
				fbResp, fbErr = alt.chatOpenAICompatHistory(ctx, messages)
			}
			if fbErr == nil {
				log.Printf("[llm:failover] recovered on independent provider %s/%s", alt.Provider, alt.Model)
				err = nil
				return fbResp, nil
			}
			log.Printf("[llm:failover] backup provider %s/%s failed: %v", alt.Provider, alt.Model, fbErr)
		}
	}

	return resp, fmt.Errorf("LLM failed after %d/%d attempts: %w", min(attempt, MaxAttempts), MaxAttempts, err)
}

func retryable(err error) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	var status *httpStatusError
	if errors.As(err, &status) {
		return status.code == 408 || status.code == 429 || status.code >= 500
	}
	var network net.Error
	return errors.As(err, &network) || errors.Is(err, ErrResponseIdle) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, errEmptyResponse) || errors.Is(err, errStreamFailure)
}

func errorReason(err error) string {
	if errors.Is(err, ErrResponseIdle) {
		return "idle_timeout"
	}
	var status *httpStatusError
	if errors.As(err, &status) {
		return fmt.Sprintf("http_%d", status.code)
	}
	var network net.Error
	if errors.As(err, &network) && network.Timeout() {
		return "response_timeout"
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return "incomplete_response"
	}
	if errors.Is(err, errEmptyResponse) {
		return "empty_response"
	}
	if errors.Is(err, errStreamFailure) {
		return "provider_error"
	}
	return "request_error"
}
