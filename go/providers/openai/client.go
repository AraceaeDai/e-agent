package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/AraceaeDai/e-agent/go/internal/wirefmt"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

const (
	defaultBaseURL    = "https://api.openai.com/v1"
	defaultTimeout    = 180 * time.Second
	defaultMaxRetries = 2
	defaultRetryBase  = 500 * time.Millisecond
	maxRetryDelay     = 30 * time.Second
	maxErrorBodyBytes = 64 << 10
	maxErrorMsgBytes  = 512
)

// Keep Transport nil so callers and tests overriding http.DefaultTransport keep working.
var defaultHTTPClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Config configures an OpenAI-compatible Chat Completions client.
type Config struct {
	APIKey       string
	Model        string
	BaseURL      string
	Timeout      time.Duration
	MaxRetries   int // 0 defaults to 2; negative disables retries.
	RetryBase    time.Duration
	IncludeUsage bool
	Reasoning    string
	HTTPClient   *http.Client
}

// ConfigFromEnv builds a Config from OPENAI_* and EAGENT_* environment variables.
func ConfigFromEnv() Config {
	base := os.Getenv("OPENAI_BASE_URL")
	if base == "" {
		base = defaultBaseURL
	}
	return Config{
		APIKey:       os.Getenv("OPENAI_API_KEY"),
		Model:        os.Getenv("OPENAI_MODEL"),
		BaseURL:      base,
		Timeout:      defaultTimeout,
		MaxRetries:   defaultMaxRetries,
		RetryBase:    defaultRetryBase,
		IncludeUsage: os.Getenv("EAGENT_STREAM_USAGE") != "0",
		Reasoning:    strings.TrimSpace(os.Getenv("EAGENT_REASONING")),
	}
}

// Client calls an OpenAI-compatible Chat Completions endpoint.
type Client struct {
	cfg Config
}

// NewClient creates a Client with defaults applied for unset fields.
func NewClient(cfg Config) *Client {
	if cfg.BaseURL == "" {
		cfg.BaseURL = defaultBaseURL
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTimeout
	}
	if cfg.MaxRetries == 0 {
		cfg.MaxRetries = defaultMaxRetries
	} else if cfg.MaxRetries < 0 {
		cfg.MaxRetries = 0
	}
	if cfg.RetryBase <= 0 {
		cfg.RetryBase = defaultRetryBase
	}
	return &Client{cfg: cfg}
}

func Online(ctx context.Context, q model.Request) (model.Message, error) {
	return NewClient(ConfigFromEnv()).Online(ctx, q)
}

// Stream consumes a single Chat Completions SSE response.
func Stream(ctx context.Context, q model.Request, emit func(model.Delta)) (model.Message, error) {
	return NewClient(ConfigFromEnv()).Stream(ctx, q, emit)
}

func (c *Client) Online(ctx context.Context, q model.Request) (model.Message, error) {
	return c.request(ctx, q, false, nil)
}

func (c *Client) Stream(ctx context.Context, q model.Request, emit func(model.Delta)) (model.Message, error) {
	return c.request(ctx, q, true, emit)
}

