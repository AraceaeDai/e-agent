package runtime

import (
	"context"

	"github.com/AraceaeDai/e-agent/go/sdk/core"
	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func (a *Agent) loop(ctx context.Context, input string, resumePending bool, parts []model.ContentPart) (string, error) {
	rules, err := a.buildPrompt(ctx)
	if err != nil {
		return "", err
	}
	loop := core.Loop{
		Limit:         a.Limit,
		ResumePending: resumePending,
		Complete:      func(ctx context.Context, h []model.Message) (model.Message, error) { return a.complete(ctx, rules, h) },
		ExecuteCall:   a.executeCall,
		CanParallel: func(c model.Call) bool {
			if len(a.plugins) != 0 {
				return false
			}
			if a.Policy != nil && a.Policy.EnforceAll() {
				return false
			}
			t, ok := a.Tools[c.Fn.Name]
			return ok && t.IsParallelSafe()
		},
		BeforeTool: func(h []model.Message, c model.Call) error {
			if a.control.consumePause() {
				return core.ErrYield
			}
			a.History = h
			a.emit(event.Event{Kind: event.ToolRequested, CallID: c.ID, Tool: c.Fn.Name, Arguments: c.Fn.Arguments})
			a.Started = c.ID
			return a.save()
		},
		AfterTool: func(h []model.Message, c model.Call, started bool) error {
			a.History = h
			result := h[len(h)-1]
			a.Started = ""
			meta := a.popCallMeta(c.ID)
			if started {
				a.record(c, result)
				if err := a.save(); err != nil {
					return err
				}
			}
			a.emit(event.Event{Kind: event.ToolResult, CallID: c.ID, Tool: c.Fn.Name, Text: result.Text, Metadata: meta})
			if a.control.consumePause() {
				return core.ErrYield
			}
			return nil
		},
		NextInput: a.acceptInputs,
	}
	history, err := loop.RunWithParts(ctx, a.History, input, parts...)
	a.History = history
	if err != nil {
		return "", err
	}
	if len(history) == 0 {
		return "", nil
	}
	return history[len(history)-1].Text, nil
}

func (a *Agent) acceptInputs(history []model.Message, final bool) ([]model.Message, error) {
	a.History = history
	if a.control.consumePause() {
		return nil, core.ErrYield
	}
	extra := a.takeInputs(final)
	if len(extra) == 0 {
		return nil, nil
	}
	a.History = append(history, extra...)
	if err := a.save(); err != nil {
		a.History = history
		return nil, err
	}
	a.inputsAccepted()
	return extra, nil
}
