// Package native implements Responses, Anthropic Messages and Gemini generateContent.
// The wire format always uses SSE. Online buffers the same validated result as Stream.
package native

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/AraceaeDai/e-agent/go/providers/internal/stream"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

type Client struct {
	Provider, Model, Key, BaseURL, Reasoning string
}

type object = model.Args

type exchange struct {
	msg                model.Message
	emit               func(model.Delta)
	done               bool
	block              int
	finished           bool
	key                string
	content, reasoning stream.Field
}

func (x *exchange) text(t string) {
	t, _ = x.content.Append(t, x.key, false, true)
	if x.emit != nil && t != "" {
		x.emit(model.Delta{Text: t})
	}
}
func (x *exchange) thinking(t string) {
	t, _ = x.reasoning.Append(t, x.key, false, true)
	if x.emit != nil && t != "" {
		x.emit(model.Delta{Reasoning: t})
	}
}
func (x *exchange) call(id, name, args string) {
	x.msg.Calls = append(x.msg.Calls, model.Call{ID: id, Type: "function", Fn: model.Function{Name: name, Arguments: args}})
}

var invalid = errors.New("invalid or incomplete model response")

func (c Client) Online(ctx context.Context, q model.Request) (model.Message, error) {
	return c.Stream(ctx, q, nil)
}

func (c Client) Stream(ctx context.Context, q model.Request, emit func(model.Delta)) (model.Message, error) {
	var empty model.Message
	if c.Key == "" || c.Model == "" {
		return empty, fmt.Errorf("%s: configure a model and API key", c.Provider)
	}
	x := exchange{msg: model.Message{Role: "assistant"}, emit: emit, block: -1, key: c.Key}
	var body object
	var read func([]byte) error
	var path string
	headers := http.Header{}
	switch c.Provider {
	case "responses":
		path = "/responses"
		headers.Set("Authorization", "Bearer "+c.Key)
		body, read = c.responses(q), x.responseEvent
	case "anthropic":
		path = "/messages"
		headers.Set("x-api-key", c.Key)
		headers.Set("anthropic-version", "2023-06-01")
		body, read = c.anthropic(q), x.anthropicEvent
	case "gemini":
		path = "/models/" + url.PathEscape(strings.TrimPrefix(c.Model, "models/")) + ":streamGenerateContent?alt=sse"
		headers.Set("x-goog-api-key", c.Key)
		body, read = c.gemini(q), x.geminiEvent
	default:
		return empty, errors.New("unsupported provider")
	}
	data, err := json.Marshal(body)
	if err != nil {
		return empty, errors.New("invalid model request")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.BaseURL, "/")+path, bytes.NewReader(data))
	if err != nil {
		return empty, errors.New("invalid provider URL")
	}
	headers.Set("Content-Type", "application/json")
	headers.Set("Accept", "text/event-stream")
	req.Header = headers
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return empty, ctx.Err()
		}
		return empty, fmt.Errorf("%s connection failed", c.Provider)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		s := strings.ToLower(string(b))
		if resp.StatusCode == 413 || strings.Contains(s, "context_length_exceeded") || strings.Contains(s, "prompt is too long") || strings.Contains(s, "exceeds the maximum number of tokens") {
			return empty, model.ErrWindow
		}
		return empty, fmt.Errorf("%s HTTP %d: check model, credentials, request and quota", c.Provider, resp.StatusCode)
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(nil, 16<<20)
	var event []byte
	for scanner.Scan() {
		line := scanner.Bytes()
		if data, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			if len(event)+len(data) > 16<<20 {
				return empty, invalid
			}
			event = append(event, data...)
			event = append(event, '\n')
		} else if len(line) == 0 && len(event) > 0 {
			if err := read(event); err != nil {
				return empty, err
			}
			if x.done {
				break
			}
			event = nil
		}
	}
	if ctx.Err() != nil {
		return empty, ctx.Err()
	}
	if !x.done {
		return empty, invalid
	}
	tail, _ := x.content.Append("", c.Key, true, true)
	thought, _ := x.reasoning.Append("", c.Key, true, true)
	if emit != nil && (tail != "" || thought != "") {
		emit(model.Delta{Text: tail, Reasoning: thought})
	}
	if c.Provider != "responses" {
		x.msg.Text = x.content.String()
	} else {
		x.msg.Text = strings.ReplaceAll(x.msg.Text, c.Key, "[redacted]")
	}
	x.msg.Reasoning = x.reasoning.String()
	if strings.Contains(x.msg.ReasoningSignature, c.Key) {
		return empty, invalid
	}
	if strings.TrimSpace(x.msg.Text) == "" && len(x.msg.Calls) == 0 {
		return empty, invalid
	}
	seen := map[string]bool{}
	for _, call := range x.msg.Calls {
		if seen[call.ID] || strings.Contains(call.ID, c.Key) || strings.Contains(call.Fn.Name, c.Key) || strings.Contains(call.Fn.Arguments, c.Key) {
			return empty, invalid
		}
		seen[call.ID] = true
		var args object
		if call.ID == "" || call.Fn.Name == "" || json.Unmarshal([]byte(call.Fn.Arguments), &args) != nil || args == nil {
			return empty, invalid
		}
	}
	return x.msg, nil
}

func functions(q model.Request, schema string) []object {
	var out []object
	for _, t := range q.Tools {
		f, _ := t["function"].(object)
		out = append(out, object{"name": f["name"], "description": f["description"], schema: f["parameters"]})
	}
	return out
}
