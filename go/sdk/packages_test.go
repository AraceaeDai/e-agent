package sdk_test

import (
	"context"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func TestPublicPackages(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	a.Model = func(context.Context, model.Request) (model.Message, error) {
		return model.Message{Role: "assistant", Text: "ok"}, nil
	}
	var last event.Event
	a.OnEvent = func(e event.Event) { last = e }
	r, err := a.Run(context.Background(), "hello")
	if err != nil || r.Text != "ok" || last.Kind != event.RunFinished || last.RunID != r.RunID {
		t.Fatal(r, last, err)
	}
}

type remote struct{ calls int }

func (*remote) Source() string { return "test" }

func (*remote) Read(string) (string, error) { return "remote contents", nil }

func (*remote) Search(context.Context, string) (string, error) { panic("unexpected search") }

func (*remote) Edit(string, string, string, string, bool) (string, error) { panic("unexpected edit") }

func (w *remote) Run(context.Context, []string) (string, error) { w.calls++; return `{"exit":0}`, nil }

func TestInjectedWorkspace(t *testing.T) {
	w := &remote{}
	a := sdk.NewWith(t.TempDir(), nil, w)
	ctx := context.Background()
	read := sdk.Call{ID: "r", Fn: sdk.Function{Name: "read_file", Arguments: `{"path":"missing"}`}}
	if got := a.Tools.Exec(ctx, read, nil); !strings.Contains(got.Text, "remote contents") {
		t.Fatal(got)
	}
	run := sdk.Call{ID: "c", Fn: sdk.Function{Name: "run_command", Arguments: `{"argv":["test"]}`}}
	a.Tools.Exec(ctx, run, nil)
	if w.calls != 0 {
		t.Fatal("ran without approval")
	}
	a.Tools.Exec(ctx, run, func(details string) bool { return strings.Contains(details, w.Source()) })
	if w.calls != 1 {
		t.Fatal(w.calls)
	}
}
