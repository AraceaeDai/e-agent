package runtime

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func TestStreamAndQueueOrder(t *testing.T) {
	a := New(t.TempDir(), nil, nil)
	var events []event.Event
	var inputs []string
	a.OnEvent = func(e event.Event) {
		if e.Sequence != len(events)+1 {
			t.Fatalf("sequence %d", e.Sequence)
		}
		events = append(events, e)
		if e.Kind == event.ToolRequested && e.CallID == "a" {
			for _, err := range []error{a.FollowUp("later"), a.Steer("first"), a.Steer("second"), a.FollowUp("last")} {
				if err != nil {
					t.Fatal(err)
				}
			}
		}
		if e.Kind == event.InputAccepted {
			inputs = append(inputs, e.InputKind+" "+e.Text)
		}
	}
	step := 0
	a.Stream = func(ctx context.Context, r model.Request, emit func(model.Delta)) (model.Message, error) {
		step++
		m := model.Message{Role: "assistant", Usage: &model.Usage{InputTokens: 2, OutputTokens: 1, TotalTokens: 3}}
		if step == 1 {
			emit(model.Delta{CallID: "a", Tool: "missing", Arguments: "{"})
			m.Calls = []model.Call{{ID: "a", Fn: model.Function{Name: "missing", Arguments: "{}"}}, {ID: "b", Fn: model.Function{Name: "missing", Arguments: "{}"}}}
		} else {
			if step > 4 || r.Messages[len(r.Messages)-1].Text != []string{"", "", "second", "later", "last"}[step] {
				t.Fatalf("step %d: %+v", step, r.Messages)
			}
			if step == 2 {
				q := r.Messages[len(r.Messages)-4:]
				if q[0].ID != "a" || q[1].ID != "b" || q[2].Text != "first" {
					t.Fatalf("tool pairing: %+v", q)
				}
			}
			emit(model.Delta{Text: "ok"})
			m.Text = "ok"
		}
		return m, nil
	}
	r, err := a.Run(context.Background(), "start")
	if err != nil || step != 4 || r.Text != "ok" || r.Usage != (model.Usage{InputTokens: 8, OutputTokens: 4, TotalTokens: 12}) {
		t.Fatal(r, err)
	}
	if !reflect.DeepEqual(inputs, []string{"steer first", "steer second", "follow_up later", "follow_up last"}) {
		t.Fatal(inputs)
	}
	end := events[len(events)-1]
	if events[0].Kind != event.RunStarted || events[2].Kind != event.ModelDelta || events[2].Delta.Arguments != "{" || events[3].Kind != event.UsageReported || events[3].Usage.TotalTokens != 3 || end.Kind != event.RunFinished || end.Usage != r.Usage {
		t.Fatal(events)
	}
}

