package agent

import (
	"context"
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
		a.Ask(context.Background(), s)
	}
	if len(a.History) != 4 {
		t.Fatal(a.History)
	}
}
