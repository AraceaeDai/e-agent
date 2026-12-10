package tui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"eagent/sdk"
	"eagent/sdk/tool"
	"github.com/charmbracelet/x/ansi"
)

func TestLayout(t *testing.T) {
	m := newModel(sdk.NewAt(t.TempDir()), nil)
	m.receive(sdk.Event{Kind: sdk.ModelDelta, Delta: sdk.Delta{Text: "中文回答"}})
	m.finish(finished{result: sdk.Result{Text: "中文回答"}})
	m.add("工具", strings.Repeat("中文内容", 60)+"\x1b]52;c;bad\a")
	for _, size := range [][2]int{{100, 30}, {44, 16}, {24, 9}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		v := m.View().Content
		if len(strings.Split(v, "\n")) != size[1] || strings.Contains(v, "\x1b]52") {
			t.Fatal(v)
		}
		for _, line := range strings.Split(v, "\n") {
			if ansi.StringWidth(line) > size[0] {
				t.Fatal(line)
			}
		}
	}
	if len(m.items) != 2 {
		t.Fatal("duplicate reply")
	}
}
func TestApproval(t *testing.T) {
	cases := []struct {
		name string
		keys []tea.KeyPressMsg
		want sdk.ApprovalDecision
	}{
		{name: "default enter denies", keys: []tea.KeyPressMsg{{Code: tea.KeyEnter}}, want: sdk.Deny},
		{name: "esc denies", keys: []tea.KeyPressMsg{{Code: tea.KeyEsc}}, want: sdk.Deny},
		{name: "n denies", keys: []tea.KeyPressMsg{{Code: 'n', Text: "n"}}, want: sdk.Deny},
		{name: "y allows once", keys: []tea.KeyPressMsg{{Code: 'y', Text: "y"}}, want: sdk.AllowOnce},
		{name: "a allows session", keys: []tea.KeyPressMsg{{Code: 'a', Text: "a"}}, want: sdk.AllowSession},
		{name: "left enter allows session", keys: []tea.KeyPressMsg{{Code: tea.KeyLeft}, {Code: tea.KeyEnter}}, want: sdk.AllowSession},
		{name: "left left enter allows once", keys: []tea.KeyPressMsg{{Code: tea.KeyLeft}, {Code: tea.KeyLeft}, {Code: tea.KeyEnter}}, want: sdk.AllowOnce},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := newModel(sdk.NewAt(t.TempDir()), nil)
			defer m.close()
			a := &approval{
				req:   sdk.ApprovalRequest{Tool: "edit_file", Source: "/repo", Preview: "--- a/x.go\n+++ b/x.go"},
				reply: make(chan sdk.ApprovalDecision, 1),
			}
			m.ask = a
			v := m.View().Content
			if !strings.Contains(v, "edit_file") || !strings.Contains(v, "--- a/x.go") {
				t.Fatalf("expected tool name and preview in approval view, got:\n%s", v)
			}
			for _, k := range tc.keys {
				m.Update(k)
			}
			if got := <-a.reply; got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestStructuredApprovalSessionAllowSkipsSecondPrompt(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	runs := 0
	a.Tools["probe"] = sdk.Tool{
		Source: "/repo",
		Schema: tool.Schema(""),
		Risk:   true,
		Preview: func(sdk.Args) (string, error) {
			return "probe-diff-preview", nil
		},
		Run: func(context.Context, sdk.Args) (string, error) {
			runs++
			return "ok", nil
		},
	}
	step := 0
	a.Model = func(context.Context, sdk.Request) (sdk.Message, error) {
		step++
		switch step {
		case 1:
			return sdk.Message{Role: "assistant", Calls: []sdk.Call{{ID: "c1", Fn: sdk.Function{Name: "probe", Arguments: "{}"}}}}, nil
		case 2:
			return sdk.Message{Role: "assistant", Calls: []sdk.Call{{ID: "c2", Fn: sdk.Function{Name: "probe", Arguments: "{}"}}}}, nil
		default:
			return sdk.Message{Role: "assistant", Text: "all done"}, nil
		}
	}

	m := newModel(a, nil)
	cmd := m.start("run twice")
	prompts := 0
	for m.busy {
		_, cmd = m.Update(cmd())
		if m.ask != nil {
			prompts++
			if m.ask.req.Tool != "probe" || m.ask.req.Preview != "probe-diff-preview" {
				t.Fatalf("unexpected structured approval request: %+v", m.ask.req)
			}
			m.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
		}
	}
	m.close()

	if prompts != 1 {
		t.Fatalf("expected 1 prompt with AllowSession, got %d", prompts)
	}
	if runs != 2 {
		t.Fatalf("expected 2 tool executions, got %d", runs)
	}
	if a.Policy != nil {
		t.Fatal("expected TUI-owned Policy to be restored on close")
	}
}
func TestRun(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	a.Stream = func(ctx context.Context, r sdk.Request, emit func(sdk.Delta)) (sdk.Message, error) {
		emit(sdk.Delta{Text: "hello"})
		return sdk.Message{Role: "assistant", Text: "hello"}, nil
	}
	m := newModel(a, nil)
	defer m.close()
	cmd := m.start("hi")
	for m.busy {
		_, cmd = m.Update(cmd())
	}
	if len(m.items) != 2 || m.items[1].body != "hello" {
		t.Fatal(m.items)
	}
}

func TestCancelReleasesApproval(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	called := false
	a.Tools["probe"] = sdk.Tool{Risk: true, Schema: tool.Schema(""), Run: func(context.Context, sdk.Args) (string, error) { called = true; return "", nil }}
	a.Model = func(context.Context, sdk.Request) (sdk.Message, error) {
		return sdk.Message{Role: "assistant", Calls: []sdk.Call{{ID: "one", Fn: sdk.Function{Name: "probe", Arguments: "{}"}}}}, nil
	}
	m := newModel(a, nil)
	defer m.close()
	cmd := m.start("test")
	asked := false
	for m.busy {
		_, cmd = m.Update(cmd())
		if m.ask != nil {
			asked = true
			m.interrupt()
		}
	}
	if !asked || called {
		t.Fatal("cancel must release approval without executing")
	}
}

func TestPaletteAndToolDetails(t *testing.T) {
	m := newModel(sdk.NewAt(t.TempDir()), nil)
	defer m.close()
	m.editor.SetValue("/hel")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(m.items) != 1 || m.items[0].label != "操作" {
		t.Fatal(m.items)
	}
	m.receive(sdk.Event{Kind: sdk.ToolRequested, CallID: "a", Tool: "probe"})
	m.receive(sdk.Event{Kind: sdk.ToolResult, CallID: "a", Text: strings.Repeat("x", 90) + "tail-marker"})
	if strings.Contains(m.View().Content, "tail-marker") {
		t.Fatal("expected collapsed output")
	}
	m.expanded = true
	if !strings.Contains(m.View().Content, "tail-marker") {
		t.Fatal("missing expanded output")
	}
}
