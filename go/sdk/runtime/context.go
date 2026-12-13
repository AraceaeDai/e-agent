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
	estimateReq := func(r model.Request) int {
		s := wirefmt.Encode(r)
		est := (len(s) + 2*utf8.RuneCountInString(s) + 7) / 8
		a.emit(event.Event{Kind: event.BudgetEstimated, Estimate: est, Reserve: a.Reserve, Window: a.Window})
		return est
	}
	full := func(r model.Request) bool {
		return estimateReq(r)+a.Reserve >= a.Window
	}

	r := build()
	if a.PruneRatio > 0 && a.PruneRatio < 1 && a.Window > 0 {
		est := estimateReq(r)
		if est+a.Reserve < a.Window && float64(est) >= float64(a.Window)*a.PruneRatio {
			if pruned, _ := history.PruneOlderTools(&a.Session, 4, a.save); pruned {
				r = build()
			}
		} else if est+a.Reserve >= a.Window {
			goto compactBudget
		}
		goto sendRequest
	}
	if !full(r) {
		goto sendRequest
	}

compactBudget:
	{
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

sendRequest:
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
		return a.requestCompact(ctx, r)
	}
	return history.CompactWithNote(ctx, &a.Session, summarize, a.CompactKeepNote, a.save)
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
