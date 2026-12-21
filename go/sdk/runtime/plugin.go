package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/AraceaeDai/e-agent/go/extensions/plugin"
	"github.com/AraceaeDai/e-agent/go/internal/review"
	"github.com/AraceaeDai/e-agent/go/sdk/core"
	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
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
	m, err := a.executeCall(ctx, c)
	if err != nil {
		return model.Message{Role: "tool", ID: c.ID, Text: "error: " + err.Error()}
	}
	return m
}

func (a *Agent) executeCall(ctx context.Context, c model.Call) (model.Message, error) {
	if ctx.Err() != nil {
		return model.Message{Role: "tool", ID: c.ID, Text: ctx.Err().Error()}, nil
	}
	for _, p := range a.plugins {
		if p.Before != nil {
			if e := p.Before(c); e != nil {
				if policy.IsYield(e) || errors.Is(e, core.ErrYield) {
					return model.Message{}, errors.Join(core.ErrYield, e)
				}
				return model.Message{Role: "tool", ID: c.ID, Text: "denied: " + e.Error()}, nil
			}
		}
	}
	execCtx := tool.WithOutputFunc(tool.WithSessionID(ctx, a.ID), func(chunk string) {
		a.emit(event.Event{Kind: event.ToolOutput, CallID: c.ID, Tool: c.Fn.Name, Text: chunk})
	})
	approver := a.Approver
	if review.Enabled(ctx) {
		approver = a.reviewApproval
	}
	if a.loopGuard != nil {
		a.loopMu.Lock()
		count, triggered := a.loopGuard.Record(c.Fn.Name, c.Fn.Arguments)
		if triggered {
			a.emit(event.Event{
				Kind:   event.Warning,
				CallID: c.ID,
				Tool:   c.Fn.Name,
				Text:   fmt.Sprintf("repeated identical tool call (%dx): %s", count, c.Fn.Name),
			})
			var parsedArgs map[string]any
			if err := json.Unmarshal([]byte(c.Fn.Arguments), &parsedArgs); err != nil || parsedArgs == nil {
				parsedArgs = map[string]any{}
			}
			t := a.Tools[c.Fn.Name]
			loopReq := policy.Request{
				CallID:  c.ID,
				Tool:    c.Fn.Name,
				Source:  t.Source,
				Args:    parsedArgs,
				Preview: fmt.Sprintf("[repeated identical call] 检测到连续 %d 次完全相同的工具调用:\n%s %s", count, c.Fn.Name, c.Fn.Arguments),
				Detail:  fmt.Sprintf("repeated identical tool call (%dx): %s %s", count, c.Fn.Name, c.Fn.Arguments),
				Risk:    t.Risk,
				Tainted: a.Tainted,
			}
			if a.Approver == nil || (a.Policy != nil && a.Policy.Evaluate(loopReq) == policy.RuleDeny) {
				a.loopMu.Unlock()
				return model.Message{
					Role: "tool",
					ID:   c.ID,
					Text: fmt.Sprintf("error: repeated identical tool call (%dx) blocked; inspect previous results or adjust arguments", count),
				}, nil
			}
			dec, err := a.Approver(execCtx, loopReq)
			if err != nil {
				a.loopMu.Unlock()
				if policy.IsYield(err) || errors.Is(err, core.ErrYield) {
					return model.Message{}, errors.Join(core.ErrYield, err)
				}
				var denyErr *policy.DenialError
				if errors.As(err, &denyErr) {
					return model.Message{Role: "tool", ID: c.ID, Text: denyErr.Error()}, nil
				}
				return model.Message{Role: "tool", ID: c.ID, Text: "error: " + err.Error()}, nil
			}
			if dec != policy.AllowOnce && dec != policy.AllowSession {
				a.loopMu.Unlock()
				return model.Message{
					Role: "tool",
					ID:   c.ID,
					Text: fmt.Sprintf("error: repeated identical tool call (%dx) blocked; inspect previous results or adjust arguments", count),
				}, nil
			}
			a.loopGuard.Reset()
			approver = func(context.Context, policy.Request) (policy.Decision, error) {
				return dec, nil
			}
		}
		a.loopMu.Unlock()
	}

	m, out, err := a.Tools.ExecCall(execCtx, c, a.Policy, approver, a.Approve, a.Tainted)
	if err != nil {
		if policy.IsYield(err) || errors.Is(err, core.ErrYield) {
			return model.Message{}, errors.Join(core.ErrYield, err)
		}
		return model.Message{Role: "tool", ID: c.ID, Text: "error: " + err.Error()}, nil
	}

	if out.Untrusted {
		a.loopMu.Lock()
		a.Tainted = true
		a.loopMu.Unlock()
		if a.WrapUntrusted && !strings.HasPrefix(m.Text, "error:") && !strings.HasPrefix(m.Text, "denied") {
			m.Text = tool.WrapUntrusted(out.Source, m.Text)
		}
	}
	if len(out.Metadata) > 0 {
		a.setCallMeta(c.ID, out.Metadata)
	}

	for _, p := range a.plugins {
		if p.After != nil {
			if e := p.After(m); e != nil {
				a.emit(event.Event{Kind: event.Warning, Text: "observer: " + e.Error()})
			}
		}
	}
	return m, nil
}
