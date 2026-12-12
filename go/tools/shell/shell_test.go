package shell_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/AraceaeDai/e-agent/go/internal/wirefmt"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
	"github.com/AraceaeDai/e-agent/go/sdk/workspace"
	"github.com/AraceaeDai/e-agent/go/tools/shell"
	"github.com/AraceaeDai/e-agent/go/workspace/local"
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

type optionStubWorkspace struct {
	stubWorkspace
	optCalls []workspace.CommandOptions
}

func (o *optionStubWorkspace) RunWithOptions(_ context.Context, args []string, opts workspace.CommandOptions, onOutput func(stream, text string)) (string, error) {
	cp := append([]string(nil), args...)
	o.got = append(o.got, cp)
	o.optCalls = append(o.optCalls, opts)
	if onOutput != nil {
		onOutput("stdout", "chunk")
	}
	return o.out, o.err
}

var _ workspace.OptionRunner = (*optionStubWorkspace)(nil)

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
		`{"argv":["echo"],"workdir":123}`,
		`{"argv":["echo"],"timeout_sec":"10"}`,
		`{"argv":["echo"],"timeout_sec":1.5}`,
	} {
		msg := reg.Exec(ctx, makeCall("bad", raw), approveAll)
		if msg.Text != "error: invalid arguments" {
			t.Errorf("Exec(%s) = %q, want %q", raw, msg.Text, "error: invalid arguments")
		}
	}
	if len(ws.got) != 0 {
		t.Fatalf("workspace Run should not have been called for invalid args, got %v", ws.got)
	}

	for _, raw := range []string{
		`{"argv":["echo"],"timeout_sec":0}`,
		`{"argv":["echo"],"timeout_sec":-5}`,
		`{"argv":["echo"],"timeout_sec":601}`,
	} {
		msg := reg.Exec(ctx, makeCall("bounds", raw), approveAll)
		if msg.Text != "error: timeout_sec must be between 1 and 600" {
			t.Errorf("Exec(%s) = %q, want timeout bounds error", raw, msg.Text)
		}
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

func TestRunCommandOptionRunnerAndLocalWorkspace(t *testing.T) {
	approveAll := func(string) bool { return true }

	// 1. Verify OptionRunner dispatch for workdir, timeout_sec bounds (1 and 600), and streaming output.
	optWS := &optionStubWorkspace{stubWorkspace: stubWorkspace{source: "opt", out: `{"exit":0}`}}
	optReg := tool.Registry{}
	shell.Register(optReg, optWS)

	msg := optReg.Exec(context.Background(), makeCall("o1", `{"argv":["go","env"],"workdir":"sub","timeout_sec":600}`), approveAll)
	if msg.Text != `{"exit":0}` || len(optWS.optCalls) != 1 {
		t.Fatalf("expected OptionRunner call, got msg=%q calls=%+v", msg.Text, optWS.optCalls)
	}
	if optWS.optCalls[0].Workdir != "sub" || optWS.optCalls[0].Timeout != 600*time.Second {
		t.Fatalf("unexpected CommandOptions: %+v", optWS.optCalls[0])
	}

	var streamed string
	streamCtx := tool.WithOutputFunc(context.Background(), func(chunk string) { streamed += chunk })
	msg = optReg.Exec(streamCtx, makeCall("o2", `{"argv":["echo","hi"],"timeout_sec":1}`), approveAll)
	if msg.Text != `{"exit":0}` || streamed != "chunk" || len(optWS.optCalls) != 2 || optWS.optCalls[1].Timeout != time.Second {
		t.Fatalf("unexpected streamed OptionRunner result: msg=%q streamed=%q calls=%+v", msg.Text, streamed, optWS.optCalls)
	}

	// 2. End-to-end with local.Dir: valid subdir, escaping subdir rejection, and timeout enforcement.
	root := t.TempDir()
	subDir := filepath.Join(root, "pkg", "mod")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "marker.txt"), []byte("in-subdir\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	localReg := tool.Registry{}
	shell.Register(localReg, local.Dir(root))
	ctx := context.Background()

	var readArgv, slowArgv []string
	if runtime.GOOS == "windows" {
		readArgv = []string{"cmd", "/c", "type marker.txt"}
		slowArgv = []string{"powershell", "-NoProfile", "-Command", "Start-Sleep -Seconds 5"}
	} else {
		readArgv = []string{"cat", "marker.txt"}
		slowArgv = []string{"sh", "-c", "sleep 5"}
	}

	okSub := localReg.Exec(ctx, makeCall("l1", wirefmt.Encode(tool.Args{
		"argv":    readArgv,
		"workdir": "pkg/mod",
	})), approveAll)
	var res struct {
		Exit   int    `json:"exit"`
		Stdout string `json:"stdout"`
	}
	if err := json.Unmarshal([]byte(okSub.Text), &res); err != nil {
		t.Fatalf("unmarshal %q: %v", okSub.Text, err)
	}
	if res.Exit != 0 || !strings.Contains(res.Stdout, "in-subdir") {
		t.Fatalf("unexpected local subdir result: %+v", res)
	}

	escaped := localReg.Exec(ctx, makeCall("l2", wirefmt.Encode(tool.Args{
		"argv":    readArgv,
		"workdir": "../outside",
	})), approveAll)
	if !strings.HasPrefix(escaped.Text, "error:") || !strings.Contains(escaped.Text, "escapes workspace root") {
		t.Fatalf("expected workdir escape error, got %q", escaped.Text)
	}

	timedOut := localReg.Exec(ctx, makeCall("l3", wirefmt.Encode(tool.Args{
		"argv":        slowArgv,
		"timeout_sec": 1,
	})), approveAll)
	if !strings.HasPrefix(timedOut.Text, "error:") {
		t.Fatalf("expected timeout error, got %q", timedOut.Text)
	}
}
