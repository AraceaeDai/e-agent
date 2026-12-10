package openai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func TestClientRetryAndRetryAfter(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		switch n {
		case 1:
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, `{"error":{"message":"rate limited"}}`)
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprint(w, `{"error":{"message":"backend busy"}}`)
		default:
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"recovered"}}]}`)
		}
	}))
	defer srv.Close()

	c := NewClient(Config{
		APIKey:     "sk-test-secret",
		Model:      "demo",
		BaseURL:    srv.URL,
		MaxRetries: 2,
		RetryBase:  time.Millisecond,
	})
	m, err := c.Online(context.Background(), model.Request{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if m.Text != "recovered" || attempts.Load() != 3 {
		t.Fatalf("got text=%q attempts=%d", m.Text, attempts.Load())
	}
}

func TestClientRetryRespectsContextCancel(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.Header().Set("Retry-After", "10")
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"error":{"message":"slow down"}}`)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	c := NewClient(Config{
		APIKey:     "sk-test-secret",
		Model:      "demo",
		BaseURL:    srv.URL,
		MaxRetries: 2,
		RetryBase:  time.Second,
	})
	_, err := c.Online(ctx, model.Request{})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded, got %v", err)
	}
	if attempts.Load() != 1 {
		t.Fatalf("expected 1 attempt before cancel, got %d", attempts.Load())
	}
}

func TestRedactedErrorMessages(t *testing.T) {
	key := "sk-super-secret-999"
	longTail := strings.Repeat("你", 300)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprintf(w, `{"error":{"message":"invalid key %s %s"}}`, key, longTail)
	}))
	defer srv.Close()

	c := NewClient(Config{
		APIKey:     key,
		Model:      "demo",
		BaseURL:    srv.URL,
		MaxRetries: -1,
	})
	_, err := c.Online(context.Background(), model.Request{})
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	if strings.Contains(msg, key) {
		t.Fatalf("API key leaked in error: %s", msg)
	}
	if !strings.Contains(msg, "model HTTP 401:") || !strings.Contains(msg, "[redacted]") || !strings.HasSuffix(msg, " [truncated]") {
		t.Fatalf("unexpected error format: %s", msg)
	}
}

func TestWindowLimitDetectionVariants(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{name: "code context_length_exceeded", body: `{"error":{"code":"context_length_exceeded","message":"too long"}}`},
		{name: "type context_length_exceeded", body: `{"error":{"type":"context_length_exceeded","message":"bad"}}`},
		{name: "message maximum context length", body: `{"error":{"code":"invalid_request_error","message":"This model's maximum context length is 8192 tokens."}}`},
		{name: "message too many tokens", body: `{"error":{"code":400,"message":"Request has too many tokens for model"}}`},
		{name: "message prompt is too long", body: `{"error":{"message":"prompt is too long: 210000 tokens > 200000 maximum"}}`},
		{name: "message context window limit", body: `{"error":{"message":"Input exceeds the context window limit"}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, tc.body)
			}))
			defer srv.Close()
			c := NewClient(Config{APIKey: "sk-test-key", Model: "m", BaseURL: srv.URL, MaxRetries: -1})
			_, err := c.Online(context.Background(), model.Request{})
			if !errors.Is(err, model.ErrWindow) {
				t.Fatalf("expected ErrWindow, got %v", err)
			}
		})
	}
}

func TestStreamEmptyChoicesAndFinishReasons(t *testing.T) {
	t.Run("empty choices metadata chunks allowed", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, s := range []string{
				`{"id":"cmpl-1","choices":[]}`,
				`{"choices":[{"delta":{"role":"assistant","content":"hello"}}]}`,
				`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
				`{"choices":[],"system_fingerprint":"fp_1"}`,
				`[DONE]`,
			} {
				fmt.Fprintf(w, "data: %s\n\n", s)
			}
		}))
		defer srv.Close()
		c := NewClient(Config{APIKey: "sk-test-key", Model: "m", BaseURL: srv.URL, IncludeUsage: true})
		m, err := c.Stream(context.Background(), model.Request{}, nil)
		if err != nil || m.Text != "hello" {
			t.Fatalf("got m=%+v err=%v", m, err)
		}
	})

	for _, reason := range []string{"length", "content_filter"} {
		t.Run("finish_reason_"+reason, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"},\"finish_reason\":%q}]}\n\n", reason)
				fmt.Fprint(w, "data: [DONE]\n\n")
			}))
			defer srv.Close()
			c := NewClient(Config{APIKey: "sk-test-key", Model: "m", BaseURL: srv.URL})
			m, err := c.Stream(context.Background(), model.Request{}, nil)
			if err == nil || !strings.Contains(err.Error(), reason) || m.Text != "" || len(m.Calls) > 0 {
				t.Fatalf("expected clear error mentioning %s and empty message; got m=%+v err=%v", reason, m, err)
			}
		})
	}
}

func TestIncludeUsageFalseAndEnv(t *testing.T) {
	var seenStreamOpts bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
			t.Errorf("decode body: %v", err)
		}
		_, seenStreamOpts = raw["stream_options"]
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()

	c := NewClient(Config{APIKey: "sk-test-key", Model: "m", BaseURL: srv.URL, IncludeUsage: false})
	m, err := c.Stream(context.Background(), model.Request{}, nil)
	if err != nil || m.Text != "ok" {
		t.Fatalf("got m=%+v err=%v", m, err)
	}
	if seenStreamOpts {
		t.Fatal("expected stream_options omitted when IncludeUsage=false")
	}

	t.Setenv("OPENAI_API_KEY", "sk-test-key")
	t.Setenv("OPENAI_MODEL", "m")
	t.Setenv("OPENAI_BASE_URL", srv.URL)
	t.Setenv("EAGENT_STREAM_USAGE", "0")
	cfg := ConfigFromEnv()
	if cfg.IncludeUsage {
		t.Fatal("expected IncludeUsage=false when EAGENT_STREAM_USAGE=0")
	}
	m, err = Stream(context.Background(), model.Request{}, nil)
	if err != nil || m.Text != "ok" || seenStreamOpts {
		t.Fatalf("got m=%+v err=%v seenStreamOpts=%v", m, err, seenStreamOpts)
	}
}
