package runtime

import (
	"context"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func TestOverflow(t *testing.T) {
	a := longChat(t)
	n := 0
	a.Model = func(_ context.Context, q model.Request) (model.Message, error) {
		if len(q.Tools) == 0 {
			return model.Message{Text: "short"}, nil
		}
		n++
		return model.Message{}, model.ErrWindow
	}
	a.Run(context.Background(), "next")
	if n != 2 || a.Cut != 2 {
		t.Fatal(n, a.Cut)
	}
	a.Window = 1
	a.Run(context.Background(), "large")
	if n != 2 {
		t.Fatal(n)
	}
}
