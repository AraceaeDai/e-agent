package runtime

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"

	"eagent/internal/history"
	"eagent/internal/wirefmt"
	"eagent/sdk/event"
	"eagent/sdk/model"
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
		if e := a.Compact(ctx); e != nil {
			return model.Message{}, fmt.Errorf("%w: %v", model.ErrWindow, e)
		}
		r = build()
		if full(r) {
			return model.Message{}, model.ErrWindow
		}
	}
	m, e := a.Model(ctx, r)
	if !errors.Is(e, model.ErrWindow) {
		return m, e
	}
	a.emit(event.Event{Kind: event.CompactRequested, Text: "provider limit"})
	if e = a.Compact(ctx); e != nil {
		return model.Message{}, fmt.Errorf("%w: %v", model.ErrWindow, e)
	}
	r = build()
	if full(r) {
		return model.Message{}, model.ErrWindow
	}
	return a.Model(ctx, r)
}

func (a *Agent) Compact(ctx context.Context) error {
	return history.Compact(ctx, &a.Session, a.Model, a.save)
}
