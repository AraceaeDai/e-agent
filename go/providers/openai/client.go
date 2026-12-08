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
	q.Model = os.Getenv("OPENAI_MODEL")
	key := os.Getenv("OPENAI_API_KEY")
	base := os.Getenv("OPENAI_BASE_URL")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	fail := func(s string) (model.Message, error) { return model.Message{}, errors.New(s) }
	if key == "" || q.Model == "" {
		return fail("set OPENAI_MODEL and OPENAI_API_KEY")
	}
	b, e := json.Marshal(q)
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
	var data struct {
		Choices []struct{ Message model.Message }
	}
	if json.NewDecoder(resp.Body).Decode(&data) != nil || len(data.Choices) == 0 {
		return fail("invalid response")
	}
	m := data.Choices[0].Message
	if m.Role != "assistant" || (strings.TrimSpace(m.Text) == "" && len(m.Calls) == 0) {
		return fail("empty or invalid assistant message")
	}
	m.Text = strings.ReplaceAll(m.Text, key, "[redacted]")
	return m, nil
}
