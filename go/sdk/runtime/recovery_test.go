package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/internal/output"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func TestFailedEvidence(t *testing.T) {
	a := testAgent(t)
	a.record(model.Call{ID: "x", Fn: model.Function{Name: "run_command", Arguments: "{}"}}, model.Message{Text: `{"exit":1}`})
	if !strings.Contains(output.Result("fixed", a.LastCommand, a.Edited, nil), "FAILED") {
		t.Fatal(output.Result("fixed", a.LastCommand, a.Edited, nil))
	}
	a.record(model.Call{ID: "w", Fn: model.Function{Name: "write_file", Arguments: `{"path":"a.go","content":"x"}`}}, model.Message{Text: "--- /dev/null\n+++ b/a.go\n"})
	if !a.Edited || a.LastCommand != "" || a.LastExit != nil {
		t.Fatalf("expected write_file to set Edited and reset command state, got Edited=%v LastCommand=%q LastExit=%v", a.Edited, a.LastCommand, a.LastExit)
	}
}

func TestSaveRollback(t *testing.T) {
	a := longChat(t)
	a.Dir = filepath.Join(t.TempDir(), "file")
	if e := os.WriteFile(a.Dir, []byte("blocked"), 0600); e != nil {
		t.Fatal(e)
	}
	a.Model = func(context.Context, model.Request) (model.Message, error) { return model.Message{Text: "brief"}, nil }
	if a.Compact(context.Background()) == nil || a.Cut != 0 || a.Summary != "" {
		t.Fatal("changed view after failed save")
	}
}
