package model

import (
	"context"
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
	ID    string `json:"tool_call_id,omitempty"`
	Calls []Call `json:"tool_calls,omitempty"`
	Role  string `json:"role"`
	Text  string `json:"content"`
}
type Request struct {
	Tools    []Args    `json:"tools,omitempty"`
	Model    string    `json:"model"`
	Messages []Message `json:"messages"`
}
type Model func(context.Context, Request) (Message, error)

var ErrWindow = errors.New("context limit reached; reduce input")
