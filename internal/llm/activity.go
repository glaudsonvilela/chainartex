package llm

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	HeaderTimeout = 3 * time.Minute
	IdleTimeout   = 3 * time.Minute
	MaxAttempts   = 3
)

// RequestStatus contains operational metadata only, never prompts or responses.
type RequestStatus struct {
	ID             string    `json:"id"`
	Provider       string    `json:"provider"`
	Model          string    `json:"model"`
	Stage          string    `json:"stage"`
	Attempt        int       `json:"attempt"`
	MaxAttempts    int       `json:"max_attempts"`
	Reason         string    `json:"reason,omitempty"`
	StartedAt      time.Time `json:"started_at"`
	AttemptAt      time.Time `json:"attempt_at"`
	LastActivityAt time.Time `json:"last_activity_at"`
	RetryAt        time.Time `json:"retry_at,omitempty"`
}

type requestProgress struct {
	mu     sync.Mutex
	status RequestStatus
	notify func(RequestStatus)
}

type progressKey struct{}

func newProgress(c *Client) *requestProgress {
	return &requestProgress{notify: c.OnStatus, status: RequestStatus{
		ID: uuid.NewString(), Provider: c.Provider, Model: c.Model,
		StartedAt: time.Now().UTC(), MaxAttempts: MaxAttempts,
	}}
}

func (p *requestProgress) update(stage, model, reason string, attempt int, retryAt time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.status.Stage, p.status.Model, p.status.Reason = stage, model, reason
	p.status.Attempt, p.status.RetryAt = attempt, retryAt
	if stage == "waiting" {
		p.status.AttemptAt = time.Now().UTC()
		p.status.LastActivityAt = time.Time{}
	}
	if p.notify != nil {
		p.notify(p.status)
	}
}

func (p *requestProgress) received() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.status.Stage = "receiving"
	p.status.LastActivityAt = time.Now().UTC()
	if p.notify != nil {
		p.notify(p.status)
	}
}

func notifyReceived(ctx context.Context) {
	if p, ok := ctx.Value(progressKey{}).(*requestProgress); ok {
		p.received()
	}
}

func ReliabilityConfig() map[string]any {
	return map[string]any{
		"header_timeout_seconds": int(HeaderTimeout.Seconds()),
		"idle_timeout_seconds":   int(IdleTimeout.Seconds()),
		"max_attempts":           MaxAttempts,
		"timeout_policy":         "inactivity",
	}
}
