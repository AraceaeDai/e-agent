package runtime

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/AraceaeDai/e-agent/go/internal/history"
	"github.com/AraceaeDai/e-agent/go/internal/wirefmt"
	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func (a *Agent) complete(ctx context.Context, rules model.Message, q []model.Message) (model.Message, error) {
	build := func() model.Request {
		return model.Request{Messages: append([]model.Message{rules}, history.View(&a.Session, q)...), Tools: a.Tools.Definitions()}
	}
	full := func(r model.Request) bool {
		s := wirefmt.Encode(r)
		estimate := (len(s) + 2*utf8.RuneCountInString(s) + 7) / 8
		a.emit(event.Event{Kind: event.BudgetEstimated, Estimate: estimate, Reserve: a.Reserve, Window: a.Window})
		return estimate+a.Reserve >= a.Window
	}
	r := build()
	if full(r) {
		a.emit(event.Event{Kind: event.CompactRequested, Text: "local budget"})
		pruned, pruneErr := history.PruneOlderTools(&a.Session, 1, a.save)
		if pruneErr != nil {
			return model.Message{}, fmt.Errorf("%w: %v", model.ErrWindow, pruneErr)
		}
		stillFull := true
		if pruned {
			r = build()
			stillFull = full(r)
		}
		for stillFull {
			if e := a.Compact(ctx); e != nil {
				return model.Message{}, fmt.Errorf("%w: %v", model.ErrWindow, e)
			}
			r = build()
			stillFull = full(r)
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
	pruned, pruneErr := history.PruneOlderTools(&a.Session, 1, a.save)
	if pruneErr != nil {
		return model.Message{}, fmt.Errorf("%w: %v", model.ErrWindow, pruneErr)
	}
	if pruned {
		r = build()
		if !full(r) {
			m, e = a.request(ctx, r, display)
			if started || !errors.Is(e, model.ErrWindow) {
				return m, e
			}
		}
	}
	if e = a.Compact(ctx); e != nil {
		return model.Message{}, fmt.Errorf("%w: %v", model.ErrWindow, e)
	}
	r = build()
	if full(r) {
		return model.Message{}, model.ErrWindow
	}
	return a.request(ctx, r, display)
}

func (a *Agent) Compact(ctx context.Context) error {
	summarize := func(ctx context.Context, r model.Request) (model.Message, error) {
		return a.request(ctx, r, func(model.Delta) {})
	}
	return history.Compact(ctx, &a.Session, summarize, a.save)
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
	if u := m.Usage; u != nil {
		a.usage.InputTokens += u.InputTokens
		a.usage.OutputTokens += u.OutputTokens
		a.usage.TotalTokens += u.TotalTokens
		a.usage.CachedTokens += u.CachedTokens
		a.usage.ReasoningTokens += u.ReasoningTokens
		a.emit(event.Event{Kind: event.UsageReported, Usage: *u})
	}
	return m, err
}
