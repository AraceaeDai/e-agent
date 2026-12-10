package core_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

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
