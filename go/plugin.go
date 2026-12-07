package agent

import (
	"context"
	"errors"

	"maps"
	"strings"
)

const builtins = "/help /exit /new /sessions /resume <id> /compact /skills /skill <name>"

type Plugin struct {
	Commands map[string]func() string
	Tools    Registry
	Before   func(Call) error
	After    func(Message) error
}

func plan() Plugin {
	return Plugin{Commands: map[string]func() string{"/test-plan": func() string { return "Reproduce the failure, check the diff, rerun the failing test and full suite." }}}
}
func (a *Agent) Enable(p Plugin) error {
	names := map[string]bool{}
	for _, n := range strings.Fields(builtins) {
		names[n] = true
	}
	for _, old := range a.plugins {
		for n := range old.Commands {
			names[n] = true
		}
	}
	for n, f := range p.Commands {
		if names[n] || f == nil || !strings.HasPrefix(n, "/") || strings.ContainsAny(n, " \t\n") {
			return errors.New("invalid or duplicate command " + n)
		}
	}
	next := maps.Clone(a.Tools)
	for n, t := range p.Tools {
		t.Risk = true
		if e := next.Add(n, t); e != nil {
			return e
		}
	}
	p.Commands = maps.Clone(p.Commands)
	a.Tools = next
	a.plugins = append(a.plugins, p)
	return nil
}
func (a *Agent) execute(ctx context.Context, c Call) Message {
	if ctx.Err() != nil {
		return Message{Role: "tool", ID: c.ID, Text: ctx.Err().Error()}
	}
	for _, p := range a.plugins {
		if p.Before != nil {
			if e := p.Before(c); e != nil {
				return Message{Role: "tool", ID: c.ID, Text: "denied: " + e.Error()}
			}
		}
	}
	m := a.Tools.Exec(ctx, c, a.Approve)
	for _, p := range a.plugins {
		if p.After != nil {
			if e := p.After(m); e != nil {
				a.emit(Event{Kind: Warning, Text: "observer: " + e.Error()})
			}
		}
	}
	return m
}
