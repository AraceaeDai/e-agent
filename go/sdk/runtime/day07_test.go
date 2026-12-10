package runtime

import (
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
)

func TestResume(t *testing.T) {
	a := testAgent(t)
	a.Dir = t.TempDir()
	a.History = []model.Message{{Role: "assistant", Calls: []model.Call{{ID: "x", Fn: model.Function{Name: "edit_file", Arguments: "{}"}}}}}
	if e := a.save(); e != nil {
		t.Fatal(e)
	}
	id := a.ID
	a.Session = session.Session{}
	if pending, err := a.Resume(id); err != nil || len(pending) != 1 || !strings.Contains(pending[0].Text, "unknown") || a.History[1].ID != "x" {
		t.Fatal()
	}
	if _, err := a.Resume("../x"); err == nil || a.ID != id {
		t.Fatal()
	}
}
