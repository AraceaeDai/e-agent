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

func TestSkill(t *testing.T) {
	a := testAgent(t)

	a.Root = t.TempDir()
	d := filepath.Join(a.Root, ".agents", "skills", "review")
	os.MkdirAll(d, 0700)
	os.WriteFile(filepath.Join(d, "SKILL.md"), []byte("---\nname: review\ndescription: check\n---\nunique body"), 0600)
	if strings.Contains(a.prompt().Text, "unique body") {
		t.Fatal()
	}
	t.Log(a.SelectSkill("review"), a.Root)
	if !strings.Contains(a.prompt().Text, "unique body") || strings.Contains(a.prompt().Text, "unique body") {
		t.Fatal()
	}
}
