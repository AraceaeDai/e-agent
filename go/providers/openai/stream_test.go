package openai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func serve(t *testing.T, h http.HandlerFunc) {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	t.Setenv("OPENAI_BASE_URL", s.URL)
	t.Setenv("OPENAI_MODEL", "demo")
	t.Setenv("OPENAI_API_KEY", "secret")
}
func TestStreaming(t *testing.T) {
	received := make(chan struct{})
	serve(t, func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Stream  bool
			Options struct {
				Usage bool `json:"include_usage"`
			} `json:"stream_options"`
		}
		if json.NewDecoder(r.Body).Decode(&q) != nil || !q.Stream || !q.Options.Usage {
			t.Error("missing streaming flags")
		}
		fmt.Fprint(w, ": ping\r\n\r\ndata: {\"choices\":\r\ndata: [{\"delta\":{\"content\":\"你好sec\"}}]}\r\n\r\n")
		w.(http.Flusher).Flush()
		select {
		case <-received:
		case <-time.After(2 * time.Second):
			t.Error("callback delayed")
		}
		for _, s := range []string{
			`{"choices":[{"delta":{"content":"ret","tool_calls":[{"index":1,"id":"b","function":{"name":"read","arguments":"{"}},{"index":0,"id":"a","function":{"name":"find","arguments":"{}"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":1,"function":{"arguments":"}"}}]},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":4,"completion_tokens":2,"total_tokens":6}}`, "[DONE]"} {
			fmt.Fprintf(w, "data: %s\n\n", s)
		}
	})
	var text, args string
	m, err := Stream(context.Background(), model.Request{}, func(d model.Delta) {
		if text == "" && d.Text != "" {
			close(received)
		}
		text += d.Text
		if d.Index == 1 {
			args += d.Arguments
		}
	})
	if err != nil || text != "你好[redacted]" || m.Text != text || args != "{}" || len(m.Calls) != 2 || m.Calls[0].ID != "a" || m.Calls[1].Fn.Arguments != "{}" || m.Usage == nil || m.Usage.TotalTokens != 6 {
		t.Fatal(m, err, text, args)
	}
}
func TestRejectPartial(t *testing.T) {
	for _, body := range []string{
		`{"choices":[{"delta":{"content":"partial"},"finish_reason":"stop"}]}`,
		`{"choices":[{"delta":{"content":"partial"},"finish_reason":"length"}]}` + "\n\ndata: [DONE]",
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"x","arguments":"{"}}]},"finish_reason":"tool_calls"}]}` + "\n\ndata: [DONE]",
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"sec"}}]}}]}` + "\n\ndata: " + `{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"ret","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}` + "\n\ndata: [DONE]",
		`{"error":{"message":"secret"}}`,
	} {
		t.Run("invalid", func(t *testing.T) {
			serve(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, "data: %s\n\n", body) })
			var names string
			m, err := Stream(context.Background(), model.Request{}, func(d model.Delta) { names += d.Tool })
			if err == nil || strings.Contains(err.Error()+names, "secret") || m.Text != "" || len(m.Calls) > 0 {
				t.Fatal(m, err, names)
			}
		})
	}
}
func TestCancelStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	serve(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"go\"}}]}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	_, err := Stream(ctx, model.Request{}, func(model.Delta) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestOnlineUsage(t *testing.T) {
	serve(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`)
	})
	m, err := Online(context.Background(), model.Request{})
	if err != nil || m.Usage == nil || m.Usage.InputTokens != 3 || m.Usage.OutputTokens != 1 {
		t.Fatal(m, err)
	}
	saved, _ := json.Marshal(m)
	request, _ := json.Marshal(model.Request{Messages: []model.Message{m}})
	if !strings.Contains(string(saved), "usage") || strings.Contains(string(request), "usage") {
		t.Fatal(string(saved), string(request))
	}
}

func TestStreamReasoningAndCacheUsage(t *testing.T) {
	t.Run("cross-chunk reasoning redaction and openai usage details", func(t *testing.T) {
		serve(t, func(w http.ResponseWriter, r *http.Request) {
			for _, s := range []string{
				`{"choices":[{"delta":{"role":"assistant","reasoning_content":"plan: sec"}}]}`,
				`{"choices":[{"delta":{"reasoning_content":"ret and sec"}}]}`,
				`{"choices":[{"delta":{"content":"done"}}]}`,
				`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
				`{"choices":[],"usage":{"prompt_tokens":80,"completion_tokens":30,"total_tokens":110,"prompt_tokens_details":{"cached_tokens":60},"completion_tokens_details":{"reasoning_tokens":20}}}`,
				`[DONE]`,
			} {
				fmt.Fprintf(w, "data: %s\n\n", s)
			}
		})

		var streamedReasoning, streamedText string
		m, err := Stream(context.Background(), model.Request{}, func(d model.Delta) {
			streamedReasoning += d.Reasoning
			streamedText += d.Text
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		wantReasoning := "plan: [redacted] and sec"
		if streamedReasoning != wantReasoning || m.Reasoning != wantReasoning {
			t.Fatalf("got streamed=%q msg=%q, want %q", streamedReasoning, m.Reasoning, wantReasoning)
		}
		if streamedText != "done" || m.Text != "done" {
			t.Fatalf("got text streamed=%q msg=%q", streamedText, m.Text)
		}
		if m.Usage == nil || m.Usage.CachedTokens != 60 || m.Usage.ReasoningTokens != 20 || m.Usage.TotalTokens != 110 {
			t.Fatalf("unexpected usage: %+v", m.Usage)
		}
	})

	t.Run("deepseek cache hit tokens with reasoning tool call turn", func(t *testing.T) {
		serve(t, func(w http.ResponseWriter, r *http.Request) {
			for _, s := range []string{
				`{"choices":[{"delta":{"role":"assistant","reasoning_content":"checking file"}}]}`,
				`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"read","arguments":"{\"path\":\"a\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":50,"completion_tokens":15,"total_tokens":65,"prompt_cache_hit_tokens":32,"completion_tokens_details":{"reasoning_tokens":9}}}`,
				`[DONE]`,
			} {
				fmt.Fprintf(w, "data: %s\n\n", s)
			}
		})

		var streamedReasoning string
		m, err := Stream(context.Background(), model.Request{}, func(d model.Delta) {
			streamedReasoning += d.Reasoning
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if streamedReasoning != "checking file" || m.Reasoning != "checking file" || m.Text != "" || len(m.Calls) != 1 {
			t.Fatalf("unexpected message: %+v (streamed=%q)", m, streamedReasoning)
		}
		if m.Usage == nil || m.Usage.CachedTokens != 32 || m.Usage.ReasoningTokens != 9 {
			t.Fatalf("unexpected usage: %+v", m.Usage)
		}
	})

	t.Run("reasoning without content or tool calls fails stream", func(t *testing.T) {
		serve(t, func(w http.ResponseWriter, r *http.Request) {
			for _, s := range []string{
				`{"choices":[{"delta":{"role":"assistant","reasoning_content":"only reasoning"}}]}`,
				`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
				`[DONE]`,
			} {
				fmt.Fprintf(w, "data: %s\n\n", s)
			}
		})

		if _, err := Stream(context.Background(), model.Request{}, nil); err == nil {
			t.Fatal("expected error when stream has reasoning_content but empty content and no tool calls")
		}
	})
}
