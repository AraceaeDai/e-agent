package openai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

func TestOnlineReasoningAndCacheUsage(t *testing.T) {
	key := "sk-secret-token"

	t.Run("openai cached_tokens and reasoning_tokens with redaction", func(t *testing.T) {
		var gotEffort string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode: %v", err)
			}
			gotEffort, _ = body["reasoning_effort"].(string)
			fmt.Fprintf(w, `{
				"choices":[{"message":{"role":"assistant","content":"answer","reasoning_content":"thought with %s"}}],
				"usage":{
					"prompt_tokens":100,
					"completion_tokens":40,
					"total_tokens":140,
					"prompt_tokens_details":{"cached_tokens":64},
					"prompt_cache_hit_tokens":12,
					"completion_tokens_details":{"reasoning_tokens":25}
				}
			}`, key)
		}))
		defer srv.Close()

		t.Setenv("OPENAI_API_KEY", key)
		t.Setenv("OPENAI_MODEL", "o3-mini")
		t.Setenv("OPENAI_BASE_URL", srv.URL)
		t.Setenv("EAGENT_REASONING", " high ")
		cfg := ConfigFromEnv()
		if cfg.Reasoning != "high" {
			t.Fatalf("expected Reasoning=high, got %q", cfg.Reasoning)
		}

		m, err := Online(context.Background(), model.Request{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if gotEffort != "high" {
			t.Fatalf("expected reasoning_effort=high, got %q", gotEffort)
		}
		if m.Reasoning != "thought with [redacted]" || strings.Contains(m.Reasoning, key) {
			t.Fatalf("unexpected reasoning: %q", m.Reasoning)
		}
		if m.Usage == nil || m.Usage.CachedTokens != 64 || m.Usage.ReasoningTokens != 25 || m.Usage.TotalTokens != 140 {
			t.Fatalf("unexpected usage: %+v", m.Usage)
		}
	})

	t.Run("deepseek prompt_cache_hit_tokens fallback and tool call with empty content", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{
				"choices":[{
					"message":{
						"role":"assistant",
						"content":"",
						"reasoning_content":"need to inspect files",
						"tool_calls":[{"id":"call_1","type":"function","function":{"name":"ls","arguments":"{}"}}]
					}
				}],
				"usage":{
					"prompt_tokens":200,
					"completion_tokens":50,
					"total_tokens":250,
					"prompt_cache_hit_tokens":128,
					"completion_tokens_details":{"reasoning_tokens":35}
				}
			}`)
		}))
		defer srv.Close()

		c := NewClient(Config{APIKey: key, Model: "deepseek-reasoner", BaseURL: srv.URL})
		m, err := c.Online(context.Background(), model.Request{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if m.Reasoning != "need to inspect files" || len(m.Calls) != 1 || m.Text != "" {
			t.Fatalf("unexpected message: %+v", m)
		}
		if m.Usage == nil || m.Usage.CachedTokens != 128 || m.Usage.ReasoningTokens != 35 {
			t.Fatalf("unexpected usage: %+v", m.Usage)
		}
	})

	t.Run("reasoning only without content or tool calls rejected", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"","reasoning_content":"only thinking"}}]}`)
		}))
		defer srv.Close()

		c := NewClient(Config{APIKey: key, Model: "deepseek-reasoner", BaseURL: srv.URL})
		if _, err := c.Online(context.Background(), model.Request{}); err == nil {
			t.Fatal("expected error for assistant turn with neither content nor tool calls")
		}
	})
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHTTP(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "secret")
	t.Setenv("OPENAI_MODEL", "demo")
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	http.DefaultTransport = transport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`)), Header: http.Header{}}, nil
	})
	m, e := Online(context.Background(), model.Request{})
	if e != nil || m.Text != "ok" {
		t.Fatal(m, e)
	}
}
