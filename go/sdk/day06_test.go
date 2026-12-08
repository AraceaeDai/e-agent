package sdk

import (
	"context"
	"errors"
	"testing"
)

func TestLoop(t *testing.T) {
	a := New()
	a.Limit = 1
	a.Model = func(context.Context, Request) (Message, error) {
		return Message{Role: "assistant", Calls: []Call{call("x", "missing", "{}")}}, nil
	}
	r, err := a.Run(context.Background(), "go")
	if !errors.Is(err, ErrStepLimit) || r.Status != LimitReached || a.History[2].ID != "x" {
		t.Fatal(a.History)
	}
}