func TestConcurrentControl(t *testing.T) {
	entered := make(chan struct{})
	a := New(t.TempDir(), func(ctx context.Context, _ model.Request) (model.Message, error) {
		close(entered)
		<-ctx.Done()
		return model.Message{}, ctx.Err()
	}, nil)
	done := make(chan error, 1)
	go func() {
		r, err := a.Run(context.Background(), "start")
		if r.Status != event.Cancelled {
			t.Errorf("status %s", r.Status)
		}
		done <- err
	}()
	<-entered
	if _, err := a.Run(context.Background(), "busy"); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	if a.Steer(" ") == nil || a.Steer("one") != nil || a.FollowUp("two") != nil || !a.Cancel() {
		t.Fatal("control")
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if a.Cancel() || !errors.Is(a.Steer("late"), ErrNotRunning) {
		t.Fatal("accepted idle control")
	}
	if _, err := a.Run(context.Background(), "new"); !errors.Is(err, ErrPending) {
		t.Fatal(err)
	}
	s, f := a.DrainPending()
	if !reflect.DeepEqual(s, []string{"one"}) || !reflect.DeepEqual(f, []string{"two"}) {
		t.Fatal(s, f)
	}
	a.Model = func(context.Context, model.Request) (model.Message, error) {
		return model.Message{Role: "assistant", Text: "done"}, nil
	}
	if _, err := a.Run(context.Background(), "new"); err != nil {
		t.Fatal(err)
	}
}

func TestBrokenStreamIsProvisional(t *testing.T) {
	a := New(t.TempDir(), nil, nil)
	a.Stream = func(_ context.Context, _ model.Request, emit func(model.Delta)) (model.Message, error) {
		emit(model.Delta{Text: "partial", Tool: "missing", Arguments: "{"})
		return model.Message{Role: "assistant", Text: "partial", Calls: []model.Call{{ID: "a"}}}, io.ErrUnexpectedEOF
	}
	r, err := a.Run(context.Background(), "start")
	if !errors.Is(err, io.ErrUnexpectedEOF) || r.Status != event.Failed || len(a.History) != 0 {
		t.Fatal(r, err, a.History)
	}
}

func TestCompactUsageWithoutSummaryDeltas(t *testing.T) {
	a := New(t.TempDir(), nil, nil)
	a.History = []model.Message{{Role: "user", Text: strings.Repeat("older", 100)}, {Role: "assistant", Text: "old"}, {Role: "user", Text: "recent"}, {Role: "assistant", Text: "ok"}}
	var shown []string
	a.OnEvent = func(e event.Event) {
		if e.Kind == event.ModelDelta {
			shown = append(shown, e.Delta.Text)
		}
	}
	step := 0
	a.Stream = func(_ context.Context, _ model.Request, emit func(model.Delta)) (model.Message, error) {
		step++
		if step == 1 {
			return model.Message{}, model.ErrWindow
		}
		text := "reply"
		if step == 2 {
			text = "summary"
		}
		emit(model.Delta{Text: text})
		return model.Message{Role: "assistant", Text: text, Usage: &model.Usage{TotalTokens: 4}}, nil
	}
	r, err := a.Run(context.Background(), "start")
	if err != nil || r.Usage.TotalTokens != 8 || a.Summary != "summary" || !reflect.DeepEqual(shown, []string{"reply"}) {
		t.Fatal(r, err, a.Summary, shown)
	}
	r, err = a.Run(context.Background(), "again")
	if err != nil || r.Usage.TotalTokens != 4 {
		t.Fatal(r, err)
	}
}

func TestPendingOnCheckpointFailure(t *testing.T) {
	a := New(t.TempDir(), func(context.Context, model.Request) (model.Message, error) {
		return model.Message{Role: "assistant", Text: "done"}, nil
	}, nil)
	a.Dir = filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(a.Dir, nil, 0600); err != nil {
		t.Fatal(err)
	}
	a.OnEvent = func(e event.Event) {
		switch e.Kind {
		case event.RunStarted:
			if err := a.Steer("retry"); err != nil {
				t.Fatal(err)
			}
		case event.InputAccepted:
			t.Fatal("acknowledged failed save")
		}
	}
	if _, err := a.Run(context.Background(), "start"); err == nil {
		t.Fatal("expected failed save")
	}
	s, _ := a.DrainPending()
	if !reflect.DeepEqual(s, []string{"retry"}) || len(a.History) != 2 {
		t.Fatal(s, a.History)
	}
}

func TestConcurrentProducersAtStepLimit(t *testing.T) {
	a := New(t.TempDir(), nil, nil)
	a.Limit = 1
	a.Model = func(context.Context, model.Request) (model.Message, error) {
		var wg sync.WaitGroup
		for i := 0; i < 32; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := a.FollowUp(strconv.Itoa(i)); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		return model.Message{Role: "assistant", Text: "done"}, nil
	}
	if _, err := a.Run(context.Background(), "start"); err != nil {
		t.Fatal(err)
	}
	_, f := a.DrainPending()
	seen := map[string]bool{}
	for _, s := range f {
		seen[s] = true
	}
	if len(f) != 32 || len(seen) != 32 {
		t.Fatal(f)
	}
}
