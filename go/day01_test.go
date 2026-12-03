package agent

import (
	"bytes"
	"strings"
	"testing"
)

func TestCLI(t *testing.T) {
	t.Setenv("OPENAI_MODEL", "")
	d := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", d)
	t.Setenv("AppData", d)
	var b bytes.Buffer
	New().repl(strings.NewReader("a\n\n/bad\n/help\nb"), &b)
	for _, s := range []string{"unknown", "/exit", "OPENAI_MODEL"} {
		if !strings.Contains(b.String(), s) {
			t.Fatal(b.String())
		}
	}
}
