package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"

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
