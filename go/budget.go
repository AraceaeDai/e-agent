package agent

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"
)

var ErrWindow = errors.New("context limit reached; reduce input")

func (a *Agent) complete(ctx context.Context, rules Message, q []Message) (Message, error) {
	build := func() Request {
		return Request{Messages: append([]Message{rules}, a.view(q)...), Tools: a.Tools.Definitions()}
	}
	full := func(r Request) bool {
		s := encode(r)
		estimate := (len(s) + 2*utf8.RuneCountInString(s) + 7) / 8
		fmt.Fprintf(a.Out, "estimated tokens %d + reserve %d / %d (UTF-8 bytes and runes)\n", estimate, a.Reserve, a.Window)
		return estimate+a.Reserve >= a.Window
	}
	r := build()
	if full(r) {
		fmt.Fprintln(a.Out, "compact: local budget")
		if e := a.compact(ctx); e != nil {
			return Message{}, fmt.Errorf("%w: %v", ErrWindow, e)
		}
		r = build()
		if full(r) {
			return Message{}, ErrWindow
		}
	}
	m, e := a.Model(ctx, r)
	if !errors.Is(e, ErrWindow) {
		return m, e
	}
	fmt.Fprintln(a.Out, "compact: provider limit")
	if e = a.compact(ctx); e != nil {
		return Message{}, fmt.Errorf("%w: %v", ErrWindow, e)
	}
	r = build()
	if full(r) {
		return Message{}, ErrWindow
	}
	return a.Model(ctx, r)
}
