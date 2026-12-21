package sdk

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/internal/fileio"
	"github.com/AraceaeDai/e-agent/go/internal/wirefmt"
)

func fixture(t *testing.T) *Agent {
	d := t.TempDir()
	for _, p := range []string{"go.mod", "add.go", "add_test.go"} {
		b, e := os.ReadFile(filepath.Join("..", "testdata", "calculator", p))
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(filepath.Join(d, p), b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	a := NewAt(d)
	a.Dir = t.TempDir()
	a.Approve = yes
	return a
}

func TestRepair(t *testing.T) {
	if runtime.GOOS == "js" {
		t.Skip("requires native go test subprocess")
	}
	repair(t, true)
}

func TestEditAndResume(t *testing.T) { repair(t, false) }

func repair(t *testing.T, native bool) {
	a := fixture(t)
	ctx := context.Background()
	argv := wirefmt.Encode(Args{"argv": []string{"go", "test", "./..."}})
	var steps []Call
	if native {
		steps = append(steps, call("fail", "run_command", argv), call("find", "search", wirefmt.Encode(Args{"query": "func Add"})))
	}
	steps = append(steps, call("read", "read_file", wirefmt.Encode(Args{"path": "add.go"})), call("edit", "edit_file", ""))
	if native {
		steps = append(steps, call("pass", "run_command", argv))
	}
	i := 0
	a.Model = func(_ context.Context, q Request) (Message, error) {
		if i == len(steps) {
			return Message{Role: "assistant", Text: "finished"}, nil
		}
		c := steps[i]
		i++
		if c.ID == "edit" {
			parts := strings.Fields(q.Messages[len(q.Messages)-1].Text)
			if len(parts) < 2 || parts[0] != "version" {
				t.Fatal(parts)
			}
			c.Fn.Arguments = wirefmt.Encode(Args{"path": "add.go", "version": parts[1], "old": "a - b", "new": "a + b"})
		}
		return Message{Role: "assistant", Calls: []Call{c}}, nil
	}
	if got, err := a.Run(ctx, "repair"); err != nil || got.Text != "finished" {
		t.Fatal(got, err)
	}
	s, e := fileio.Read(a.Root, "add.go")
	if e != nil || !strings.Contains(s, "a + b") {
		t.Fatal(s, e)
	}
	b := NewAt(a.Root)
	b.Dir = a.Dir
	if _, err := b.Resume(a.ID); err != nil {
		t.Fatal(err)
	}
	results := map[string]string{}
	for _, m := range b.History {
		if m.Role == "tool" {
			results[m.ID] = m.Text
		}
	}
	if !strings.Contains(results["edit"], "a + b") {
		t.Fatal(results)
	}
	if native && (!strings.Contains(results["fail"], `"exit":1`) || !strings.Contains(results["pass"], `"exit":0`) || !strings.Contains(results["find"], "add.go:")) {
		t.Fatal(results)
	}
	b.Model = func(_ context.Context, q Request) (Message, error) {
		return Message{Role: "assistant", Text: fmt.Sprint(q.Messages)}, nil
	}
	if got, err := b.Run(ctx, "explain"); err != nil || !strings.Contains(got.Text, "a + b") {
		t.Fatal("missing evidence")
	}
	t.Log(results)
}

func yes(string) bool { return true }
func call(id, name, args string) Call {
	return Call{ID: id, Type: "function", Fn: Function{Name: name, Arguments: args}}
}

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
