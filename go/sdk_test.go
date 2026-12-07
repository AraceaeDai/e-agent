package agent_test

import (
	"bytes"
	"context"
	agent "eagent"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSDKRunAndResume(t *testing.T) {
	a := agent.NewAt(t.TempDir())
	a.Dir = t.TempDir()
	installLookup(t, a)
	var out bytes.Buffer
	a.Out = &out
	var events []agent.Event
	a.OnEvent = func(e agent.Event) { events = append(events, e) }
	a.Model = func(_ context.Context, q agent.Request) (agent.Message, error) {
		if q.Messages[len(q.Messages)-1].Role == "user" {
			return agent.Message{Role: "assistant", Calls: []agent.Call{{ID: "c", Fn: agent.Function{Name: "lookup", Arguments: `{"query":"xyz"}`}}}}, nil
		}
		return agent.Message{Role: "assistant", Text: "done"}, nil
	}
	r, err := a.Run(context.Background(), "find")
	if err != nil || r.Status != agent.Completed || r.Text != "done" || r.RunID == "" || r.SessionID == "" || out.Len() != 0 {
		t.Fatal(r, err, out.String())
	}
	want := []agent.EventKind{agent.RunStarted, agent.BudgetEstimated, agent.ToolRequested, agent.ToolResult, agent.BudgetEstimated, agent.RunFinished}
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
	b := agent.NewAt(a.Root)
	b.Dir = a.Dir
	if pending, err := b.Resume(r.SessionID); err != nil || len(pending) != 0 || len(b.History) != 4 {
		t.Fatal(pending, err, b.History)
	}
	if _, err := b.Resume("../bad"); err == nil || b.ID != r.SessionID {
		t.Fatal("invalid resume changed session")
	}
	b.Model = func(context.Context, agent.Request) (agent.Message, error) {
		return agent.Message{Role: "assistant", Text: "again"}, nil
	}
	next, err := b.Run(context.Background(), "again")
	if err != nil || next.RunID == r.RunID || next.SessionID != r.SessionID {
		t.Fatal(next, err)
	}
}

func TestSDKTermination(t *testing.T) {
	a := agent.NewAt(t.TempDir())
	var last agent.Event
	a.OnEvent = func(e agent.Event) { last = e }
	check := func(ctx context.Context, want agent.Status, cause error) {
		t.Helper()
		r, err := a.Run(ctx, "x")
		if r.Status != want || !errors.Is(err, cause) || last.Kind != agent.RunFinished || last.Status != want || last.RunID != r.RunID {
			t.Fatal(r, err, last)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	check(ctx, agent.Cancelled, context.Canceled)
	a.Limit = 0
	check(context.Background(), agent.LimitReached, agent.ErrStepLimit)
	a.Limit = 1
	failure := errors.New("offline")
	a.Model = func(context.Context, agent.Request) (agent.Message, error) { return agent.Message{}, failure }
	check(context.Background(), agent.Failed, failure)
	failure = context.DeadlineExceeded // Provider timeout with an active caller context.
	check(context.Background(), agent.Failed, failure)
	a.Dir = filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(a.Dir, nil, 0600); err != nil {
		t.Fatal(err)
	}
	a.Model = func(context.Context, agent.Request) (agent.Message, error) {
		return agent.Message{Role: "assistant", Text: "answer"}, nil
	}
	r, err := a.Run(context.Background(), "x")
	if err == nil || r.Text != "answer" || r.Status != agent.Failed || last.Status != agent.Failed {
		t.Fatal(r, err, last)
	}
}

func TestCancelBetweenToolsKeepsHistoryPaired(t *testing.T) {
	a := agent.NewAt(t.TempDir())
	a.Dir = t.TempDir()
	installLookup(t, a)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.OnEvent = func(e agent.Event) {
		if e.Kind == agent.ToolResult {
			cancel()
		}
	}
	a.Model = func(context.Context, agent.Request) (agent.Message, error) {
		fn := agent.Function{Name: "lookup", Arguments: `{"query":"xyz"}`}
		return agent.Message{Role: "assistant", Calls: []agent.Call{{ID: "a", Fn: fn}, {ID: "b", Fn: fn}}}, nil
	}
	r, err := a.Run(ctx, "search")
	if !errors.Is(err, context.Canceled) || r.Status != agent.Cancelled || len(a.History) != 4 || a.History[3].ID != "b" {
		t.Fatal(r, err, a.History)
	}
	if pending, err := a.Resume(r.SessionID); err != nil || len(pending) != 0 {
		t.Fatal(pending, err)
	}
}

func TestSDKCommandEvidenceAndApproval(t *testing.T) {
	a := agent.NewAt(t.TempDir())
	a.Tools = agent.Registry{}
	ran := 0
	err := a.Tools.Add("run_command", agent.Tool{Risk: true, Schema: agent.Args{"type": "object", "properties": agent.Args{}}, Run: func(context.Context, agent.Args) (string, error) { ran++; return `{"exit":7}`, nil }})
	if err != nil {
		t.Fatal(err)
	}
	a.Model = func(_ context.Context, q agent.Request) (agent.Message, error) {
		if q.Messages[len(q.Messages)-1].Role == "user" {
			return agent.Message{Role: "assistant", Calls: []agent.Call{{ID: q.Messages[len(q.Messages)-1].Text, Fn: agent.Function{Name: "run_command", Arguments: "{}"}}}}, nil
		}
		return agent.Message{Role: "assistant", Text: "done"}, nil
	}
	denied, err := a.Run(context.Background(), "deny")
	if err != nil || ran != 0 || denied.LastExit != nil {
		t.Fatal(denied, err)
	}
	a.Approve = func(string) bool { return true }
	r, err := a.Run(context.Background(), "allow")
	if err != nil || ran != 1 || r.Status != agent.Completed || r.LastExit == nil || *r.LastExit != 7 {
		t.Fatal(r, err, ran)
	}
}

func installLookup(t *testing.T, a *agent.Agent) {
	t.Helper()
	err := a.Tools.Add("lookup", agent.Tool{Schema: agent.Args{"type": "object", "properties": agent.Args{"query": agent.Args{"type": "string"}}}, Run: func(context.Context, agent.Args) (string, error) { return "found", nil }})
	if err != nil {
		t.Fatal(err)
	}
}
