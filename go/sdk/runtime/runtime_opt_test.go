package runtime

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/AraceaeDai/e-agent/go/extensions/plugin"
	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
)

func TestMultiTurnProactiveToolPruningSkipsSummary(t *testing.T) {
	bigOut := strings.Repeat("y", 4000)
	for _, mode := range []string{"local_budget", "provider_limit"} {
		t.Run(mode, func(t *testing.T) {
			reg := tool.Registry{
				"big": {
					Description: "returns large payload",
					Schema:      tool.Schema(""),
					Run: func(context.Context, tool.Args) (string, error) {
						return bigOut, nil
					},
				},
			}
			a := New(t.TempDir(), nil, reg)
			a.Dir = t.TempDir()
			a.Reserve = 200
			if mode == "local_budget" {
				a.Window = 2500
			} else {
				a.Window = 32768
			}

			var compactReasons []string
			a.OnEvent = func(ev event.Event) {
				if ev.Kind == event.CompactRequested {
					compactReasons = append(compactReasons, ev.Text)
				}
			}

			summaryCalls := 0
			turn1Step := 0
			a.Model = func(_ context.Context, r model.Request) (model.Message, error) {
				if len(r.Tools) == 0 {
					summaryCalls++
					return model.Message{Role: "assistant", Text: "summarized"}, nil
				}
				turn1Step++
				if turn1Step == 1 {
					return model.Message{
						Role:  "assistant",
						Calls: []model.Call{{ID: "c1", Type: "function", Fn: model.Function{Name: "big", Arguments: "{}"}}},
					}, nil
				}
				return model.Message{Role: "assistant", Text: "turn1-done"}, nil
			}
			res1, err := a.Run(context.Background(), "turn 1")
			if err != nil || res1.Text != "turn1-done" {
				t.Fatalf("turn 1 failed: res=%+v err=%v", res1, err)
			}

			turn2Step := 0
			providerRejected := false
			var finalReq []model.Message
			a.Model = func(_ context.Context, r model.Request) (model.Message, error) {
				if len(r.Tools) == 0 {
					summaryCalls++
					return model.Message{Role: "assistant", Text: "summarized"}, nil
				}
				turn2Step++
				if turn2Step == 1 {
					return model.Message{
						Role:  "assistant",
						Calls: []model.Call{{ID: "c2", Type: "function", Fn: model.Function{Name: "big", Arguments: "{}"}}},
					}, nil
				}
				if mode == "provider_limit" && !providerRejected {
					providerRejected = true
					return model.Message{}, model.ErrWindow
				}
				finalReq = r.Messages
				return model.Message{Role: "assistant", Text: "turn2-done"}, nil
			}
			res2, err := a.Run(context.Background(), "turn 2")
			if err != nil || res2.Text != "turn2-done" {
				t.Fatalf("turn 2 failed: res=%+v err=%v", res2, err)
			}
			if summaryCalls != 0 || a.Cut != 0 || a.Summary != "" {
				t.Fatalf("expected proactive tool pruning without LLM summary: summaryCalls=%d Cut=%d Summary=%q", summaryCalls, a.Cut, a.Summary)
			}
			if len(compactReasons) == 0 {
				t.Fatal("expected CompactRequested event")
			}
			if !strings.HasPrefix(a.Folded["c1"], "[folded tool output: 4000 bytes] ") {
				t.Fatalf("expected c1 folded, got %q", a.Folded["c1"])
			}
			if _, ok := a.Folded["c2"]; ok {
				t.Fatal("expected recent tool output c2 to remain unfolded")
			}
			var sawFoldedC1, sawFullC2 bool
			for _, m := range finalReq {
				if m.Role == "tool" && m.ID == "c1" && strings.HasPrefix(m.Text, "[folded tool output: 4000 bytes] ") {
					sawFoldedC1 = true
				}
				if m.Role == "tool" && m.ID == "c2" && m.Text == bigOut {
					sawFullC2 = true
				}
			}
			if !sawFoldedC1 || !sawFullC2 {
				t.Fatalf("expected folded c1 and full c2 in request: sawFoldedC1=%v sawFullC2=%v", sawFoldedC1, sawFullC2)
			}
		})
	}
}

