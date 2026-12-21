package sdk

import (
	"context"
	"errors"
	"testing"
)

func TestRetry(t *testing.T) {
	a := New()
	a.Model = func(_ context.Context, q Request) (Message, error) {
		if len(q.Messages) != len(a.History)+2 {
			t.Fatal(q)
		}
		if q.Messages[len(q.Messages)-1].Text == "fail" {
			return Message{}, context.Canceled
		}
		return Message{Role: "assistant", Text: "ok"}, nil
	}
	for _, s := range []string{"first", "fail", "again"} {
		a.Run(context.Background(), s)
	}
	if len(a.History) != 4 {
		t.Fatal(a.History)
	}
}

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

func TestCancelled(t *testing.T) {
	a := NewAt(t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a.Model = func(context.Context, Request) (Message, error) { t.Fatal("unexpected request"); return Message{}, nil }
	if r, err := a.Run(ctx, "stop"); err != context.Canceled || r.Status != Cancelled {
		t.Fatal(r, err)
	}
}
