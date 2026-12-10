package shell_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/internal/wirefmt"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
	"github.com/AraceaeDai/e-agent/go/sdk/workspace"
	"github.com/AraceaeDai/e-agent/go/tools/shell"
)

type stubWorkspace struct {
	source string
	got    [][]string
	out    string
	err    error
}

func (s *stubWorkspace) Source() string                                            { return s.source }
func (s *stubWorkspace) Search(context.Context, string) (string, error)            { return "", nil }
func (s *stubWorkspace) Read(string) (string, error)                               { return "", nil }
func (s *stubWorkspace) Edit(string, string, string, string, bool) (string, error) { return "", nil }
func (s *stubWorkspace) Run(_ context.Context, args []string) (string, error) {
	cp := append([]string(nil), args...)
	s.got = append(s.got, cp)
	return s.out, s.err
}

var _ workspace.Workspace = (*stubWorkspace)(nil)

func makeCall(id, rawArgs string) model.Call {
	return model.Call{ID: id, Type: "function", Fn: model.Function{Name: "run_command", Arguments: rawArgs}}
}

func TestRunCommandValidation(t *testing.T) {
	ws := &stubWorkspace{source: "stub", out: `{"exit":0}`}
	reg := tool.Registry{}
	shell.Register(reg, ws)

	if _, ok := reg["run_command"]; !ok {
		t.Fatal("expected run_command to be registered")
	}
	if !reg["run_command"].Risk {
		t.Fatal("expected run_command to require approval (Risk=true)")
	}

	ctx := context.Background()
	approveAll := func(string) bool { return true }
	for _, raw := range []string{
		`{}`,
		`{"argv":"echo hi"}`,
		`{"argv":[1,2]}`,
		`{"argv":["echo"],"extra":true}`,
	} {
		msg := reg.Exec(ctx, makeCall("bad", raw), approveAll)
		if msg.Text != "error: invalid arguments" {
			t.Errorf("Exec(%s) = %q, want %q", raw, msg.Text, "error: invalid arguments")
		}
	}
	if len(ws.got) != 0 {
		t.Fatalf("workspace Run should not have been called for invalid args, got %v", ws.got)
	}
}

func TestRunCommandApprovalAndExecution(t *testing.T) {
	ws := &stubWorkspace{source: "/repo", out: `{"exit":0,"stdout":"ok\n","stderr":""}`}
	reg := tool.Registry{}
	shell.Register(reg, ws)
	ctx := context.Background()

	args := wirefmt.Encode(tool.Args{"argv": []string{"go", "test", "./..."}})

	// Denied approval prevents execution.
	var detailSeen string
	denied := reg.Exec(ctx, makeCall("c1", args), func(detail string) bool {
		detailSeen = detail
		return false
	})
	if denied.Text != "error: denied" {
		t.Fatalf("expected denied error, got %q", denied.Text)
	}
	if !strings.Contains(detailSeen, "/repo") || !strings.Contains(detailSeen, "run_command") {
		t.Fatalf("unexpected approval detail: %q", detailSeen)
	}
	if len(ws.got) != 0 {
		t.Fatalf("expected 0 executions on denial, got %v", ws.got)
	}

	// Approved execution passes exact argv to workspace.
	okMsg := reg.Exec(ctx, makeCall("c2", args), func(string) bool { return true })
	if okMsg.Text != ws.out {
		t.Fatalf("got %q, want %q", okMsg.Text, ws.out)
	}
	wantArgv := []string{"go", "test", "./..."}
	if len(ws.got) != 1 || !reflect.DeepEqual(ws.got[0], wantArgv) {
		t.Fatalf("workspace got %v, want [%v]", ws.got, wantArgv)
	}

	// Workspace error is surfaced with error prefix.
	ws.err = errors.New("command failed to start")
	errMsg := reg.Exec(ctx, makeCall("c3", args), func(string) bool { return true })
	if errMsg.Text != "error: command failed to start" {
		t.Fatalf("got %q, want error message", errMsg.Text)
	}
}