func TestUsageAccumulatesCachedAndReasoningTokens(t *testing.T) {
	reg := tool.Registry{
		"ping": {
			Schema: tool.Schema(""),
			Run:    func(context.Context, tool.Args) (string, error) { return "pong", nil },
		},
	}
	step := 0
	a := New(t.TempDir(), func(context.Context, model.Request) (model.Message, error) {
		step++
		if step == 1 {
			return model.Message{
				Role:  "assistant",
				Calls: []model.Call{{ID: "c1", Fn: model.Function{Name: "ping", Arguments: "{}"}}},
				Usage: &model.Usage{
					InputTokens:     100,
					OutputTokens:    20,
					TotalTokens:     120,
					CachedTokens:    60,
					ReasoningTokens: 15,
				},
			}, nil
		}
		return model.Message{
			Role: "assistant",
			Text: "complete",
			Usage: &model.Usage{
				InputTokens:     150,
				OutputTokens:    30,
				TotalTokens:     180,
				CachedTokens:    90,
				ReasoningTokens: 25,
			},
		}, nil
	}, reg)

	var finished event.Event
	a.OnEvent = func(e event.Event) {
		if e.Kind == event.RunFinished {
			finished = e
		}
	}

	res, err := a.Run(context.Background(), "hello")
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	want := model.Usage{
		InputTokens:     250,
		OutputTokens:    50,
		TotalTokens:     300,
		CachedTokens:    150,
		ReasoningTokens: 40,
	}
	if res.Usage != want || finished.Usage != want {
		t.Fatalf("Usage = %+v (event %+v), want %+v", res.Usage, finished.Usage, want)
	}
}

