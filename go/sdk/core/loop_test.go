package core_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AraceaeDai/e-agent/go/sdk/core"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func batch(ids ...string) model.Message {
	m := model.Message{Role: "assistant"}
	for _, id := range ids {
		m.Calls = append(m.Calls, model.Call{ID: id, Fn: model.Function{Name: "stock"}})
	}
	return m
}

func TestMemoryLoop(t *testing.T) {
	var order []string
	loop := core.Loop{
		Limit: 3,
		Complete: func(_ context.Context, h []model.Message) (model.Message, error) {
			switch len(h) {
			case 1:
				return batch("a", "b"), nil
			case 5:
				if h[2].ID != "a" || h[3].ID != "b" || h[4].Text != "steer" {
					t.Fatal(h)
				}
				return model.Message{Role: "assistant", Text: "subtotal"}, nil
			case 7:
				if h[6].Text != "follow" {
					t.Fatal(h)
				}
				return model.Message{Role: "assistant", Text: "total"}, nil
			}
			t.Fatal(h)
			return model.Message{}, nil
		},
		BeforeTool: func(_ []model.Message, c model.Call) error { order = append(order, "before "+c.ID); return nil },
		Execute: func(_ context.Context, c model.Call) model.Message {
			order = append(order, "run "+c.ID)
			return model.Message{Text: "5"}
		},
		AfterTool: func(h []model.Message, c model.Call, started bool) error {
			if !started || h[len(h)-1].Role != "tool" {
				t.Fatal(h)
			}
			order = append(order, "after "+c.ID)
			return nil
		},
		NextInput: func(_ []model.Message, final bool) ([]model.Message, error) {
			s := "steer"
			if final {
				s = "follow"
			}
			order = append(order, s)
			return []model.Message{{Role: "user", Text: s}}, nil
		},
	}
	h, err := loop.Run(context.Background(), nil, "stock")
	if err != nil || h[len(h)-1].Text != "total" || !reflect.DeepEqual(order, []string{"before a", "run a", "after a", "before b", "run b", "after b", "steer", "follow"}) {
		t.Fatal(h, err, order)
	}
}

func TestInvalidBatch(t *testing.T) {
	old := []model.Message{batch("old"), {Role: "tool", ID: "old"}}
	for _, id := range []string{"", "new", "old"} {
		l := core.Loop{
			Limit:    1,
			Complete: func(context.Context, []model.Message) (model.Message, error) { return batch("new", id), nil },
			Execute: func(context.Context, model.Call) model.Message {
				t.Fatal("invalid call ran")
				return model.Message{}
			},
		}
		h, err := l.Run(context.Background(), old, "x")
		if err == nil || !reflect.DeepEqual(old, h) {
			t.Fatal(h, err)
		}
	}
}

func TestInterruptedBatch(t *testing.T) {
	disk := errors.New("checkpoint")
	for _, tc := range []struct {
		name string
		want error
		runs int
	}{{"before", disk, 0}, {"after", disk, 1}, {"cancel", context.Canceled, 1}, {"limit", core.ErrStepLimit, 2}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			n := 0
			l := core.Loop{
				Limit:    1,
				Complete: func(context.Context, []model.Message) (model.Message, error) { return batch("a", "b"), nil },
				BeforeTool: func([]model.Message, model.Call) error {
					if tc.name == "before" {
						return disk
					}
					return nil
				},
				Execute: func(context.Context, model.Call) model.Message {
					n++
					if tc.name == "cancel" {
						cancel()
					}
					return model.Message{Text: "ok"}
				},
				AfterTool: func(_ []model.Message, _ model.Call, started bool) error {
					if started && tc.name == "after" {
						return disk
					}
					return nil
				},
				NextInput: func([]model.Message, bool) ([]model.Message, error) { t.Fatal("no budget"); return nil, nil },
			}
			h, err := l.Run(ctx, nil, "stock")
			if !errors.Is(err, tc.want) || n != tc.runs || len(h) != 4 || h[2].ID != "a" || h[3].ID != "b" {
				t.Fatal(h, err, n)
			}
		})
	}
}

