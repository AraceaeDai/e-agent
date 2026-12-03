package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEdit(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "x")
	os.WriteFile(p, []byte("bad"), 0600)
	r := Registry{}
	Workspace(r, d)
	c := call("a", "edit_file", encode(Args{"path": "x", "version": hash("bad"), "old": "bad", "new": "good"}))
	m := r.Exec(context.Background(), c, func(string) bool { os.WriteFile(p, []byte("other"), 0600); return true })
	if !strings.Contains(m.Text, "reread") {
		t.Fatal(m)
	}
	if _, e := read(d, "../x"); e == nil {
		t.Fatal()
	}
}
