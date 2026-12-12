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

type Message struct {
	Usage     *Usage `json:"usage,omitempty"`
	ID        string `json:"tool_call_id,omitempty"`
	Calls     []Call `json:"tool_calls,omitempty"`
	Role      string `json:"role"`
	Text      string `json:"content"`
	Reasoning string `json:"reasoning_content,omitempty"`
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
	InputTokens     int `json:"input_tokens"`
	OutputTokens    int `json:"output_tokens"`
	TotalTokens     int `json:"total_tokens"`
	CachedTokens    int `json:"cached_tokens,omitempty"`
	ReasoningTokens int `json:"reasoning_tokens,omitempty"`
}

// Delta is provisional. Append tool fields independently for each Index.
// A text-only delta has empty tool fields.
type Delta struct {
	Text      string `json:"text,omitempty"`
	Reasoning string `json:"reasoning,omitempty"`
	Index     int    `json:"index"`
	CallID    string `json:"call_id,omitempty"`
	Tool      string `json:"tool,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

// Stream calls emit synchronously when non-nil. Only a successful return
// supplies a complete message suitable for persistence or tool execution.
type Stream func(ctx context.Context, request Request, emit func(Delta)) (Message, error)

// MarshalJSON keeps local accounting out of requests without changing history.
func (q Request) MarshalJSON() ([]byte, error) {
	type wire Request
	if q.Messages != nil {
		msgs := make([]Message, len(q.Messages))
		copy(msgs, q.Messages)
		for i := range msgs {
			msgs[i].Usage = nil
		}
		q.Messages = msgs
	}
	return json.Marshal(wire(q))
}
