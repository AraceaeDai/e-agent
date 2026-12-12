package sdk_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
)

func TestSDKRunAndResume(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	a.Dir = t.TempDir()
	installLookup(t, a)

	var events []sdk.Event
	a.OnEvent = func(e sdk.Event) { events = append(events, e) }
	a.Model = func(_ context.Context, q sdk.Request) (sdk.Message, error) {
		if q.Messages[len(q.Messages)-1].Role == "user" {
			return sdk.Message{Role: "assistant", Calls: []sdk.Call{{ID: "c", Fn: sdk.Function{Name: "lookup", Arguments: `{"query":"xyz"}`}}}}, nil
		}
		return sdk.Message{Role: "assistant", Text: "done"}, nil
	}
	r, err := a.Run(context.Background(), "find")
	if err != nil || r.Status != sdk.Completed || r.Text != "done" || r.RunID == "" || r.SessionID == "" {
		t.Fatal(r, err)
	}
	want := []sdk.EventKind{sdk.RunStarted, sdk.BudgetEstimated, sdk.ToolRequested, sdk.ToolResult, sdk.BudgetEstimated, sdk.RunFinished}
	if len(events) != len(want) {
		t.Fatal(events)
	}
	for i, e := range events {
		if e.Kind != want[i] || e.RunID != r.RunID || e.Sequence != i+1 {
			t.Fatal(e)
		}
	}
	if events[3].Text != "found" || events[3].CallID != "c" || events[5].Status != r.Status {
		t.Fatal(events)
	}
	b := sdk.NewAt(a.Root)
	b.Dir = a.Dir
	if pending, err := b.Resume(r.SessionID); err != nil || len(pending) != 0 || len(b.History) != 4 {
		t.Fatal(pending, err, b.History)
	}
	if _, err := b.Resume("../bad"); err == nil || b.ID != r.SessionID {
		t.Fatal("invalid resume changed session")
	}
	b.Model = func(context.Context, sdk.Request) (sdk.Message, error) {
		return sdk.Message{Role: "assistant", Text: "again"}, nil
	}
	next, err := b.Run(context.Background(), "again")
	if err != nil || next.RunID == r.RunID || next.SessionID != r.SessionID {
		t.Fatal(next, err)
	}
}

