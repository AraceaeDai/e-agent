package runtime

import (
	"context"

	"github.com/AraceaeDai/e-agent/go/extensions/plugin"
	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
)

func (a *Agent) Enable(p plugin.Plugin) error { return a.plugins.Enable(&a.Tools, p) }

func (a *Agent) Commands() map[string]func() string {
	out := map[string]func() string{}
	for _, p := range a.plugins {
		for n, f := range p.Commands {
			out[n] = f
		}
	}
	return out
}

func (a *Agent) execute(ctx context.Context, c model.Call) model.Message {
	if ctx.Err() != nil {
		return model.Message{Role: "tool", ID: c.ID, Text: ctx.Err().Error()}
	}
	for _, p := range a.plugins {
		if p.Before != nil {
			if e := p.Before(c); e != nil {
				return model.Message{Role: "tool", ID: c.ID, Text: "denied: " + e.Error()}
			}
		}
	}
	execCtx := tool.WithOutputFunc(ctx, func(chunk string) {
		a.emit(event.Event{Kind: event.ToolOutput, CallID: c.ID, Tool: c.Fn.Name, Text: chunk})
	})
	m := a.Tools.ExecWithPolicy(execCtx, c, a.Policy, a.Approver, a.Approve)
	for _, p := range a.plugins {
		if p.After != nil {
			if e := p.After(m); e != nil {
				a.emit(event.Event{Kind: event.Warning, Text: "observer: " + e.Error()})
			}
		}
	}
	return m
}