type usage struct {
	Input               int `json:"prompt_tokens"`
	Output              int `json:"completion_tokens"`
	Total               int `json:"total_tokens"`
	PromptTokensDetails *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	PromptCacheHitTokens    int `json:"prompt_cache_hit_tokens"`
	CompletionTokensDetails *struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

func (u *usage) counts() *model.Usage {
	if u == nil {
		return nil
	}
	cached := u.PromptCacheHitTokens
	if u.PromptTokensDetails != nil && u.PromptTokensDetails.CachedTokens > 0 {
		cached = u.PromptTokensDetails.CachedTokens
	}
	var reasoning int
	if u.CompletionTokensDetails != nil {
		reasoning = u.CompletionTokensDetails.ReasoningTokens
	}
	return &model.Usage{
		InputTokens:     u.Input,
		OutputTokens:    u.Output,
		TotalTokens:     u.Total,
		CachedTokens:    cached,
		ReasoningTokens: reasoning,
	}
}

func (c *Client) httpClient() *http.Client {
	if c.cfg.HTTPClient != nil {
		return c.cfg.HTTPClient
	}
	return defaultHTTPClient
}

func (c *Client) request(ctx context.Context, q model.Request, stream bool, emit func(model.Delta)) (model.Message, error) {
	if q.Model == "" {
		q.Model = c.cfg.Model
	}
	key := c.cfg.APIKey
	base := c.cfg.BaseURL
	if base == "" {
		base = defaultBaseURL
	}
	fail := func(s string) (model.Message, error) { return model.Message{}, errors.New(s) }
	if key == "" || q.Model == "" {
		return fail("set OPENAI_MODEL and OPENAI_API_KEY")
	}
	b, e := requestBodyWithConfig(q, base, stream, c.cfg.IncludeUsage, c.cfg.Reasoning)
	if e != nil {
		return fail("invalid request")
	}
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()

	endpoint := strings.TrimRight(base, "/") + "/chat/completions"
	hc := c.httpClient()

	var resp *http.Response
	for attempt := 0; ; attempt++ {
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(b))
		if err != nil {
			return fail("invalid endpoint")
		}
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set("Content-Type", "application/json")

		resp, err = hc.Do(r)
		if err != nil {
			if ctx.Err() != nil {
				return model.Message{}, ctx.Err()
			}
			return fail("model connection failed")
		}
		if !isRetryableStatus(resp.StatusCode) || attempt >= c.cfg.MaxRetries {
			break
		}
		delay := retryDelay(resp.Header.Get("Retry-After"), c.cfg.RetryBase, attempt)
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBodyBytes))
		resp.Body.Close()
		if err := sleepContext(ctx, delay); err != nil {
			return model.Message{}, err
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return model.Message{}, parseHTTPError(resp.StatusCode, resp.Body, key)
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
	m.Reasoning = strings.ReplaceAll(m.Reasoning, key, "[redacted]")
	return m, nil
}

