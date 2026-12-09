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
	for _, allow := range []bool{false, true} {
		m := newModel(sdk.NewAt(t.TempDir()), nil)
		a := &approval{detail: "run", reply: make(chan bool, 1)}
		m.ask = a
		if allow {
			m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		if <-a.reply != allow {
			t.Fatal("wrong decision")
		}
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
