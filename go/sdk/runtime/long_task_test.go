package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/AraceaeDai/e-agent/go/internal/history"
	"github.com/AraceaeDai/e-agent/go/sdk/core"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
)

func TestLongToolTurnKeepsInstructionAndLatestBatch(t *testing.T) {
	a := New("", nil, nil)
	a.SystemPrompt = "system"
	a.Window, a.Reserve = 900, 100
	task := "检查并修复文件，保留现有接口"
	a.History = []model.Message{
		{Role: "user", Text: task},
		{Role: "assistant", Calls: []model.Call{{ID: "r", Fn: model.Function{Name: "read_file", Arguments: `{"path":"x.go"}`}}}},
		{Role: "tool", ID: "r", Text: "version v1\nold"},
		{Role: "assistant", Calls: []model.Call{{ID: "w", Fn: model.Function{Name: "edit_file", Arguments: `{"path":"x.go","new":"` + strings.Repeat("大", 3000) + `"}`}}}},
		{Role: "tool", ID: "w", Text: "version v2\nupdated"},
		{Role: "assistant", Calls: []model.Call{{ID: "a"}, {ID: "b"}}},
		{Role: "tool", ID: "a", Text: "ok"},
		{Role: "tool", ID: "b", Text: "ok"},
	}
	a.Yielded = true
	a.CompactKeepNote = func(*session.Session) string { return "ticket-31" }
	a.CompactModel = func(_ context.Context, r model.Request) (model.Message, error) {
		if history.Estimate(r)+a.Reserve >= a.Window || len(r.Tools) != 0 || !strings.Contains(r.Messages[0].Text, "remaining") || !utf8.ValidString(r.Messages[1].Text) || !strings.Contains(r.Messages[1].Text, task) || !strings.Contains(r.Messages[1].Text, "updated") {
			t.Fatalf("unexpected summary request: %+v", r)
		}
		return model.Message{Text: `{"goals":"fix","tests":"pending","files":[{"path":"invented"}],"note":"wrong"}`}, nil
	}
	a.Model = func(_ context.Context, r model.Request) (model.Message, error) {
		if history.Estimate(r)+a.Reserve >= a.Window || len(r.Messages) != 6 || r.Messages[2].Text != task || !reflect.DeepEqual(r.Messages[3:], a.History[5:]) {
			t.Fatalf("lost recent batch or instruction: %+v", r)
		}
		return model.Message{Role: "assistant", Text: "done"}, nil
	}
	if _, err := a.Continue(t.Context()); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Goals, Tests, Note string
		Files              []session.TrackedFile
	}
	if err := json.Unmarshal([]byte(a.Summary), &got); err != nil || got.Goals != "fix" || got.Tests != "pending" || got.Note != "ticket-31" || !reflect.DeepEqual(got.Files, []session.TrackedFile{{Path: "x.go", Version: "v2", Modified: true}}) {
		t.Fatalf("summary %q, err %v", a.Summary, err)
	}
	snap, err := a.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	b := New("", nil, nil)
	if _, err = b.RestoreSnapshot(snap); err != nil {
		t.Fatal(err)
	}
	view := history.View(&b.Session, b.History)
	if pending, err := core.PendingCalls(view); err != nil || len(pending) != 0 || b.Cut != 5 || view[1].Text != task || !reflect.DeepEqual(a.History, b.History) {
		t.Fatalf("invalid restored view %+v, %v", view, err)
	}
}

func TestBudgetCanSummarizeOnlyPriorTurnWithoutCommittingNewInput(t *testing.T) {
	a := New("", nil, nil)
	a.Window, a.Reserve = 500, 60
	a.SystemPrompt = "test"
	a.History = []model.Message{{Role: "user", Text: strings.Repeat("prior", 1000)}, {Role: "assistant", Text: "done"}}
	a.CompactModel = func(_ context.Context, r model.Request) (model.Message, error) {
		if history.Estimate(r)+a.Reserve >= a.Window || strings.Contains(r.Messages[1].Text, "uncommitted") {
			t.Fatal("wrong summary input")
		}
		return model.Message{Text: `{"goals":"prior"}`}, nil
	}
	want := errors.New("provider unavailable")
	a.Model = func(_ context.Context, r model.Request) (model.Message, error) {
		if len(r.Messages) != 3 || r.Messages[2].Text != "uncommitted" {
			t.Fatal(r)
		}
		return model.Message{}, want
	}
	if _, err := a.Run(t.Context(), "uncommitted"); !errors.Is(err, want) {
		t.Fatal(err)
	}
	snap, err := a.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var s session.Session
	if _, err = s.RestoreSnapshot(snap); err != nil || s.Cut != 2 || len(s.History) != 2 {
		t.Fatalf("cut %d, history length %d, err %v", s.Cut, len(s.History), err)
	}
}

func TestBudgetFoldsOnlyEnoughOldResults(t *testing.T) {
	a := New("", nil, nil)
	a.SystemPrompt = "test"
	a.History = []model.Message{{Role: "user", Text: "task"}}
	for _, id := range []string{"1", "2", "3"} {
		a.History = append(a.History, model.Message{Role: "assistant", Calls: []model.Call{{ID: id}}}, model.Message{Role: "tool", ID: id, Text: strings.Repeat("x", 1000)})
	}
	a.Yielded = true
	a.Reserve = 100
	a.Window = history.Estimate(model.Request{Messages: append([]model.Message{{Role: "system", Text: "test"}}, a.History...)}) + a.Reserve - 20
	a.Model = func(_ context.Context, r model.Request) (model.Message, error) {
		if history.Estimate(r)+a.Reserve >= a.Window || len(a.Folded) != 1 || a.Folded["1"] == "" || len(a.History[2].Text) != 1000 {
			t.Fatal("incorrect pruning", a.Folded)
		}
		return model.Message{Role: "assistant", Text: "ok"}, nil
	}
	if _, err := a.Continue(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestRejectedEditKeepsPreviousEvidence(t *testing.T) {
	a := New("", nil, nil)
	a.LastCommand = "tests exit=0"
	for _, status := range []string{"denied: skipped", "denied", "error: version conflict", context.Canceled.Error()} {
		a.record(model.Call{Fn: model.Function{Name: "write_file"}}, model.Message{Text: status})
		if a.Edited || a.LastCommand == "" {
			t.Fatalf("changed evidence after %q", status)
		}
	}
}

func TestOversizedNewInputDoesNotConsumeSummaryCalls(t *testing.T) {
	a := longChat(t)
	a.SystemPrompt = "test"
	a.Window, a.Reserve = 500, 60
	a.Model = func(context.Context, model.Request) (model.Message, error) {
		t.Fatal("new input alone exceeds the window")
		return model.Message{}, nil
	}
	if _, err := a.Run(t.Context(), strings.Repeat("input", 1000)); !errors.Is(err, model.ErrWindow) || a.Cut != 0 {
		t.Fatal(err, a.Cut)
	}
}
