package sdk

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/internal/fileio"
	"github.com/AraceaeDai/e-agent/go/internal/wirefmt"
)

func TestEdit(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "x")
	os.WriteFile(p, []byte("bad"), 0600)
	r := NewAt(d).Tools
	c := call("a", "edit_file", wirefmt.Encode(Args{"path": "x", "version": fileio.Hash("bad"), "old": "bad", "new": "good"}))
	m := r.Exec(context.Background(), c, func(string) bool { os.WriteFile(p, []byte("other"), 0600); return true })
	if !strings.Contains(m.Text, "reread") {
		t.Fatal(m)
	}
	if _, e := fileio.Read(d, "../x"); e == nil {
		t.Fatal()
	}
}
