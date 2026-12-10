package cli

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
)

func TestStreamOnce(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	a.Stream = func(_ context.Context, _ sdk.Request, emit func(sdk.Delta)) (sdk.Message, error) {
		emit(sdk.Delta{Text: "unique reply"})
		return sdk.Message{Role: "assistant", Text: "unique reply"}, nil
	}
	var out bytes.Buffer
	repl(a, strings.NewReader("hi\n/exit\n"), &out)
	if strings.Count(out.String(), "unique reply") != 1 {
		t.Fatal(out.String())
	}
}

func TestInteractiveCancel(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	ready := make(chan struct{})
	a.Model = func(ctx context.Context, _ sdk.Request) (sdk.Message, error) {
		close(ready)
		<-ctx.Done()
		return sdk.Message{}, ctx.Err()
	}
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	var out bytes.Buffer
	done := make(chan struct{})
	go func() { defer close(done); console(a, r, &out, true) }()
	go func() {
		io.WriteString(w, "hi\n")
		<-ready
		io.WriteString(w, "/steer change\n/follow later\n/cancel\n")
		w.Close()
	}()
	select {
	case <-done:
		for _, s := range []string{"canceled", "change", "later"} {
			if !strings.Contains(out.String(), s) {
				t.Fatal(out.String())
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("interactive cancellation stalled")
	}
}

func TestConsoleStructuredApprovalSessionAllow(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	runs := 0
	a.Tools["probe"] = sdk.Tool{
		Source: "/repo",
		Schema: tool.Schema(""),
		Risk:   true,
		Preview: func(sdk.Args) (string, error) {
			return "probe preview", nil
		},
		Run: func(context.Context, sdk.Args) (string, error) {
			runs++
			return "ok", nil
		},
	}
	step := 0
	a.Model = func(_ context.Context, q sdk.Request) (sdk.Message, error) {
		step++
		switch step {
		case 1:
			return sdk.Message{Role: "assistant", Calls: []sdk.Call{{ID: "c1", Fn: sdk.Function{Name: "probe", Arguments: "{}"}}}}, nil
		case 2:
			return sdk.Message{Role: "assistant", Calls: []sdk.Call{{ID: "c2", Fn: sdk.Function{Name: "probe", Arguments: "{}"}}}}, nil
		case 3:
			return sdk.Message{Role: "assistant", Text: "turn1-done"}, nil
		case 4:
			return sdk.Message{Role: "assistant", Calls: []sdk.Call{{ID: "c3", Fn: sdk.Function{Name: "probe", Arguments: "{}"}}}}, nil
		default:
			return sdk.Message{Role: "assistant", Text: "turn2-done"}, nil
		}
	}

	prevApproverCalled := false
	prevApprover := func(context.Context, sdk.ApprovalRequest) (sdk.ApprovalDecision, error) {
		prevApproverCalled = true
		return sdk.Deny, nil
	}
	a.Approver = prevApprover

	var out bytes.Buffer
	// Turn 1 answers "a" (allow for session), so c2 and turn 2's c3 must not re-prompt.
	console(a, strings.NewReader("first\na\nsecond\n/exit\n"), &out, false)

	if runs != 3 {
		t.Fatalf("expected 3 tool runs, got %d; output:\n%s", runs, out.String())
	}
	if got := strings.Count(out.String(), "Approve? [y/a/N]"); got != 1 {
		t.Fatalf("expected exactly 1 approval prompt, got %d; output:\n%s", got, out.String())
	}
	if prevApproverCalled {
		t.Fatal("previous approver should not be called during console turn")
	}
	if a.Approver == nil {
		t.Fatal("expected previous Approver to be restored after console")
	}
	if a.Policy != nil {
		t.Fatal("expected nil Policy to be restored after console")
	}
}

func TestConsolePreservesCallerPolicy(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	pol := policy.NewPolicy(policy.DenyToolRule("probe"))
	a.Policy = pol
	runs := 0
	a.Tools["probe"] = sdk.Tool{
		Schema: tool.Schema(""),
		Risk:   true,
		Run: func(context.Context, sdk.Args) (string, error) {
			runs++
			return "ok", nil
		},
	}
	a.Model = func(_ context.Context, q sdk.Request) (sdk.Message, error) {
		last := q.Messages[len(q.Messages)-1]
		if last.Role == "tool" {
			return sdk.Message{Role: "assistant", Text: last.Text}, nil
		}
		return sdk.Message{Role: "assistant", Calls: []sdk.Call{{ID: "c1", Fn: sdk.Function{Name: "probe", Arguments: "{}"}}}}, nil
	}
	var out bytes.Buffer
	console(a, strings.NewReader("go\n/exit\n"), &out, false)
	if runs != 0 {
		t.Fatalf("expected DenyToolRule to prevent execution, got %d runs", runs)
	}
	if strings.Contains(out.String(), "Approve?") {
		t.Fatalf("expected DenyToolRule to reject without prompting, got:\n%s", out.String())
	}
	if a.Policy != pol {
		t.Fatal("expected caller Policy to be preserved")
	}
}