func isRetryableStatus(code int) bool {
	switch code {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func retryDelay(retryAfter string, base time.Duration, attempt int) time.Duration {
	if ra := strings.TrimSpace(retryAfter); ra != "" {
		if secs, err := strconv.Atoi(ra); err == nil {
			if secs <= 0 {
				return 0
			}
			d := time.Duration(secs) * time.Second
			if d > maxRetryDelay {
				return maxRetryDelay
			}
			return d
		}
		if t, err := http.ParseTime(ra); err == nil {
			d := time.Until(t)
			if d <= 0 {
				return 0
			}
			if d > maxRetryDelay {
				return maxRetryDelay
			}
			return d
		}
	}
	d := base
	for i := 0; i < attempt; i++ {
		if d >= maxRetryDelay/2 {
			return maxRetryDelay
		}
		d *= 2
	}
	if d > maxRetryDelay {
		return maxRetryDelay
	}
	return d
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func parseHTTPError(status int, body io.Reader, key string) error {
	raw, _ := io.ReadAll(io.LimitReader(body, maxErrorBodyBytes))
	var v struct {
		Error struct {
			Code    any    `json:"code"`
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &v) == nil {
		code := ""
		if v.Error.Code != nil {
			code = fmt.Sprint(v.Error.Code)
		}
		if isWindowError(code, v.Error.Type, v.Error.Message) {
			return model.ErrWindow
		}
		if msg := strings.TrimSpace(v.Error.Message); msg != "" {
			if key != "" {
				msg = strings.ReplaceAll(msg, key, "[redacted]")
			}
			msg = wirefmt.ClipLimit(msg, maxErrorMsgBytes)
			return fmt.Errorf("model HTTP %d: %s", status, msg)
		}
	}
	return fmt.Errorf("model HTTP %d", status)
}

func isWindowError(code, errType, msg string) bool {
	c := strings.ToLower(strings.TrimSpace(code))
	t := strings.ToLower(strings.TrimSpace(errType))
	m := strings.ToLower(strings.TrimSpace(msg))
	for _, s := range []string{c, t} {
		if s == "context_length_exceeded" || s == "max_tokens_exceeded" || strings.Contains(s, "context_length") {
			return true
		}
	}
	for _, sub := range []string{
		"maximum context length",
		"context length exceeded",
		"too many tokens",
		"prompt is too long",
		"input is too long",
		"maximum number of tokens",
		"context_length_exceeded",
	} {
		if strings.Contains(m, sub) {
			return true
		}
	}
	return strings.Contains(m, "context window") && (strings.Contains(m, "exceed") || strings.Contains(m, "limit") || strings.Contains(m, "full"))
}

// Keep provider-specific options out of the shared model protocol.
func requestBody(q model.Request, base string, stream bool) ([]byte, error) {
	return requestBodyWithOptions(q, base, stream, true)
}

func requestBodyWithOptions(q model.Request, base string, stream, includeUsage bool) ([]byte, error) {
	return requestBodyWithConfig(q, base, stream, includeUsage, "")
}

func requestBodyWithConfig(q model.Request, base string, stream, includeUsage bool, reasoning string) ([]byte, error) {
	endpoint := strings.TrimRight(base, "/")
	deepseek := endpoint == "https://api.deepseek.com" || endpoint == "https://api.deepseek.com/v1"
	rMode := strings.ToLower(strings.TrimSpace(reasoning))

	var thinking json.RawMessage
	var effort string
	switch rMode {
	case "", "disabled", "off":
		if deepseek {
			thinking = json.RawMessage(`{"type":"disabled"}`)
		}
	case "enabled", "on":
		if deepseek {
			thinking = json.RawMessage(`{"type":"enabled"}`)
		}
	case "low", "medium", "high":
		if deepseek {
			thinking = json.RawMessage(`{"type":"enabled"}`)
		} else {
			effort = rMode
		}
	default:
		if deepseek {
			thinking = json.RawMessage(`{"type":"disabled"}`)
		}
	}

	raw, err := json.Marshal(q)
	if err != nil {
		return nil, err
	}
	hasParts := false
	for _, m := range q.Messages {
		if len(m.Parts) > 0 {
			hasParts = true
			break
		}
	}
	if !stream && len(thinking) == 0 && effort == "" && !hasParts {
		return raw, nil
	}
	// Request.MarshalJSON removes local usage metadata from history.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	if hasParts {
		msgsBytes, err := encodeMultimodalMessages(q.Messages)
		if err != nil {
			return nil, err
		}
		fields["messages"] = msgsBytes
	}
	if len(thinking) > 0 {
		fields["thinking"] = thinking
	}
	if effort != "" {
		b, err := json.Marshal(effort)
		if err != nil {
			return nil, err
		}
		fields["reasoning_effort"] = b
	}
	if stream {
		fields["stream"] = json.RawMessage("true")
		if includeUsage {
			fields["stream_options"] = json.RawMessage(`{"include_usage":true}`)
		}
	}
	return json.Marshal(fields)
}

func encodeMultimodalMessages(msgs []model.Message) (json.RawMessage, error) {
	out := make([]map[string]any, 0, len(msgs))
	for _, m := range msgs {
		item := map[string]any{"role": m.Role}
		if m.ID != "" {
			item["tool_call_id"] = m.ID
		}
		if len(m.Calls) > 0 {
			item["tool_calls"] = m.Calls
		}
		if m.Reasoning != "" {
			item["reasoning_content"] = m.Reasoning
		}
		if len(m.Parts) == 0 {
			item["content"] = m.Text
		} else {
			parts := make([]map[string]any, 0, len(m.Parts)+1)
			if m.Text != "" {
				parts = append(parts, map[string]any{"type": "text", "text": m.Text})
			}
			for _, p := range m.Parts {
				switch p.Type {
				case "", "text":
					parts = append(parts, map[string]any{"type": "text", "text": p.Text})
				case "image_url":
					parts = append(parts, map[string]any{
						"type":      "image_url",
						"image_url": map[string]any{"url": p.URL},
					})
				case "image":
					media := p.MediaType
					if media == "" {
						media = "image/png"
					}
					url := p.URL
					if url == "" && p.Data != "" {
						url = "data:" + media + ";base64," + p.Data
					}
					parts = append(parts, map[string]any{
						"type":      "image_url",
						"image_url": map[string]any{"url": url},
					})
				default:
					parts = append(parts, map[string]any{"type": p.Type, "text": p.Text})
				}
			}
			item["content"] = parts
		}
		out = append(out, item)
	}
	return json.Marshal(out)
}
