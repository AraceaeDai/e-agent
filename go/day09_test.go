package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkill(t *testing.T) {
	a := New()
	a.Out = os.Stdout
	a.Root = t.TempDir()
	d := filepath.Join(a.Root, ".agents", "skills", "review")
	os.MkdirAll(d, 0700)
	os.WriteFile(filepath.Join(d, "SKILL.md"), []byte("---\nname: review\ndescription: check\n---\nunique body"), 0600)
	if strings.Contains(a.prompt().Text, "unique body") {
		t.Fatal()
	}
	t.Log(a.local("/skill review"), a.Root)
	if !strings.Contains(a.prompt().Text, "unique body") || strings.Contains(a.prompt().Text, "unique body") {
		t.Fatal()
	}
}