func TestSDKTermination(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	var last sdk.Event
	a.OnEvent = func(e sdk.Event) { last = e }
	check := func(ctx context.Context, want sdk.Status, cause error) {
		t.Helper()
		r, err := a.Run(ctx, "x")
		if r.Status != want || !errors.Is(err, cause) || last.Kind != sdk.RunFinished || last.Status != want || last.RunID != r.RunID {
			t.Fatal(r, err, last)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	check(ctx, sdk.Cancelled, context.Canceled)
	a.Limit = 0
	check(context.Background(), sdk.LimitReached, sdk.ErrStepLimit)
	a.Limit = 1
	failure := errors.New("offline")
	a.Model = func(context.Context, sdk.Request) (sdk.Message, error) { return sdk.Message{}, failure }
	check(context.Background(), sdk.Failed, failure)
	failure = context.DeadlineExceeded // Provider timeout with an active caller context.
	check(context.Background(), sdk.Failed, failure)
	a.Dir = filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(a.Dir, nil, 0600); err != nil {
		t.Fatal(err)
	}
	a.Model = func(context.Context, sdk.Request) (sdk.Message, error) {
		return sdk.Message{Role: "assistant", Text: "answer"}, nil
	}
	r, err := a.Run(context.Background(), "x")
	if err == nil || r.Text != "answer" || r.Status != sdk.Failed || last.Status != sdk.Failed {
		t.Fatal(r, err, last)
	}
}

func TestCancelBetweenToolsKeepsHistoryPaired(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	a.Dir = t.TempDir()
	installLookup(t, a)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.OnEvent = func(e sdk.Event) {
		if e.Kind == sdk.ToolResult {
			cancel()
		}
	}
	a.Model = func(context.Context, sdk.Request) (sdk.Message, error) {
		fn := sdk.Function{Name: "lookup", Arguments: `{"query":"xyz"}`}
		return sdk.Message{Role: "assistant", Calls: []sdk.Call{{ID: "a", Fn: fn}, {ID: "b", Fn: fn}}}, nil
	}
	r, err := a.Run(ctx, "search")
	if !errors.Is(err, context.Canceled) || r.Status != sdk.Cancelled || len(a.History) != 4 || a.History[3].ID != "b" {
		t.Fatal(r, err, a.History)
	}
	if pending, err := a.Resume(r.SessionID); err != nil || len(pending) != 0 {
		t.Fatal(pending, err)
	}
}

func TestSDKCommandEvidenceAndApproval(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	a.Tools = sdk.Registry{}
	ran := 0
	err := a.Tools.Add("run_command", sdk.Tool{Risk: true, Schema: sdk.Args{"type": "object", "properties": sdk.Args{}}, Run: func(context.Context, sdk.Args) (string, error) { ran++; return `{"exit":7}`, nil }})
	if err != nil {
		t.Fatal(err)
	}
	a.Model = func(_ context.Context, q sdk.Request) (sdk.Message, error) {
		if q.Messages[len(q.Messages)-1].Role == "user" {
			return sdk.Message{Role: "assistant", Calls: []sdk.Call{{ID: q.Messages[len(q.Messages)-1].Text, Fn: sdk.Function{Name: "run_command", Arguments: "{}"}}}}, nil
		}
		return sdk.Message{Role: "assistant", Text: "done"}, nil
	}
	denied, err := a.Run(context.Background(), "deny")
	if err != nil || ran != 0 || denied.LastExit != nil {
		t.Fatal(denied, err)
	}
	a.Approve = func(string) bool { return true }
	r, err := a.Run(context.Background(), "allow")
	if err != nil || ran != 1 || r.Status != sdk.Completed || r.LastExit == nil || *r.LastExit != 7 {
		t.Fatal(r, err, ran)
	}
}

func installLookup(t *testing.T, a *sdk.Agent) {
	t.Helper()
	err := a.Tools.Add("lookup", sdk.Tool{Schema: sdk.Args{"type": "object", "properties": sdk.Args{"query": sdk.Args{"type": "string"}}}, Run: func(context.Context, sdk.Args) (string, error) { return "found", nil }})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSDKReadSkillDefaultWindowAndPlanModeRules(t *testing.T) {
	root := t.TempDir()
	skillDir := filepath.Join(root, ".agents", "skills", "triage")
	if err := os.MkdirAll(skillDir, 0700); err != nil {
		t.Fatal(err)
	}
	skillContent := "---\nname: triage\ndescription: diagnose issues\n---\nStep 1: reproduce the failure."
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skillContent), 0600); err != nil {
		t.Fatal(err)
	}

	a := sdk.NewAt(root)
	spec, ok := a.Tools["read_skill"]
	if !ok || spec.Risk {
		t.Fatalf("expected read_skill registered with Risk=false, got ok=%v spec=%+v", ok, spec)
	}

	var toolOut string
	a.Model = func(_ context.Context, q sdk.Request) (sdk.Message, error) {
		last := q.Messages[len(q.Messages)-1]
		if last.Role == "user" {
			return sdk.Message{
				Role:  "assistant",
				Calls: []sdk.Call{{ID: "sk1", Fn: sdk.Function{Name: "read_skill", Arguments: `{"name":"triage"}`}}},
			}, nil
		}
		toolOut = last.Text
		return sdk.Message{Role: "assistant", Text: "loaded"}, nil
	}
	res, err := a.Run(context.Background(), "load triage skill")
	if err != nil || res.Text != "loaded" {
		t.Fatalf("Run failed: res=%+v err=%v", res, err)
	}
	if !strings.Contains(toolOut, "Step 1: reproduce the failure.") {
		t.Fatalf("expected skill body in read_skill output, got %q", toolOut)
	}

	if got := sdk.DefaultWindow("gpt-5"); got != 256000 {
		t.Fatalf("DefaultWindow(gpt-5) = %d, want 256000", got)
	}
	if got := sdk.DefaultWindow("claude-sonnet-4-5"); got != 200000 {
		t.Fatalf("DefaultWindow(claude-sonnet-4-5) = %d, want 200000", got)
	}
	if got := sdk.DefaultWindow("unknown-model"); got != 32768 {
		t.Fatalf("DefaultWindow(unknown-model) = %d, want 32768", got)
	}

	p := policy.NewPolicy(sdk.PlanModeRules()...)
	if eff := p.Evaluate(sdk.ApprovalRequest{Tool: "write_file"}); eff != sdk.RuleDeny {
		t.Fatalf("PlanModeRules write_file effect = %v, want %v", eff, sdk.RuleDeny)
	}
	if eff := p.Evaluate(sdk.ApprovalRequest{Tool: "edit_file"}); eff != sdk.RuleDeny {
		t.Fatalf("PlanModeRules edit_file effect = %v, want %v", eff, sdk.RuleDeny)
	}
	if eff := p.Evaluate(sdk.ApprovalRequest{Tool: "run_command", Args: map[string]any{"argv": []string{"git", "status"}}}); eff != sdk.RuleAllow {
		t.Fatalf("PlanModeRules git status effect = %v, want %v", eff, sdk.RuleAllow)
	}
}