func TestParallelContiguousBatch(t *testing.T) {
	calls := []model.Call{
		{ID: "r1", Fn: model.Function{Name: "read"}},
		{ID: "r2", Fn: model.Function{Name: "read"}},
		{ID: "w1", Fn: model.Function{Name: "write"}},
		{ID: "r3", Fn: model.Function{Name: "read"}},
		{ID: "r4", Fn: model.Function{Name: "read"}},
	}

	r1In, r2In := make(chan struct{}), make(chan struct{})
	r3In, r4In := make(chan struct{}), make(chan struct{})
	var hooks []string
	var mu sync.Mutex
	writeRan := false

	loop := core.Loop{
		Limit: 2,
		Complete: func(_ context.Context, h []model.Message) (model.Message, error) {
			if len(h) == 1 {
				return model.Message{Role: "assistant", Calls: calls}, nil
			}
			return model.Message{Role: "assistant", Text: "done"}, nil
		},
		CanParallel: func(c model.Call) bool {
			return c.Fn.Name == "read"
		},
		BeforeTool: func(_ []model.Message, c model.Call) error {
			hooks = append(hooks, "before:"+c.ID)
			return nil
		},
		Execute: func(_ context.Context, c model.Call) model.Message {
			switch c.ID {
			case "r1":
				close(r1In)
				select {
				case <-r2In:
				case <-time.After(2 * time.Second):
					t.Error("r1 and r2 did not overlap concurrently")
				}
			case "r2":
				close(r2In)
				select {
				case <-r1In:
				case <-time.After(2 * time.Second):
					t.Error("r2 and r1 did not overlap concurrently")
				}
			case "w1":
				mu.Lock()
				writeRan = true
				mu.Unlock()
			case "r3":
				mu.Lock()
				sawWrite := writeRan
				mu.Unlock()
				if !sawWrite {
					t.Error("r3 started before w1 finished")
				}
				close(r3In)
				select {
				case <-r4In:
				case <-time.After(2 * time.Second):
					t.Error("r3 and r4 did not overlap concurrently")
				}
			case "r4":
				close(r4In)
				select {
				case <-r3In:
				case <-time.After(2 * time.Second):
					t.Error("r4 and r3 did not overlap concurrently")
				}
			}
			return model.Message{Text: "out:" + c.ID}
		},
		AfterTool: func(h []model.Message, c model.Call, started bool) error {
			if !started {
				t.Fatalf("expected %s started", c.ID)
			}
			last := h[len(h)-1]
			if last.ID != c.ID || last.Text != "out:"+c.ID {
				t.Fatalf("unexpected last message at AfterTool(%s): %+v", c.ID, last)
			}
			hooks = append(hooks, "after:"+c.ID)
			return nil
		},
	}

	h, err := loop.Run(context.Background(), nil, "go")
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	wantHooks := []string{
		"before:r1", "before:r2",
		"after:r1", "after:r2",
		"before:w1", "after:w1",
		"before:r3", "before:r4",
		"after:r3", "after:r4",
	}
	if !reflect.DeepEqual(hooks, wantHooks) {
		t.Fatalf("hooks = %v, want %v", hooks, wantHooks)
	}
	if len(h) != 8 {
		t.Fatalf("unexpected history length %d: %+v", len(h), h)
	}
	for idx, id := range []string{"r1", "r2", "w1", "r3", "r4"} {
		msg := h[2+idx]
		if msg.Role != "tool" || msg.ID != id || msg.Text != "out:"+id {
			t.Fatalf("history[%d] = %+v, want tool %s", 2+idx, msg, id)
		}
	}
}

