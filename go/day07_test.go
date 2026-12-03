package agent

import (
	"strings"
	"testing"
)

func TestResume(t *testing.T) {
	a := New()
	a.Dir = t.TempDir()
	a.History = []Message{{Role: "assistant", Calls: []Call{call("x", "edit_file", "{}")}}}
	if e := a.save(); e != nil {
		t.Fatal(e)
	}
	id := a.ID
	a.Session = Session{}
	if !strings.Contains(a.resume(id), "unknown") || a.History[1].ID != "x" {
		t.Fatal()
	}
	if a.resume("../x") == "" || a.ID != id {
		t.Fatal()
	}
}
