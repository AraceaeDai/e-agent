package agent

import (
	"bytes"
	"strings"
	"testing"
)

func TestCLI(t *testing.T) {
	t.Setenv("OPENAI_MODEL", "")
	var b bytes.Buffer
	Run(strings.NewReader("a\n\n/bad\n/help\nb"), &b)
	for _, s := range []string{"unknown", "/exit", "OPENAI_MODEL"} {
		if !strings.Contains(b.String(), s) {
			t.Fatal(b.String())
		}
	}
}