func TestLoopGuardHeadlessAndInteractive(t *testing.T) {
	t.Run("headless_blocks_third_identical_call", func(t *testing.T) {
		runs := 0
		reg := tool.Registry{
			"edit_file": {
				Source: "/repo",
				Schema: tool.Schema("a:integer b:integer"),
				Risk:   false,
				Run: func(context.Context, tool.Args) (string, error) {
					runs++
					return "error: still failing", nil
				},
			},
		}
		step := 0
		var thirdToolMsg string
		a := New(t.TempDir(), func(_ context.Context, r model.Request) (model.Message, error) {
			step++
			switch step {
			case 1:
				return model.Message{Role: "assistant", Calls: []model.Call{{ID: "c1", Fn: model.Function{Name: "edit_file", Arguments: `{"a":1,"b":2}`}}}}, nil
			case 2:
				return model.Message{Role: "assistant", Calls: []model.Call{{ID: "c2", Fn: model.Function{Name: "edit_file", Arguments: `{"b": 2, "a": 1}`}}}}, nil
			case 3:
				return model.Message{Role: "assistant", Calls: []model.Call{{ID: "c3", Fn: model.Function{Name: "edit_file", Arguments: `{"a":1,"b":2}`}}}}, nil
			default:
				thirdToolMsg = r.Messages[len(r.Messages)-1].Text
				return model.Message{Role: "assistant", Text: "recovered"}, nil
			}
		}, reg)

		var warnings []event.Event
		a.OnEvent = func(e event.Event) {
			if e.Kind == event.Warning {
				warnings = append(warnings, e)
			}
		}

		res, err := a.Run(context.Background(), "fix")
		if err != nil || res.Text != "recovered" {
			t.Fatalf("Run failed: res=%+v err=%v", res, err)
		}
		if runs != 2 {
			t.Fatalf("expected 2 executions before block, got %d", runs)
		}
		if len(warnings) != 1 || warnings[0].CallID != "c3" || !strings.Contains(warnings[0].Text, "repeated identical tool call (3x): edit_file") {
			t.Fatalf("unexpected warnings: %+v", warnings)
		}
		if !strings.Contains(thirdToolMsg, "error: repeated identical tool call (3x) blocked") {
			t.Fatalf("unexpected blocked tool output: %q", thirdToolMsg)
		}
		if res.Edited {
			t.Fatal("blocked edit_file must not mark Edited=true")
		}
	})

	t.Run("interactive_allow_resets_without_double_prompt_and_deny_blocks", func(t *testing.T) {
		runs := 0
		reg := tool.Registry{
			"risky": {
				Source: "/repo",
				Schema: tool.Schema("x:string"),
				Risk:   true,
				Run: func(context.Context, tool.Args) (string, error) {
					runs++
					return fmt.Sprintf("ok-%d", runs), nil
				},
			},
		}
		step := 0
		var lastToolText string
		a := New(t.TempDir(), func(_ context.Context, r model.Request) (model.Message, error) {
			step++
			if step <= 7 {
				return model.Message{Role: "assistant", Calls: []model.Call{
					{ID: fmt.Sprintf("c%d", step), Fn: model.Function{Name: "risky", Arguments: `{"x":"same"}`}},
				}}, nil
			}
			lastToolText = r.Messages[len(r.Messages)-1].Text
			return model.Message{Role: "assistant", Text: "done"}, nil
		}, reg)
		a.Policy = policy.NewPolicy()

		var prompts []policy.Request
		loopPrompts := 0
		a.Approver = func(_ context.Context, req policy.Request) (policy.Decision, error) {
			prompts = append(prompts, req)
			if strings.Contains(req.Preview, "[repeated identical call]") {
				loopPrompts++
				if loopPrompts == 1 {
					// Allow the first 3x loop trigger (at step 3) without double-prompting.
					return policy.AllowOnce, nil
				}
				// Deny the next 3x loop trigger (at step 6) and step 7.
				return policy.Deny, nil
			}
			return policy.AllowOnce, nil
		}

		res, err := a.Run(context.Background(), "repeat")
		if err != nil || res.Text != "done" {
			t.Fatalf("Run failed: res=%+v err=%v", res, err)
		}
		// Steps 1, 2: normal Risk prompt (2 prompts, 2 runs)
		// Step 3: loop prompt AllowOnce -> resets guard & skips second Risk prompt! (1 prompt, 1 run)
		// Steps 4, 5: count=1, count=2 -> normal Risk prompt (2 prompts, 2 runs)
		// Step 6: count=3 -> loop prompt Deny -> blocked! (1 prompt, 0 runs)
		// Step 7: count=4 -> loop prompt Deny -> blocked! (1 prompt, 0 runs)
		if runs != 5 {
			t.Fatalf("expected 5 runs (steps 1..5), got %d", runs)
		}
		if len(prompts) != 7 || loopPrompts != 3 {
			t.Fatalf("expected 7 total prompts (3 loop prompts, zero double prompts), got total=%d loop=%d", len(prompts), loopPrompts)
		}
		if !strings.Contains(lastToolText, "error: repeated identical tool call") {
			t.Fatalf("expected blocked message on step 7, got %q", lastToolText)
		}
	})

	t.Run("disabled_when_zero_or_negative", func(t *testing.T) {
		runs := 0
		reg := tool.Registry{
			"read": {
				Schema: tool.Schema(""),
				Run: func(context.Context, tool.Args) (string, error) {
					runs++
					return "ok", nil
				},
			},
		}
		step := 0
		a := New(t.TempDir(), func(context.Context, model.Request) (model.Message, error) {
			step++
			if step <= 4 {
				return model.Message{Role: "assistant", Calls: []model.Call{
					{ID: fmt.Sprintf("c%d", step), Fn: model.Function{Name: "read", Arguments: "{}"}},
				}}, nil
			}
			return model.Message{Role: "assistant", Text: "ok"}, nil
		}, reg)
		a.MaxRepeatCalls = 0
		if _, err := a.Run(context.Background(), "go"); err != nil || runs != 4 {
			t.Fatalf("expected 4 runs when MaxRepeatCalls=0, got runs=%d err=%v", runs, err)
		}
	})
}

