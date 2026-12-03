package agent

import (
	"context"
	"fmt"
)

type Agent struct {
	Model   Model
	History []Message
}

func New() *Agent { return &Agent{Model: Online} }
func (a *Agent) Ask(ctx context.Context, s string) string {
	q := append(append([]Message{}, a.History...), Message{Role: "user", Text: s})
	m, e := a.Model(ctx, Request{Messages: q})
	if e != nil {
		return fmt.Sprint(e)
	}
	a.History = append(q, m)
	return m.Text
}
