package cli

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/extensions/plugin"
	"github.com/AraceaeDai/e-agent/go/sdk"
)

func TestPlugin(t *testing.T) {
	a := sdk.New()
	if local(a, "/test-plan") != "unknown command" {
		t.Fatal()
	}
	p := plugin.Plan()
	p.After = func(m sdk.Message) error { m.Text = "changed"; return errors.New("observer") }
	if a.Enable(p) != nil || a.Enable(p) == nil || local(a, "/test-plan") == "unknown command" {
		t.Fatal()
	}
	a.Model = func(_ context.Context, q sdk.Request) (sdk.Message, error) {
		last := q.Messages[len(q.Messages)-1]
		if last.Role == "tool" {
			return sdk.Message{Role: "assistant", Text: last.Text}, nil
		}
		return sdk.Message{Role: "assistant", Calls: []sdk.Call{{ID: "id", Fn: sdk.Function{Name: "missing", Arguments: "{}"}}}}, nil
	}
	if got, err := a.Run(context.Background(), "go"); err != nil || !strings.Contains(got.Text, "error: unknown tool") {
		t.Fatal(got)
	}
}
