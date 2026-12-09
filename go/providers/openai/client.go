package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"eagent/sdk/model"
)

func Online(ctx context.Context, q model.Request) (model.Message, error) {
	return request(ctx, q, false, nil)
}

// Stream consumes a single Chat Completions SSE response.
func Stream(ctx context.Context, q model.Request, emit func(model.Delta)) (model.Message, error) {
	return request(ctx, q, true, emit)
}

type usage struct {
	Input  int `json:"prompt_tokens"`
	Output int `json:"completion_tokens"`
	Total  int `json:"total_tokens"`
}

func (u *usage) counts() *model.Usage {
	if u == nil {
		return nil
	}
	return &model.Usage{InputTokens: u.Input, OutputTokens: u.Output, TotalTokens: u.Total}
}

func request(ctx context.Context, q model.Request, stream bool, emit func(model.Delta)) (model.Message, error) {
	if q.Model == "" {
		q.Model = os.Getenv("OPENAI_MODEL")
	}
	key := os.Getenv("OPENAI_API_KEY")
	base := os.Getenv("OPENAI_BASE_URL")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	fail := func(s string) (model.Message, error) { return model.Message{}, errors.New(s) }
	if key == "" || q.Model == "" {
		return fail("set OPENAI_MODEL and OPENAI_API_KEY")
	}
	b, e := requestBody(q, base, stream)
	if e != nil {
		return fail("invalid request")
	}
	ctx, c := context.WithTimeout(ctx, 90*time.Second)
	defer c()
	r, e := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(base, "/")+"/chat/completions", bytes.NewReader(b))
	if e != nil {
		return fail("invalid endpoint")
	}
	r.Header.Set("Authorization", "Bearer "+key)
	r.Header.Set("Content-Type", "application/json")
	resp, e := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(r)
	if e != nil {
		if ctx.Err() != nil {
			return model.Message{}, ctx.Err()
		}
		return fail("model connection failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		var v struct{ Error struct{ Code string } }
		if json.NewDecoder(resp.Body).Decode(&v) == nil && v.Error.Code == "context_length_exceeded" {
			return model.Message{}, model.ErrWindow
		}
		return fail(fmt.Sprintf("model HTTP %d", resp.StatusCode))
	}
	if stream {
		return readStream(ctx, resp.Body, key, emit)
	}
	var data struct {
		Usage   *usage
		Choices []struct{ Message model.Message }
	}
	if json.NewDecoder(resp.Body).Decode(&data) != nil || len(data.Choices) == 0 {
		return fail("invalid response")
	}
	m := data.Choices[0].Message
	m.Usage = data.Usage.counts()
	for _, call := range m.Calls {
		if strings.Contains(call.ID, key) || strings.Contains(call.Fn.Name, key) || strings.Contains(call.Fn.Arguments, key) || strings.Contains(call.Type, key) {
			return fail("unsafe tool fields")
		}
	}
	if m.Role != "assistant" || (strings.TrimSpace(m.Text) == "" && len(m.Calls) == 0) {
		return fail("empty or invalid assistant message")
	}
	m.Text = strings.ReplaceAll(m.Text, key, "[redacted]")
	return m, nil
}

// Keep provider-specific options out of the shared model protocol.
// The session does not retain reasoning content across tool calls.
func requestBody(q model.Request, base string, stream bool) ([]byte, error) {
	endpoint := strings.TrimRight(base, "/")
	deepseek := endpoint == "https://api.deepseek.com" || endpoint == "https://api.deepseek.com/v1"
	raw, err := json.Marshal(q)
	if err != nil || (!stream && !deepseek) {
		return raw, err
	}
	// Request.MarshalJSON removes local usage metadata from history.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	if deepseek {
		fields["thinking"] = json.RawMessage(`{"type":"disabled"}`)
	}
	if stream {
		fields["stream"] = json.RawMessage("true")
		fields["stream_options"] = json.RawMessage(`{"include_usage":true}`)
	}
	return json.Marshal(fields)
}
