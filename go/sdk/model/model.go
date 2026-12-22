package model

import (
	"context"
	"encoding/json"
	"errors"
)

type Args = map[string]any
type Function struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}
type Call struct {
	ID   string   `json:"id"`
	Type string   `json:"type"`
	Fn   Function `json:"function"`
}

// ContentPart represents one block in a multimodal message (such as text or an image).
type ContentPart struct {
	Type      string `json:"type"`
	Text      string `json:"text,omitempty"`
	URL       string `json:"url,omitempty"`
	MediaType string `json:"media_type,omitempty"`
	Data      string `json:"data,omitempty"`
	Cache     bool   `json:"cache,omitempty"`
}

// ImageURL returns a remote URL or a data URL for an inline image.
func (p ContentPart) ImageURL() string {
	if p.URL != "" || p.Data == "" {
		return p.URL
	}
	if p.MediaType == "" {
		p.MediaType = "image/png"
	}
	return "data:" + p.MediaType + ";base64," + p.Data
}

type Message struct {
	Usage              *Usage        `json:"usage,omitempty"`
	ID                 string        `json:"tool_call_id,omitempty"`
	Calls              []Call        `json:"tool_calls,omitempty"`
	Parts              []ContentPart `json:"parts,omitempty"`
	Role               string        `json:"role"`
	Text               string        `json:"content"`
	Reasoning          string        `json:"reasoning_content,omitempty"`
	ReasoningSignature string        `json:"reasoning_signature,omitempty"`
	Cache              bool          `json:"cache,omitempty"`
}
type Request struct {
	Tools    []Args    `json:"tools,omitempty"`
	Model    string    `json:"model"`
	Messages []Message `json:"messages"`
}
type Model func(context.Context, Request) (Message, error)

var ErrWindow = errors.New("context limit reached; reduce input")

// Usage contains counts reported by the provider. A nil *Usage means unknown.
type Usage struct {
	// Model is the provider-qualified name for a single request. Cost is
	// optional local accounting and is never included in a wire request.
	Model           string `json:"model,omitempty"`
	Cost            Cost   `json:"cost,omitzero"`
	InputTokens     int    `json:"input_tokens"`
	OutputTokens    int    `json:"output_tokens"`
	TotalTokens     int    `json:"total_tokens"`
	CachedTokens    int    `json:"cached_tokens,omitempty"`
	ReasoningTokens int    `json:"reasoning_tokens,omitempty"`
}

// Cost tracks estimates separately from requests with no usable price.
// A zero USD estimate is meaningful only when Priced is positive.
type Cost struct {
	USD    float64 `json:"estimated_usd,omitempty"`
	Priced int     `json:"priced_requests,omitempty"`
	// Subscription counts priced requests valued at API rates for comparison.
	Subscription int `json:"subscription_requests,omitempty"`
	Unpriced     int `json:"unpriced_requests,omitempty"`
}

func (c *Cost) Add(v Cost) {
	c.USD += v.USD
	c.Priced += v.Priced
	c.Subscription += v.Subscription
	c.Unpriced += v.Unpriced
}

// Add accumulates counts and estimates. Totals can span multiple models.
func (u *Usage) Add(v Usage) {
	u.Model = ""
	u.InputTokens += v.InputTokens
	u.OutputTokens += v.OutputTokens
	u.TotalTokens += v.TotalTokens
	u.CachedTokens += v.CachedTokens
	u.ReasoningTokens += v.ReasoningTokens
	u.Cost.Add(v.Cost)
}

// Delta is provisional. Append tool fields independently for each Index.
// A text-only delta has empty tool fields.
type Delta struct {
	Text               string `json:"text,omitempty"`
	Reasoning          string `json:"reasoning,omitempty"`
	ReasoningSignature string `json:"reasoning_signature,omitempty"`
	Index              int    `json:"index"`
	CallID             string `json:"call_id,omitempty"`
	Tool               string `json:"tool,omitempty"`
	Arguments          string `json:"arguments,omitempty"`
}

// Stream calls emit synchronously when non-nil. Only a successful return
// supplies a complete message suitable for persistence or tool execution.
type Stream func(ctx context.Context, request Request, emit func(Delta)) (Message, error)

// MarshalJSON keeps local accounting and provider-neutral cache hints out of wire requests
// without mutating caller history.
func (q Request) MarshalJSON() ([]byte, error) {
	type wire Request
	if q.Messages != nil {
		msgs := make([]Message, len(q.Messages))
		copy(msgs, q.Messages)
		for i := range msgs {
			msgs[i].Usage = nil
			msgs[i].Parts = nil
			msgs[i].ReasoningSignature = ""
			msgs[i].Cache = false
		}
		q.Messages = msgs
	}
	return json.Marshal(wire(q))
}
