package cli

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"eagent/sdk"
)

func TestStreamOnce(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	a.Stream = func(_ context.Context, _ sdk.Request, emit func(sdk.Delta)) (sdk.Message, error) {
		emit(sdk.Delta{Text: "unique reply"})
		return sdk.Message{Role: "assistant", Text: "unique reply"}, nil
	}
	var out bytes.Buffer
	repl(a, strings.NewReader("hi\n/exit\n"), &out)
	if strings.Count(out.String(), "unique reply") != 1 {
		t.Fatal(out.String())
	}
}

func TestInteractiveCancel(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	ready := make(chan struct{})
	a.Model = func(ctx context.Context, _ sdk.Request) (sdk.Message, error) {
		close(ready)
		<-ctx.Done()
		return sdk.Message{}, ctx.Err()
	}
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	var out bytes.Buffer
	done := make(chan struct{})
	go func() { defer close(done); console(a, r, &out, true) }()
	go func() {
		io.WriteString(w, "hi\n")
		<-ready
		io.WriteString(w, "/steer change\n/follow later\n/cancel\n")
		w.Close()
	}()
	select {
	case <-done:
		for _, s := range []string{"canceled", "change", "later"} {
			if !strings.Contains(out.String(), s) {
				t.Fatal(out.String())
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("interactive cancellation stalled")
	}
}
