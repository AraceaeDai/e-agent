package agent

import (
	"context"
	"fmt"
	"io"
	"os"
)

type Agent struct {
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
func (a *Agent) Ask(ctx context.Context, s string) (answer string) {
	defer func() {
		a.Stop = answer
		if e := a.save(); e != nil {
			answer += "; save failed: " + e.Error()
		}
	}()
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
			return ctx.Err().Error()
		}
		m, e := a.complete(ctx, rules, q)
		if e != nil {
			return e.Error()
		}
		for _, c := range m.Calls {
			if seen[c.ID] || c.ID == "" {
				return "invalid or duplicate call ID"
			}
			seen[c.ID] = true
		}
		a.History = append(q, m)
		if len(m.Calls) == 0 {
			return a.report(m.Text)
		}
		for _, c := range m.Calls {
			fmt.Fprintln(a.Out, "tool", c.ID, c.Fn.Name)
			a.Started = c.ID
			if e := a.save(); e != nil {
				return e.Error()
			}
			v := a.execute(ctx, c)
			a.History = append(a.History, v)
			a.record(c, v)
			a.Started = ""
			if e := a.save(); e != nil {
				return e.Error()
			}

			fmt.Fprintln(a.Out, c.ID, v.Text)
		}
		q = a.History
	}
	return "stopped: model step limit"
}
