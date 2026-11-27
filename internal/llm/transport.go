package llm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"
)

var ErrResponseIdle = errors.New("LLM response inactive beyond idle timeout")

// The header deadline ends when headers arrive. Body reads then have their own
// inactivity deadline; a healthy long stream has no wall-clock cutoff.
func newStreamHTTPClient(headerTimeout, idleTimeout time.Duration) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = headerTimeout
	return &http.Client{Transport: &idleTransport{base: tr, timeout: idleTimeout}}
}

type idleTransport struct {
	base    http.RoundTripper
	timeout time.Duration
}

func (t *idleTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancel(req.Context())
	resp, err := t.base.RoundTrip(req.Clone(ctx))
	if err != nil {
		cancel()
		return nil, err
	}
	body := &idleBody{ReadCloser: resp.Body, cancel: cancel, ctx: ctx,
		timeout: t.timeout, lastRead: time.Now(), report: resp.StatusCode < 300}
	body.mu.Lock()
	body.timer = time.AfterFunc(t.timeout, body.expire)
	body.mu.Unlock()
	resp.Body = body
	return resp, nil
}

func (t *idleTransport) CloseIdleConnections() {
	if tr, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		tr.CloseIdleConnections()
	}
}

type idleBody struct {
	io.ReadCloser
	mu       sync.Mutex
	cancel   context.CancelFunc
	ctx      context.Context
	timer    *time.Timer
	timeout  time.Duration
	lastRead time.Time
	closed   bool
	expired  bool
	report   bool
}

func (b *idleBody) expire() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	if remaining := b.timeout - time.Since(b.lastRead); remaining > 0 {
		b.timer.Reset(remaining)
		return
	}
	b.expired = true
	b.cancel() // Cancels a blocked network Read without spawning a read goroutine.
}

func (b *idleBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.expired {
		return n, ErrResponseIdle
	}
	if n > 0 && !b.closed {
		b.lastRead = time.Now()
		b.timer.Reset(b.timeout)
		if b.report {
			notifyReceived(b.ctx)
		}
	}
	return n, err
}

func (b *idleBody) Close() error {
	b.mu.Lock()
	b.closed = true
	b.timer.Stop()
	b.cancel()
	b.mu.Unlock()
	return b.ReadCloser.Close()
}
