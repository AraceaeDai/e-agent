package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/extensions/plugin"
	"github.com/AraceaeDai/e-agent/go/sdk"
)

func TestCLI(t *testing.T) {
	t.Setenv("OPENAI_MODEL", "")
	d := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", d)
	t.Setenv("AppData", d)
	var b bytes.Buffer
	repl(sdk.New(), strings.NewReader("a\n\n/bad\n/help\nb"), &b)
	for _, s := range []string{"unknown", "/exit", "OPENAI_MODEL"} {
		if !strings.Contains(b.String(), s) {
			t.Fatal(b.String())
		}
	}
}

func TestCLIAnswer(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	a.Model = func(context.Context, sdk.Request) (sdk.Message, error) {
		return sdk.Message{Role: "assistant", Text: "hello"}, nil
	}
	var out bytes.Buffer
	repl(a, strings.NewReader("hi\n/exit\n"), &out)
	if !strings.Contains(out.String(), "Model: hello") {
		t.Fatal(out.String())
	}
}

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
