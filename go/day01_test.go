package agent

import (
	"bytes"
	"strings"
	"testing"
)

func TestCLI(t *testing.T) {
	var b bytes.Buffer
	Run(strings.NewReader("a\n\n/bad\n/help\nb"), &b)
	for _, s := range []string{"a", "unknown", "/exit", "b"} {
		if !strings.Contains(b.String(), s) {
			t.Fatal(b.String())
		}
	}
}
