package runtime

import (
	"context"
	"errors"
	"fmt"

	"github.com/AraceaeDai/e-agent/go/internal/history"
	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func (a *Agent) complete(ctx context.Context, rules model.Message, q []model.Message) (model.Message, error) {
	budget := a.Window - a.Reserve - 1
	tools := a.Tools.Definitions()
	var r model.Request
	var estimate int
	rebuild := func() {
		r = model.Request{Messages: append([]model.Message{rules}, history.View(&a.Session, q)...), Tools: tools}
		estimate = history.Estimate(r)
		a.emit(event.Event{Kind: event.BudgetEstimated, Estimate: estimate, Reserve: a.Reserve, Window: a.Window})
	}
	rebuild()
	if budget <= 0 {
		return model.Message{}, model.ErrWindow
	}

	prune := func(keep, target int) (bool, error) {
		changed, err := history.PruneTokens(&a.Session, keep, target, a.save)
		if changed {
			rebuild()
		}
		return changed, err
	}
	compact := func() error {
		err := history.CompactBudget(ctx, &a.Session, a.requestCompact, history.Options{
			Budget: budget, Automatic: true, PendingInput: len(q) > len(a.History),
			KeepNote: a.CompactKeepNote, Save: a.save,
		})
		if err != nil {
			return fmt.Errorf("%w: %w", model.ErrWindow, err)
		}
		rebuild()
		return nil
	}
	if estimate > budget {
		a.emit(event.Event{Kind: event.CompactRequested, Text: "local budget"})
		// No history reduction can shrink the system prompt, tool definitions
		// or the new, as-yet uncommitted user input.
		base := model.Request{Tools: tools, Messages: []model.Message{rules}}
		if len(q) > len(a.History) {
			base.Messages = append(base.Messages, q[len(a.History):]...)
		}
		if history.Estimate(base) > budget {
			return model.Message{}, model.ErrWindow
		}
		if _, err := prune(1, estimate-budget); err != nil {
			return model.Message{}, err
		}
		// If the newest result alone cannot fit, summarizing older turns
		// first would waste a model call and discard useful context.
		if estimate > budget && len(q) > 0 && q[len(q)-1].Role == "tool" {
			base.Messages = append(base.Messages, q[len(q)-1])
			if history.Estimate(base) > budget {
				if _, err := prune(0, estimate-budget); err != nil {
					return model.Message{}, err
				}
			}
		}
		for estimate > budget {
			if err := compact(); err != nil {
				return model.Message{}, err
			}
		}
	} else if a.PruneRatio > 0 && a.PruneRatio < 1 {
		threshold := int(float64(a.Window) * a.PruneRatio)
		if estimate >= threshold {
			if _, err := prune(4, estimate-threshold+1); err != nil {
				return model.Message{}, err
			}
		}
	}

	started := false
	display := func(d model.Delta) {
		started = true
		a.emit(event.Event{Kind: event.ModelDelta, Delta: d})
	}
	m, e := a.request(ctx, r, display)
	if started || !errors.Is(e, model.ErrWindow) {
		return m, e
	}
	a.emit(event.Event{Kind: event.CompactRequested, Text: "provider limit"})
	pruned, err := prune(1, 0)
	if err != nil {
		return model.Message{}, err
	}
	if pruned {
		m, e = a.request(ctx, r, display)
		if started || !errors.Is(e, model.ErrWindow) {
			return m, e
		}
	}
	if err := compact(); err != nil {
		return model.Message{}, err
	}
	if estimate > budget {
		return model.Message{}, model.ErrWindow
	}
	return a.request(ctx, r, display)
}

func (a *Agent) Compact(ctx context.Context) error {
	return history.CompactBudget(ctx, &a.Session, a.requestCompact, history.Options{
		Budget: a.Window - a.Reserve - 1, KeepNote: a.CompactKeepNote, Save: a.save,
	})
}

func (a *Agent) requestCompact(ctx context.Context, r model.Request) (model.Message, error) {
	switch {
	case a.CompactStream != nil:
		m, err := a.CompactStream(ctx, r, func(model.Delta) {})
		a.recordUsage(m.Usage)
		return m, err
	case a.CompactModel != nil:
		m, err := a.CompactModel(ctx, r)
		a.recordUsage(m.Usage)
		return m, err
	default:
		return a.request(ctx, r, func(model.Delta) {})
	}
}

func (a *Agent) request(ctx context.Context, r model.Request, emit func(model.Delta)) (model.Message, error) {
	var m model.Message
	var err error
	switch {
	case a.Stream != nil:
		m, err = a.Stream(ctx, r, emit)
	case a.Model != nil:
		m, err = a.Model(ctx, r)
	default:
		return m, errors.New("agent requires a model or stream")
	}
	a.recordUsage(m.Usage)
	return m, err
}

func (a *Agent) recordUsage(u *model.Usage) {
	if u != nil {
		a.addUsage(*u)
		a.emit(event.Event{Kind: event.UsageReported, Usage: *u})
	}
}