func TestParallelPartialBeforeToolFailure(t *testing.T) {
	checkpointErr := errors.New("checkpoint failed")
	for _, tc := range []struct {
		name      string
		failAtID  string
		wantHooks []string
		wantExec  []string
	}{
		{
			name:     "fail_first",
			failAtID: "r1",
			wantHooks: []string{
				"before:r1",
				"after:r1:false",
				"after:r2:false",
				"after:r3:false",
				"after:w1:false",
			},
			wantExec: nil,
		},
		{
			name:     "fail_second",
			failAtID: "r2",
			wantHooks: []string{
				"before:r1",
				"before:r2",
				"after:r1:true",
				"after:r2:false",
				"after:r3:false",
				"after:w1:false",
			},
			wantExec: []string{"r1"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hooks []string
			var executed []string
			var mu sync.Mutex
			calls := []model.Call{
				{ID: "r1", Fn: model.Function{Name: "read"}},
				{ID: "r2", Fn: model.Function{Name: "read"}},
				{ID: "r3", Fn: model.Function{Name: "read"}},
				{ID: "w1", Fn: model.Function{Name: "write"}},
			}
			loop := core.Loop{
				Limit: 2,
				Complete: func(context.Context, []model.Message) (model.Message, error) {
					return model.Message{Role: "assistant", Calls: calls}, nil
				},
				CanParallel: func(c model.Call) bool { return c.Fn.Name == "read" },
				BeforeTool: func(_ []model.Message, c model.Call) error {
					hooks = append(hooks, "before:"+c.ID)
					if c.ID == tc.failAtID {
						return checkpointErr
					}
					return nil
				},
				Execute: func(_ context.Context, c model.Call) model.Message {
					mu.Lock()
					executed = append(executed, c.ID)
					mu.Unlock()
					return model.Message{Text: "ok:" + c.ID}
				},
				AfterTool: func(_ []model.Message, c model.Call, started bool) error {
					hooks = append(hooks, fmt.Sprintf("after:%s:%v", c.ID, started))
					return nil
				},
			}
			h, err := loop.Run(context.Background(), nil, "go")
			if !errors.Is(err, checkpointErr) {
				t.Fatalf("err = %v, want %v", err, checkpointErr)
			}
			if !reflect.DeepEqual(hooks, tc.wantHooks) {
				t.Fatalf("hooks = %v, want %v", hooks, tc.wantHooks)
			}
			if !reflect.DeepEqual(executed, tc.wantExec) {
				t.Fatalf("executed = %v, want %v", executed, tc.wantExec)
			}
			if len(h) != 6 {
				t.Fatalf("expected 6 messages in paired history, got %d: %+v", len(h), h)
			}
			for i, id := range []string{"r1", "r2", "r3", "w1"} {
				m := h[2+i]
				if m.Role != "tool" || m.ID != id {
					t.Fatalf("unpaired message at %d: %+v", 2+i, m)
				}
				if tc.failAtID == "r2" && id == "r1" {
					if m.Text != "ok:r1" {
						t.Fatalf("expected r1 result ok:r1, got %q", m.Text)
					}
				} else if !strings.HasPrefix(m.Text, "not started: ") {
					t.Fatalf("expected not started for %s, got %q", id, m.Text)
				}
			}
		})
	}
}

func ExampleLoop_Run() {
	loop := core.Loop{
		Limit: 2,
		Complete: func(_ context.Context, h []model.Message) (model.Message, error) {
			last := h[len(h)-1]
			if last.Role == "tool" {
				return model.Message{Role: "assistant", Text: last.Text + " items in stock"}, nil
			}
			return model.Message{Role: "assistant", Calls: []model.Call{
				{ID: "inventory", Fn: model.Function{Name: "stock"}},
			}}, nil
		},
		Execute: func(_ context.Context, call model.Call) model.Message {
			return model.Message{Text: "5"}
		},
	}
	history, err := loop.Run(context.Background(), nil, "How many items are available?")
	if err != nil {
		panic(err)
	}
	fmt.Println(history[len(history)-1].Text)
	// Output: 5 items in stock
}
