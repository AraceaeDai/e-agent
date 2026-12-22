package native

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func toolRequest() model.Request {
	return model.Request{Messages: []model.Message{{Role: "system", Text: "rules"}, {Role: "user", Text: "work"}}, Tools: []object{{"type": "function", "function": object{"name": "read_file", "description": "read", "parameters": object{"type": "object"}}}}}
}
func sse(w http.ResponseWriter, events ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, e := range events {
		fmt.Fprintf(w, "data: %s\n\n", e)
	}
}
func TestProvidersToolRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		provider, path, header, key, schema, result string
		events                                      []string
	}{
		{"responses", "/responses", "Authorization", "Bearer test-key", "parameters", "function_call_output", []string{
			`{"type":"response.output_text.delta","delta":"ok"}`,
			`{"type":"response.completed","response":{"status":"completed","output":[{"type":"message","content":[{"text":"ok"}]},{"type":"function_call","call_id":"a","name":"read_file","arguments":"{}"}],"usage":{"input_tokens":11,"output_tokens":2,"total_tokens":13}}}`,
		}},
		{"anthropic", "/messages", "x-api-key", "test-key", "input_schema", "tool_result", []string{
			`{"type":"message_start","message":{"usage":{"input_tokens":11}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"a","name":"read_file","input":{}}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{"}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"}"}}`,
			`{"type":"content_block_stop","index":1}`,
			`{"type":"message_delta","usage":{"output_tokens":2},"delta":{"stop_reason":"tool_use"}}`,
			`{"type":"message_stop"}`,
		}},
		{"gemini", "/models/test:streamGenerateContent?alt=sse", "x-goog-api-key", "test-key", "parametersJsonSchema", "functionResponse", []string{
			`{"candidates":[{"content":{"parts":[{"text":"ok"}]}}]}`,
			`{"candidates":[{"content":{"parts":[{"functionCall":{"name":"read_file","args":{}},"thoughtSignature":"signature"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":11,"candidatesTokenCount":2,"totalTokenCount":13}}`,
		}},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				data, _ := io.ReadAll(r.Body)
				body := string(data)
				if r.RequestURI != tc.path || r.Header.Get(tc.header) != tc.key || !strings.Contains(body, tc.schema) || !strings.Contains(body, "rules") || strings.Contains(body, "test-key") {
					t.Errorf("bad request %s %s", r.RequestURI, body)
				}
				if strings.Contains(body, "tool reply") && (!strings.Contains(body, tc.result) || tc.provider == "gemini" && !strings.Contains(body, `"thoughtSignature":"signature"`)) {
					t.Errorf("bad replay: %s", body)
				}
				sse(w, tc.events...)
			}))
			defer server.Close()
			c := Client{Provider: tc.provider, Model: "test", Key: "test-key", BaseURL: server.URL}
			q := toolRequest()
			var text string
			m, err := c.Stream(t.Context(), q, func(d model.Delta) { text += d.Text })
			if err != nil || text != "ok" || m.Text != "ok" || m.Usage == nil || m.Usage.TotalTokens != 13 || len(m.Calls) != 1 || m.Calls[0].Fn.Arguments != "{}" {
				t.Fatalf("%+v %v %q", m, err, text)
			}
			q.Messages = append(q.Messages, m, model.Message{ID: m.Calls[0].ID, Role: "tool", Text: "tool reply"})
			if _, err := c.Online(t.Context(), q); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestStreamProtection(t *testing.T) {
	for _, tc := range []struct {
		end string
		ok  bool
	}{
		{`{"type":"response.completed","response":{"status":"completed","output":[{"type":"message","content":[{"text":"test-key"}]}]}}`, true},
		{`{"type":"response.completed","response":{"status":"completed","output":[{"type":"function_call","name":"read_file","call_id":"x","arguments":"{\"path\":\"test-key\"}"}]}}`, false},
		{`{"type":"response.incomplete"}`, false},
		{`{"type":"response.output_item.done","item":{"type":"function_call","name":"read_file"}}`, false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sse(w, `{"type":"response.output_text.delta","delta":"test-"}`, `{"type":"response.output_text.delta","delta":"key"}`, tc.end)
		}))
		c := Client{Provider: "responses", Key: "test-key", Model: "test", BaseURL: server.URL}
		var text string
		m, err := c.Stream(t.Context(), toolRequest(), func(d model.Delta) { text += d.Text })
		server.Close()
		if strings.Contains(text, "test-key") || (err == nil) != tc.ok || m.Usage != nil || len(m.Calls) > 0 || tc.ok && m.Text != "[redacted]" || !tc.ok && m.Text != "" {
			t.Fatalf("unsafe %q %+v %v", text, m, err)
		}
	}
}
func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sse(w, `{"type":"response.output_text.delta","delta":"partial"}`)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	c := Client{Provider: "responses", Key: "test-key", Model: "test", BaseURL: server.URL}
	m, err := c.Stream(ctx, toolRequest(), func(d model.Delta) { cancel() })
	if !errors.Is(err, context.Canceled) || m.Text != "" {
		t.Fatalf("%+v %v", m, err)
	}
}
