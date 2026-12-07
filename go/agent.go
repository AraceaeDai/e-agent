package agent

import (
	"context"
	"errors"
	"io"
	"os"
)

type Agent struct {
	// OnEvent receives progress synchronously and takes precedence over Out.
	OnEvent         func(Event)
	runID           string
	sequence        int
	plugins         []Plugin
	Window, Reserve int
	Model           Model
	Session
	Dir     string
	Tools   Registry
	Approve func(string) bool
	Out     io.Writer
	Limit   int
	Root    string
}

func New() *Agent {
	d, _ := os.Getwd()
	return NewAt(d)
}

// NewAt binds file tools and session identity to the same workspace.
func NewAt(d string) *Agent {
	a := &Agent{Model: Online, Tools: Registry{}, Out: io.Discard, Window: 32768, Reserve: 2048, Limit: 20, Root: d}
	Workspace(a.Tools, d)
	return a
}

func (a *Agent) loop(ctx context.Context, s string) (string, error) {
	q := append(append([]Message{}, a.History...), Message{Role: "user", Text: s})
	rules := a.prompt()
	seen := map[string]bool{}
	for _, m := range a.History {
		if m.ID != "" {
			seen[m.ID] = true
		}
	}
	for step := 0; step < a.Limit; step++ {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		m, e := a.complete(ctx, rules, q)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if e != nil {
			return "", e
		}
		for _, c := range m.Calls {
			if seen[c.ID] || c.ID == "" {
				return "", errors.New("invalid or duplicate call ID")
			}
			seen[c.ID] = true
		}
		a.History = append(q, m)
		if len(m.Calls) == 0 {
			return m.Text, nil
		}
		for i, c := range m.Calls {
			if err := ctx.Err(); err != nil {
				// Keep every assistant call paired with a result for the next turn.
				for _, pending := range m.Calls[i:] {
					v := Message{Role: "tool", ID: pending.ID, Text: "not started: " + err.Error()}
					a.History = append(a.History, v)
					a.emit(Event{Kind: ToolResult, CallID: pending.ID, Tool: pending.Fn.Name, Text: v.Text})
				}
				return "", err
			}
			a.emit(Event{Kind: ToolRequested, CallID: c.ID, Tool: c.Fn.Name})
			a.Started = c.ID
			if e := a.save(); e != nil {
				return "", e
			}
			v := a.execute(ctx, c)
			a.History = append(a.History, v)
			a.record(c, v)
			a.Started = ""
			if e := a.save(); e != nil {
				return "", e
			}

			a.emit(Event{Kind: ToolResult, CallID: c.ID, Tool: c.Fn.Name, Text: v.Text})
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		q = a.History
	}
	return "", ErrStepLimit
}
