package runtime

import (
	"context"
	"errors"

	"eagent/extensions/plugin"
	"eagent/sdk/event"
	"eagent/sdk/model"
	"eagent/sdk/policy"
	"eagent/sdk/session"
	"eagent/sdk/tool"
)

// Agent owns one mutable session. Serialize calls on each instance.
type Agent struct {
	// OnEvent receives progress synchronously.
	OnEvent         func(event.Event)
	runID           string
	sequence        int
	plugins         plugin.Set
	Window, Reserve int
	Model           model.Model
	session.Session
	Dir     string
	Tools   tool.Registry
	Approve policy.Approve
	Limit   int
	Root    string
}

// New constructs an engine with caller-supplied model and tools.
func New(root string, m model.Model, r tool.Registry) *Agent {
	if r == nil {
		r = tool.Registry{}
	}
	return &Agent{Root: root, Model: m, Tools: r, Window: 32768, Reserve: 2048, Limit: 20}
}

func (a *Agent) loop(ctx context.Context, s string) (string, error) {
	q := append(append([]model.Message{}, a.History...), model.Message{Role: "user", Text: s})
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
					v := model.Message{Role: "tool", ID: pending.ID, Text: "not started: " + err.Error()}
					a.History = append(a.History, v)
					a.emit(event.Event{Kind: event.ToolResult, CallID: pending.ID, Tool: pending.Fn.Name, Text: v.Text})
				}
				return "", err
			}
			a.emit(event.Event{Kind: event.ToolRequested, CallID: c.ID, Tool: c.Fn.Name})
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

			a.emit(event.Event{Kind: event.ToolResult, CallID: c.ID, Tool: c.Fn.Name, Text: v.Text})
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		q = a.History
	}
	return "", ErrStepLimit
}
