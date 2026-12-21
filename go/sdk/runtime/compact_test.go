package runtime

import (
	"context"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/internal/history"
	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
)

func TestSingleTurnCompactionFallback(t *testing.T) {
	bigOut := strings.Repeat("x", 4000)
	reg := tool.Registry{
		"big": {
			Description: "returns large output",
			Schema:      tool.Schema(""),
			Run: func(context.Context, tool.Args) (string, error) {
				return bigOut, nil
			},
		},
	}
	a := New(t.TempDir(), nil, reg)
	a.Dir = t.TempDir()
	a.Reserve = 200
	a.Window = 2500

	var compactRequested int
	a.OnEvent = func(ev event.Event) {
		if ev.Kind == event.CompactRequested {
			compactRequested++
		}
	}

	step := 0
	var seenThirdReq []model.Message
	a.Model = func(_ context.Context, r model.Request) (model.Message, error) {
		step++
		switch step {
		case 1:
			return model.Message{Role: "assistant", Calls: []model.Call{{ID: "c1", Type: "function", Fn: model.Function{Name: "big", Arguments: "{}"}}}}, nil
		case 2:
			return model.Message{Role: "assistant", Calls: []model.Call{{ID: "c2", Type: "function", Fn: model.Function{Name: "big", Arguments: "{}"}}}}, nil
		default:
			seenThirdReq = r.Messages
			return model.Message{Role: "assistant", Text: "done"}, nil
		}
	}

	res, err := a.Run(context.Background(), "go")
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if res.Text != "done" || compactRequested == 0 {
		t.Fatalf("unexpected result: text=%q compactRequested=%d", res.Text, compactRequested)
	}
	if !strings.HasPrefix(a.Folded["c1"], "[folded tool output: 4000 bytes] ") {
		t.Fatalf("expected c1 folded, got %q", a.Folded["c1"])
	}
	if _, ok := a.Folded["c2"]; ok {
		t.Fatalf("expected most recent tool output c2 unfolded")
	}

	var sawFoldedC1, sawFullC2 bool
	for _, m := range seenThirdReq {
		if m.Role == "tool" && m.ID == "c1" && strings.HasPrefix(m.Text, "[folded tool output: 4000 bytes] ") {
			sawFoldedC1 = true
		}
		if m.Role == "tool" && m.ID == "c2" && m.Text == bigOut {
			sawFullC2 = true
		}
	}
	if !sawFoldedC1 || !sawFullC2 {
		t.Fatalf("third request did not receive expected folded/full tool views: c1=%v c2=%v", sawFoldedC1, sawFullC2)
	}

	// Verify session save/restore preserves Folded and History invariants.
	id := a.ID
	a.Session = session.Session{}
	if _, err := a.Resume(id); err != nil {
		t.Fatalf("Resume failed: %v", err)
	}
	if !strings.HasPrefix(a.Folded["c1"], "[folded tool output: 4000 bytes] ") {
		t.Fatalf("Resume did not restore Folded: %v", a.Folded)
	}
}

func testAgent(t *testing.T) *Agent { return New(t.TempDir(), nil, tool.Registry{"demo": {}}) }

func longChat(t *testing.T) *Agent {
	a := testAgent(t)
	a.History = []model.Message{{Role: "user", Text: strings.Repeat("old", 600)}, {Role: "assistant", Text: "done"}, {Role: "user", Text: "recent"}}
	return a
}

func TestCompact(t *testing.T) {
	a := longChat(t)
	a.Model = func(context.Context, model.Request) (model.Message, error) { return model.Message{}, nil }
	if a.Compact(context.Background()) == nil || a.Cut != 0 {
		t.Fatal()
	}
	a.Model = func(context.Context, model.Request) (model.Message, error) {
		return model.Message{Role: "assistant", Text: "brief"}, nil
	}
	if a.Compact(context.Background()) != nil || len(a.History) != 3 || history.View(&a.Session, a.History)[1].Text != "recent" {
		t.Fatal()
	}
}

func TestOverflow(t *testing.T) {
	a := longChat(t)
	n := 0
	a.Model = func(_ context.Context, q model.Request) (model.Message, error) {
		if len(q.Tools) == 0 {
			return model.Message{Text: "short"}, nil
		}
		n++
		return model.Message{}, model.ErrWindow
	}
	a.Run(context.Background(), "next")
	if n != 2 || a.Cut != 2 {
		t.Fatal(n, a.Cut)
	}
	a.Window = 1
	a.Run(context.Background(), "large")
	if n != 2 {
		t.Fatal(n)
	}
}
