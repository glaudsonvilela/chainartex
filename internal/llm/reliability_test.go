package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testClient(url string) *Client {
	c := NewClient("openai", url, "fixture-key", "primary")
	c.retryDelay = time.Millisecond
	return c
}

func TestActiveStreamOutlivesInactivityWindow(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i := 0; i < 12; i++ {
			fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"x"}}]}`)
			w.(http.Flusher).Flush()
			time.Sleep(20 * time.Millisecond)
		}
		fmt.Fprintln(w, "data: [DONE]")
	}))
	defer server.Close()
	c := testClient(server.URL)
	c.HTTP = newStreamHTTPClient(time.Second, 120*time.Millisecond)
	var statuses []RequestStatus
	c.OnStatus = func(s RequestStatus) { statuses = append(statuses, s) }
	start := time.Now()
	resp, err := c.Chat(context.Background(), "fixture", "fixture")
	if err != nil || resp.Content != strings.Repeat("x", 12) || time.Since(start) < 240*time.Millisecond {
		t.Fatalf("active response cancelled or damaged: %+v %v", resp, err)
	}
	if statuses[len(statuses)-1].Stage != "succeeded" || statuses[len(statuses)-1].Attempt != 1 {
		t.Fatalf("unexpected terminal state: %+v", statuses)
	}
	if c.HTTP.Timeout != 0 || statuses[len(statuses)-1].LastActivityAt.IsZero() {
		t.Fatal("wall clock cutoff or missing progress")
	}
}

func TestIdleStreamCancelsAndSharesFallbackBudget(t *testing.T) {
	var mu sync.Mutex
	var models []string
	var cancelled atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		models = append(models, req.Model)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"partial"}}]}`)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		cancelled.Add(1)
	}))
	c := testClient(server.URL)
	c.HTTP = newStreamHTTPClient(time.Second, 35*time.Millisecond)
	c.FallbackModels = []string{"primary", "secondary", "tertiary", "must-not-run"}
	var statuses []RequestStatus
	c.OnStatus = func(s RequestStatus) { statuses = append(statuses, s) }
	resp, err := c.Chat(context.Background(), "fixture", "fixture")
	server.Close()
	if !errors.Is(err, ErrResponseIdle) || resp.Content != "" {
		t.Fatalf("idle stream accepted partial reply: %+v %v", resp, err)
	}
	if !reflect.DeepEqual(models, []string{"primary", "secondary", "tertiary"}) || cancelled.Load() != 3 {
		t.Fatalf("unbounded attempts or unclosed requests: %v, %d", models, cancelled.Load())
	}
	last := statuses[len(statuses)-1]
	if last.Stage != "failed" || last.Attempt != MaxAttempts || last.Model != "tertiary" || last.Reason != "idle_timeout" {
		t.Fatalf("wrong failure metadata: %+v", last)
	}
	var retryModels []string
	for _, s := range statuses {
		if s.Stage == "retrying" {
			retryModels = append(retryModels, s.Model)
		}
		if s.ID != last.ID {
			t.Fatal("retry changed request identity")
		}
	}
	if !reflect.DeepEqual(retryModels, []string{"secondary", "tertiary"}) {
		t.Fatal(retryModels)
	}
}

func TestHeaderTimeoutIsRetryable(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		calls.Add(1)
		<-r.Context().Done()
	}))
	defer server.Close()
	c := testClient(server.URL)
	c.HTTP = newStreamHTTPClient(25*time.Millisecond, time.Second)
	_, err := c.Chat(context.Background(), "fixture", "fixture")
	if err == nil || calls.Load() != MaxAttempts {
		t.Fatalf("calls=%d error=%v", calls.Load(), err)
	}
}

func TestHTTPRetryClassification(t *testing.T) {
	for _, code := range []int{400, 401, 403, 413, 429, 502, 503, 504} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				http.Error(w, "fixture failure", code)
			}))
			defer server.Close()
			c := testClient(server.URL)
			c.FallbackModels = []string{"secondary", "tertiary"}
			_, err := c.Chat(context.Background(), "fixture", "fixture")
			want := int32(1)
			if code == 429 || code >= 500 {
				want = MaxAttempts
			}
			if err == nil || calls.Load() != want {
				t.Fatalf("calls=%d want=%d err=%v", calls.Load(), want, err)
			}
		})
	}
}

func TestCancellationStopsRetryWaitAndBody(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprint(streaming), func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				calls.Add(1)
				if !streaming {
					http.Error(w, "fixture", 503)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"partial"}}]}`)
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}))
			defer server.Close()
			c := testClient(server.URL)
			c.retryDelay = time.Minute
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var last RequestStatus
			c.OnStatus = func(s RequestStatus) {
				last = s
				if s.Stage == "retrying" || s.Stage == "receiving" {
					cancel()
				}
			}
			start := time.Now()
			_, err := c.Chat(ctx, "fixture", "fixture")
			if !errors.Is(err, context.Canceled) || calls.Load() != 1 || last.Stage != "cancelled" || time.Since(start) > time.Second {
				t.Fatalf("cancellation ignored: calls=%d last=%+v err=%v", calls.Load(), last, err)
			}
		})
	}
}

func TestSSERequiresCompletionAndRejectsProviderError(t *testing.T) {
	for _, stream := range []string{
		`data: {"choices":[{"delta":{"content":"partial"}}]}`,
		`data: {"error":{"message":"fixture failure"}}`,
	} {
		if _, _, _, err := readOpenAISSEStream(strings.NewReader(stream)); err == nil {
			t.Fatal("accepted incomplete stream")
		}
	}
	stream := "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n"
	if content, _, _, err := readOpenAISSEStream(strings.NewReader(stream)); err != nil || content != "ok" {
		t.Fatal(content, err)
	}
}

func TestFallbackSuccessReportsActualModel(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			http.Error(w, "fixture", 503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"OK"}}]}`)
	}))
	defer server.Close()
	c := testClient(server.URL)
	c.FallbackModels = []string{"secondary"}
	var last RequestStatus
	c.OnStatus = func(s RequestStatus) { last = s }
	resp, err := c.Chat(context.Background(), "fixture", "fixture")
	if err != nil || resp.Content != "OK" || last.Model != "secondary" || last.Attempt != 2 || last.Stage != "succeeded" {
		t.Fatalf("fallback: %+v %+v %v", resp, last, err)
	}
}