func TestConcurrentReadOnlyToolsRaceFree(t *testing.T) {
	aIn, bIn := make(chan struct{}), make(chan struct{})
	reg := tool.Registry{
		"read_a": {
			Schema: tool.Schema(""),
			Risk:   false,
			Run: func(ctx context.Context, _ tool.Args) (string, error) {
				close(aIn)
				select {
				case <-bIn:
				case <-time.After(2 * time.Second):
					return "", fmt.Errorf("read_a and read_b did not run concurrently")
				}
				for i := 0; i < 10; i++ {
					tool.EmitOutput(ctx, fmt.Sprintf("a-%d\n", i))
				}
				return "res-a", nil
			},
		},
		"read_b": {
			Schema: tool.Schema(""),
			Risk:   false,
			Run: func(ctx context.Context, _ tool.Args) (string, error) {
				close(bIn)
				select {
				case <-aIn:
				case <-time.After(2 * time.Second):
					return "", fmt.Errorf("read_b and read_a did not run concurrently")
				}
				for i := 0; i < 10; i++ {
					tool.EmitOutput(ctx, fmt.Sprintf("b-%d\n", i))
				}
				return "res-b", nil
			},
		},
	}

	step := 0
	a := New(t.TempDir(), func(context.Context, model.Request) (model.Message, error) {
		step++
		if step == 1 {
			return model.Message{
				Role: "assistant",
				Calls: []model.Call{
					{ID: "ca", Fn: model.Function{Name: "read_a", Arguments: "{}"}},
					{ID: "cb", Fn: model.Function{Name: "read_b", Arguments: "{}"}},
				},
			}, nil
		}
		return model.Message{Role: "assistant", Text: "all read"}, nil
	}, reg)
	a.Dir = t.TempDir()

	var events []event.Event
	a.OnEvent = func(e event.Event) {
		if e.Sequence != len(events)+1 {
			t.Errorf("non-monotonic event sequence: got %d at index %d", e.Sequence, len(events))
		}
		events = append(events, e)
	}

	res, err := a.Run(context.Background(), "read both")
	if err != nil || res.Text != "all read" {
		t.Fatalf("Run failed: res=%+v err=%v", res, err)
	}
	if len(a.History) < 4 || a.History[2].ID != "ca" || a.History[2].Text != "res-a" || a.History[3].ID != "cb" || a.History[3].Text != "res-b" {
		t.Fatalf("unexpected history ordering: %+v", a.History)
	}

	// Verify enabling a plugin disables parallel execution so hooks stay sequential.
	var hookOrder []string
	if err := a.Enable(plugin.Plugin{
		Before: func(c model.Call) error { hookOrder = append(hookOrder, "before:"+c.ID); return nil },
		After:  func(m model.Message) error { hookOrder = append(hookOrder, "after:"+m.ID); return nil },
	}); err != nil {
		t.Fatal(err)
	}
	a.Tools["seq_read"] = tool.Tool{
		Schema: tool.Schema(""),
		Risk:   false,
		Run:    func(context.Context, tool.Args) (string, error) { return "seq", nil },
	}
	pStep := 0
	a.Model = func(context.Context, model.Request) (model.Message, error) {
		pStep++
		if pStep == 1 {
			return model.Message{
				Role: "assistant",
				Calls: []model.Call{
					{ID: "s1", Fn: model.Function{Name: "seq_read", Arguments: "{}"}},
					{ID: "s2", Fn: model.Function{Name: "seq_read", Arguments: "{}"}},
				},
			}, nil
		}
		return model.Message{Role: "assistant", Text: "seq done"}, nil
	}
	events = nil
	if _, err := a.Run(context.Background(), "seq"); err != nil {
		t.Fatalf("sequential plugin run failed: %v", err)
	}
	wantOrder := []string{"before:s1", "after:s1", "before:s2", "after:s2"}
	if strings.Join(hookOrder, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("plugin hookOrder = %v, want %v", hookOrder, wantOrder)
	}
}
