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
