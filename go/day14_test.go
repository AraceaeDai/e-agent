package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func fixture(t *testing.T) *Agent {
	d := t.TempDir()
	for _, p := range []string{"go.mod", "add.go", "add_test.go"} {
		b, e := os.ReadFile(filepath.Join("testdata", "calculator", p))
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
	argv := encode(Args{"argv": []string{"go", "test", "./..."}})
	var steps []Call
	if native {
		steps = append(steps, call("fail", "run_command", argv), call("find", "search", encode(Args{"query": "func Add"})))
	}
	steps = append(steps, call("read", "read_file", encode(Args{"path": "add.go"})), call("edit", "edit_file", ""))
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
			c.Fn.Arguments = encode(Args{"path": "add.go", "version": parts[1], "old": "a - b", "new": "a + b"})
		}
		return Message{Role: "assistant", Calls: []Call{c}}, nil
	}
	if got := a.Ask(ctx, "repair"); !strings.Contains(got, "finished") {
		t.Fatal(got)
	}
	s, e := read(a.Root, "add.go")
	if e != nil || !strings.Contains(s, "a + b") {
		t.Fatal(s, e)
	}
	b := NewAt(a.Root)
	b.Dir = a.Dir
	if v := b.resume(a.ID); !strings.Contains(v, "resumed") {
		t.Fatal(v)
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
	if !strings.Contains(b.Ask(ctx, "explain"), "a + b") {
		t.Fatal("missing evidence")
	}
	t.Log(results)
}
func TestCancelled(t *testing.T) {
	a := NewAt(t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a.Model = func(context.Context, Request) (Message, error) { t.Fatal("unexpected request"); return Message{}, nil }
	a.Ask(ctx, "stop")
}
func TestWire(t *testing.T) {
	var w strings.Builder
	send := wire(&w, strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{}}\n"), func() {})
	if _, e := send(context.Background(), "tools/list", Args{}); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(w.String(), "tools/list") {
		t.Fatal()
	}
}
func TestFailedEvidence(t *testing.T) {
	a := New()
	a.record(call("x", "run_command", "{}"), Message{Text: `{"exit":1}`})
	if !strings.Contains(a.report("fixed"), "FAILED") {
		t.Fatal(a.report("fixed"))
	}
}
func TestSaveRollback(t *testing.T) {
	a := longChat()
	a.Dir = filepath.Join(t.TempDir(), "file")
	if e := os.WriteFile(a.Dir, []byte("blocked"), 0600); e != nil {
		t.Fatal(e)
	}
	a.Model = func(context.Context, Request) (Message, error) { return Message{Text: "brief"}, nil }
	if a.compact(context.Background()) == nil || a.Cut != 0 || a.Summary != "" {
		t.Fatal("changed view after failed save")
	}
}
func TestPagination(t *testing.T) {
	r := Registry{}
	pages := 0
	e := discover(context.Background(), r, "demo", func(_ context.Context, _ string, p Args) (Args, error) {
		pages++
		if pages == 1 {
			return Args{"tools": []any{}, "nextCursor": "two"}, nil
		}
		if p["cursor"] != "two" {
			t.Fatal(p)
		}
		return Args{"tools": []any{Args{"name": "late", "inputSchema": schema("")}}}, nil
	})
	if e != nil || pages != 2 || r["demo__late"].Run == nil {
		t.Fatal(e)
	}
}
