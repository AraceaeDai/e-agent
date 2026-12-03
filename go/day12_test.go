package agent

import (
	"context"
	"testing"
)

func TestOverflow(t *testing.T) {
	a := longChat()
	n := 0
	a.Model = func(_ context.Context, q Request) (Message, error) {
		if len(q.Tools) == 0 {
			return Message{Text: "short"}, nil
		}
		n++
		return Message{}, ErrWindow
	}
	a.Ask(context.Background(), "next")
	if n != 2 || a.Cut != 2 {
		t.Fatal(n, a.Cut)
	}
	a.Window = 1
	a.Ask(context.Background(), "large")
	if n != 2 {
		t.Fatal(n)
	}
}
