package agent

import (
	"context"
	"errors"
	"testing"
)

func TestPlugin(t *testing.T) {
	a := New()
	if a.local("/test-plan") != "unknown command" {
		t.Fatal()
	}
	p := plan()
	p.After = func(m Message) error { m.Text = "changed"; return errors.New("observer") }
	if a.Enable(p) != nil || a.Enable(p) == nil || a.local("/test-plan") == "unknown command" {
		t.Fatal()
	}
	m := a.execute(context.Background(), call("id", "missing", "{}"))
	if m.Text != "error: unknown tool" {
		t.Fatal(m)
	}
}
