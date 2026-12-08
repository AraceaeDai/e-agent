package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRules(t *testing.T) {
	a := testAgent(t)
	a.Root = t.TempDir()
	for _, v := range []string{"first", "second"} {
		os.WriteFile(filepath.Join(a.Root, "AGENTS.md"), []byte(v), 0600)
		if !strings.Contains(a.prompt().Text, v) {
			t.Fatal()
		}
	}
}
