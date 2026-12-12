package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/AraceaeDai/e-agent/go/extensions/plugin"
	"github.com/AraceaeDai/e-agent/go/sdk"
	sdkmodel "github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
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

func TestToolArgsAndLiveToolOutput(t *testing.T) {
	m := newModel(sdk.NewAt(t.TempDir()), nil)
	defer m.close()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	m.receive(sdk.Event{Kind: sdk.ToolRequested, CallID: "c1", Tool: "read_file", Arguments: `{"path":"go/main.go"}`})
	m.receive(sdk.Event{Kind: sdk.ToolResult, CallID: "c1", Tool: "read_file", Text: "package main"})

	m.receive(sdk.Event{Kind: sdk.ToolRequested, CallID: "c2", Tool: "search", Arguments: `{"query":"foo"}`})
	m.receive(sdk.Event{Kind: sdk.ToolResult, CallID: "c2", Tool: "search", Text: "error: search failed"})

	m.receive(sdk.Event{Kind: sdk.ToolRequested, CallID: "c3", Tool: "run_command", Arguments: `{"argv":["go","test","./..."]}`})
	for _, chunk := range []string{"=== RUN Test1\n", "=== RUN Test2\n", "=== RUN Test3\n", "=== RUN Test4\n", "=== RUN Test5\n", "live-tail-line\n"} {
		m.receive(sdk.Event{Kind: sdk.ToolOutput, CallID: "c3", Tool: "run_command", Text: chunk})
	}

	plainCollapsed := ansi.Strip(m.View().Content)
	for _, want := range []string{`read_file go/main.go`, `search "foo"`, `run_command go test ./...`, "live-tail-line"} {
		if !strings.Contains(plainCollapsed, want) {
			t.Fatalf("collapsed view missing %q:\n%s", want, plainCollapsed)
		}
	}
	if strings.Contains(plainCollapsed, "=== RUN Test1") {
		t.Fatalf("expected collapsed live output to show only recent tail, got:\n%s", plainCollapsed)
	}

	// Expanded view shows full live output and keeps tool args visible.
	m.Update(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	if !m.expanded {
		t.Fatal("expected ctrl+o to toggle expanded")
	}
	plainExpanded := ansi.Strip(m.View().Content)
	for _, want := range []string{`read_file go/main.go`, `run_command go test ./...`, "=== RUN Test1", "live-tail-line"} {
		if !strings.Contains(plainExpanded, want) {
			t.Fatalf("expanded view missing %q:\n%s", want, plainExpanded)
		}
	}

	// Complete run_command with exit 0 and exit 1
	m.expanded = false
	m.receive(sdk.Event{Kind: sdk.ToolResult, CallID: "c3", Tool: "run_command", Text: `{"exit":0,"stdout":"ok","stderr":""}`})
	m.receive(sdk.Event{Kind: sdk.ToolRequested, CallID: "c4", Tool: "run_command", Arguments: `{"argv":["go","vet","./..."]}`})
	m.receive(sdk.Event{Kind: sdk.ToolResult, CallID: "c4", Tool: "run_command", Text: `{"exit":1,"stdout":"","stderr":"vet fail"}`})
	plainDone := ansi.Strip(m.View().Content)
	for _, want := range []string{"✓ run_command go test ./...", "退出码 0", "× run_command go vet ./...", "退出码 1"} {
		if !strings.Contains(plainDone, want) {
			t.Fatalf("completed tool view missing %q:\n%s", want, plainDone)
		}
	}

	// clipLiveOutput keeps UTF-8 valid when truncating long output.
	longUTF8 := strings.Repeat("中", maxLiveOutputBytes)
	clipped := clipLiveOutput(longUTF8)
	if !strings.HasPrefix(clipped, "…") || len(clipped) > maxLiveOutputBytes+len("…") {
		t.Fatalf("unexpected clipped length %d", len(clipped))
	}
}

func TestInputHistoryAndDraftPreservation(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	a.Model = func(context.Context, sdk.Request) (sdk.Message, error) {
		return sdk.Message{Role: "assistant", Text: "ok"}, nil
	}
	m := newModel(a, func(s string) string { return "ran " + s })
	defer m.close()

	// Empty history: up/down are no-ops.
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.editor.Value() != "" {
		t.Fatalf("expected empty editor, got %q", m.editor.Value())
	}

	// Submit two prompts (plus duplicate to test dedup).
	m.submit("/help", false)
	m.submit("/help", false)
	m.submit("/skills", false)
	if len(m.history) != 2 {
		t.Fatalf("history len = %d, want 2: %#v", len(m.history), m.history)
	}

	// Type an unsent draft and navigate Up -> Up -> Up (clamped) -> Down -> Down (draft restored).
	m.editor.SetValue("partial draft")
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if got := m.editor.Value(); got != "/skills" {
		t.Fatalf("first Up = %q, want /skills", got)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if got := m.editor.Value(); got != "/help" {
		t.Fatalf("second Up = %q, want /help", got)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if got := m.editor.Value(); got != "/help" {
		t.Fatalf("clamped Up = %q, want /help", got)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if got := m.editor.Value(); got != "/skills" {
		t.Fatalf("first Down = %q, want /skills", got)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if got := m.editor.Value(); got != "partial draft" {
		t.Fatalf("draft not restored on Down: got %q, want %q", got, "partial draft")
	}

	// During approval dialog, Up/Down scrolls preview instead of changing editor history.
	m.editor.SetValue("keep me")
	m.ask = &approval{
		req:   sdk.ApprovalRequest{Tool: "edit_file", Preview: strings.Repeat("line\n", 30)},
		reply: make(chan sdk.ApprovalDecision, 1),
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	if m.editor.Value() != "keep me" {
		t.Fatalf("approval navigation mutated editor: %q", m.editor.Value())
	}
	m.ask = nil

	// Esc clears editor and resets history index.
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.editor.Value() != "" || m.histIdx != -1 {
		t.Fatalf("esc did not reset editor/history: val=%q idx=%d", m.editor.Value(), m.histIdx)
	}

	// Multiline input with Alt+Enter moves within lines before recalling history.
	m.editor.SetValue("line1")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModAlt})
	m.editor.InsertString("line2")
	if m.editor.LineCount() != 2 {
		t.Fatalf("expected 2 lines after alt+enter, got %d", m.editor.LineCount())
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if !strings.Contains(m.editor.Value(), "line1") {
		t.Fatalf("Up from line 2 should stay in multiline editor, got %q", m.editor.Value())
	}
}

func TestSlashCommandsSessionsRestoreAndCompact(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	a.Dir = t.TempDir()
	if err := a.Enable(plugin.Plan()); err != nil {
		t.Fatal(err)
	}
	a.Model = func(context.Context, sdk.Request) (sdk.Message, error) {
		return sdk.Message{Role: "assistant", Text: "compacted summary"}, nil
	}

	m := newModel(a, func(s string) string {
		if strings.HasPrefix(s, "/resume ") {
			id := strings.TrimSpace(strings.TrimPrefix(s, "/resume "))
			if _, err := a.Resume(id); err != nil {
				return err.Error()
			}
			return "resumed " + id
		}
		if s == "/new" {
			if err := a.NewSession(); err != nil {
				return err.Error()
			}
			return a.ID
		}
		return "custom:" + s
	})
	defer m.close()
	if m.Init() == nil {
		t.Fatal("expected Init focus command")
	}

	// /sessions when empty shows notice.
	m.submit("/sessions", false)
	if !strings.Contains(m.notice, "暂无") {
		t.Fatalf("expected empty sessions notice, got %q", m.notice)
	}

	// Save two sessions and verify /sessions picker + /resume + restore.
	sOld := session.Session{
		Stop:    "older task",
		History: []sdk.Message{{Role: "user", Text: "old"}},
	}
	if err := sOld.Save(a.Dir, a.Root); err != nil {
		t.Fatal(err)
	}
	time.Sleep(15 * time.Millisecond)
	sNew := session.Session{
		Stop: "newer task",
		History: []sdk.Message{
			{Role: "user", Text: "fix bug"},
			{Role: "assistant", Text: "checking", Calls: []sdk.Call{{ID: "c1", Fn: sdk.Function{Name: "read_file", Arguments: `{"path":"a.go"}`}}}},
			{Role: "tool", ID: "c1", Text: "file body"},
		},
	}
	if err := sNew.Save(a.Dir, a.Root); err != nil {
		t.Fatal(err)
	}

	m.submit("/sessions", false)
	if len(m.sessions) != 2 || !strings.Contains(m.sessions[0].cmd, sNew.ID) {
		t.Fatalf("expected newest session first, got %+v", m.sessions)
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "切换会话") {
		t.Fatal("expected session selector panel in view")
	}
	// Cycle down and up in palette, then select first (newest).
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if a.ID != sNew.ID {
		t.Fatalf("expected resumed session %s, got %s", sNew.ID, a.ID)
	}
	restoredView := ansi.Strip(m.View().Content)
	if !strings.Contains(restoredView, "read_file a.go") || !strings.Contains(restoredView, "fix bug") {
		t.Fatalf("restored transcript missing expected items:\n%s", restoredView)
	}

	// ctrl+p opens command palette; tab fills command; esc closes.
	m.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	if m.editor.Value() != "/" {
		t.Fatalf("ctrl+p value = %q, want /", m.editor.Value())
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if !strings.HasPrefix(m.editor.Value(), "/") {
		t.Fatalf("tab completion value = %q", m.editor.Value())
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.editor.Value() != "" {
		t.Fatalf("esc should clear palette, got %q", m.editor.Value())
	}

	// /new resets session.
	m.submit("/new", false)
	if a.ID == sNew.ID {
		t.Fatal("/new did not create a new session")
	}

	// /compact runs asynchronously via worker.
	longMsg := strings.Repeat("detailed conversation context ", 20)
	a.History = []sdk.Message{
		{Role: "user", Text: longMsg},
		{Role: "assistant", Text: longMsg},
		{Role: "user", Text: longMsg},
		{Role: "assistant", Text: longMsg},
	}
	cmd := m.submit("/compact", false)
	for m.busy && cmd != nil {
		_, cmd = m.Update(cmd())
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "已压缩历史") {
		t.Fatalf("expected compact confirmation in view:\n%s", ansi.Strip(m.View().Content))
	}

	// /exit returns tea.Quit.
	if quitCmd := m.submit("/exit", false); quitCmd == nil {
		t.Fatal("expected tea.Quit command for /exit")
	}
}

func TestScrollBusyQueueAndFinishStates(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	started := make(chan struct{})
	release := make(chan struct{})
	a.Model = func(ctx context.Context, _ sdk.Request) (sdk.Message, error) {
		select {
		case <-started:
		default:
			close(started)
		}
		select {
		case <-release:
			return sdk.Message{Role: "assistant", Text: "# Heading\n- bullet\n```go\nfmt.Println()\n```"}, nil
		case <-ctx.Done():
			return sdk.Message{}, ctx.Err()
		}
	}

	m := newModel(a, nil)
	defer m.close()
	m.root = "/repo"
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	// Test small window fallback view.
	m.Update(tea.WindowSizeMsg{Width: 20, Height: 6})
	if !strings.Contains(m.View().Content, "请放大终端窗口") {
		t.Fatalf("expected small window warning, got:\n%s", m.View().Content)
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	// Start a run and exercise busy-mode commands: /steer, /follow, unknown slash, /cancel.
	cmd := m.start("initial")
	<-started
	m.submit("/badcmd", false)
	if !strings.Contains(m.notice, "/steer") {
		t.Fatalf("expected busy slash notice, got %q", m.notice)
	}
	m.submit("/steer adjust", false)
	if m.notice != "已排队" {
		t.Fatalf("expected queued notice for steer, got %q", m.notice)
	}
	m.submit("/follow next", false)
	m.submit("/cancel", false)
	if !m.cancelling {
		t.Fatal("expected cancelling=true after /cancel")
	}
	for m.busy && cmd != nil {
		_, cmd = m.Update(cmd())
	}
	// Drained pending steer/follow appear as 未发送.
	if !strings.Contains(ansi.Strip(m.View().Content), "未发送") {
		t.Fatalf("expected drained pending items in view:\n%s", ansi.Strip(m.View().Content))
	}

	// Test ctrl+c when idle returns tea.Quit.
	_, quitCmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if quitCmd == nil {
		t.Fatal("expected ctrl+c when idle to quit")
	}

	// Test events & finish edge cases (usage, budget, warning, input accepted, edited, command exit, error).
	m.receive(sdk.Event{Kind: sdk.BudgetEstimated, Estimate: 1000, Window: 10000})
	m.receive(sdk.Event{Kind: sdk.UsageReported, Usage: sdk.Usage{TotalTokens: 123}})
	m.receive(sdk.Event{Kind: sdk.InputAccepted, Text: "extra input"})
	m.receive(sdk.Event{Kind: sdk.Warning, Text: "watch out"})
	m.receive(sdk.Event{Kind: sdk.CompactRequested})
	m.receive(sdk.Event{Kind: sdk.ToolResult, CallID: "", Text: "orphan result"})
	m.receive(sdk.Event{Kind: sdk.ModelDelta, Delta: sdk.Delta{Text: "partial"}})
	exitZero := 0
	m.finish(finished{
		result: sdk.Result{LastCommand: `{"argv":["go","test"]} exit=0`, LastExit: &exitZero},
		err:    errors.New("interrupted"),
	})
	exitOne := 1
	m.finish(finished{
		result: sdk.Result{Text: "# Title\n- item\n```go\nx := 1\n```", LastCommand: `FAILED: {"argv":["go","test"]} exit=1`, LastExit: &exitOne},
	})
	m.finish(finished{result: sdk.Result{Edited: true}})

	// Scrolling with PgUp, PgDn, MouseWheelUp, MouseWheelDown, and Esc return.
	for i := 0; i < 20; i++ {
		m.add("你", "filler line")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgUp})
	if m.offset == 0 {
		t.Fatal("expected pgup to increase scroll offset")
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "回看中") {
		t.Fatal("expected scrollback status in header")
	}
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.offset != 0 {
		t.Fatalf("expected esc to reset scroll offset, got %d", m.offset)
	}
}

func TestPlanBuildModeToggleShiftTabAndCommands(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	roBuild := policy.NewPolicy(policy.ReadOnlyCommandsRule())
	m := newModelWithOptions(a, nil, Options{Plan: true, BuildPolicy: roBuild})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	// Starts in Plan mode from Options{Plan: true}
	if !m.planMode {
		t.Fatal("expected initial planMode=true")
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "[Plan 只读]") {
		t.Fatalf("expected [Plan 只读] badge in View:\n%s", ansi.Strip(m.View().Content))
	}
	if a.Policy.Evaluate(policy.Request{Tool: "write_file"}) != policy.RuleDeny {
		t.Fatal("expected write_file to be denied in plan mode")
	}
	if a.Policy.Evaluate(policy.Request{Tool: "edit_file"}) != policy.RuleDeny {
		t.Fatal("expected edit_file to be denied in plan mode")
	}
	if a.Policy.Evaluate(policy.Request{Tool: "run_command", Args: map[string]any{"argv": []string{"rg", "foo"}}}) != policy.RuleAllow {
		t.Fatal("expected safe rg command to be auto-allowed in plan mode")
	}

	// Shift+Tab toggles back to Build mode and restores BuildPolicy (roBuild).
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if m.planMode {
		t.Fatal("expected Shift+Tab to disable planMode")
	}
	if strings.Contains(ansi.Strip(m.View().Content), "[Plan 只读]") {
		t.Fatal("expected [Plan 只读] badge to disappear in build mode")
	}
	if a.Policy != roBuild {
		t.Fatal("expected BuildPolicy to be restored on exiting plan mode")
	}
	if a.Policy.Evaluate(policy.Request{Tool: "write_file"}) != policy.RuleAsk {
		t.Fatal("expected write_file to require approval (RuleAsk) in build mode")
	}

	// Shift+Tab toggles Plan mode back on while keeping editor draft intact.
	m.editor.SetValue("keep draft")
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if !m.planMode || m.editor.Value() != "keep draft" {
		t.Fatalf("expected planMode=true and draft preserved, plan=%v val=%q", m.planMode, m.editor.Value())
	}

	// /build and /plan slash commands also toggle cleanly.
	m.submit("/build", false)
	if m.planMode || a.Policy != roBuild {
		t.Fatal("expected /build to restore build mode and policy")
	}
	m.submit("/plan", false)
	if !m.planMode || a.Policy.Evaluate(policy.Request{Tool: "write_file"}) != policy.RuleDeny {
		t.Fatal("expected /plan to re-enable plan mode")
	}

	// close() still resets a.Policy to nil because a.Policy was initially nil (m.ownsPolicy == true).
	m.close()
	if a.Policy != nil {
		t.Fatal("expected m.ownsPolicy cleanup to restore nil Policy on close")
	}
}

func TestMidSessionModelSwitchAndCustomCommandTemplates(t *testing.T) {
	workDir := t.TempDir()
	cmdDir := filepath.Join(workDir, ".agents", "commands")
	if err := os.MkdirAll(cmdDir, 0755); err != nil {
		t.Fatal(err)
	}
	tmpl := "---\ndescription: 安全审计\n---\n执行安全审计: $ARGUMENTS\n"
	if err := os.WriteFile(filepath.Join(cmdDir, "audit.md"), []byte(tmpl), 0600); err != nil {
		t.Fatal(err)
	}

	var gotModel, gotPrompt string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		gotModel = req.Model
		for i := len(req.Messages) - 1; i >= 0; i-- {
			if req.Messages[i].Role == "user" {
				gotPrompt = req.Messages[i].Content
				break
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"审计完成\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()

	t.Setenv("OPENAI_BASE_URL", srv.URL)
	t.Setenv("OPENAI_API_KEY", "test-key")
	t.Setenv("OPENAI_MODEL", "initial-model")
	t.Setenv("EAGENT_WINDOW", "")

	a := sdk.NewAt(workDir)
	m := newModelWithOptions(a, nil, Options{Stream: true})
	defer m.close()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	// Verify /plan, /build, /model, and /audit appear in "/" command palette.
	m.editor.SetValue("/")
	opts := m.options()
	found := map[string]string{}
	for _, c := range opts {
		found[c.cmd] = c.hint
	}
	for _, wantCmd := range []string{"/plan", "/build", "/model ", "/audit"} {
		if _, ok := found[wantCmd]; !ok {
			t.Fatalf("missing %q in command palette: %+v", wantCmd, opts)
		}
	}
	if found["/audit"] != "安全审计" {
		t.Fatalf("expected /audit hint '安全审计', got %q", found["/audit"])
	}

	// Switch model mid-session via /model <name>.
	m.submit("/model gpt-5", false)
	if m.name != "gpt-5" {
		t.Fatalf("m.name = %q, want gpt-5", m.name)
	}
	if a.Window != sdkmodel.DefaultWindow("gpt-5") {
		t.Fatalf("a.Window = %d, want %d", a.Window, sdkmodel.DefaultWindow("gpt-5"))
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "已切换模型: gpt-5") {
		t.Fatalf("expected model switch notice in View:\n%s", ansi.Strip(m.View().Content))
	}

	// Execute custom command template /audit with arguments.
	cmd := m.submit("/audit internal/auth", false)
	for m.busy && cmd != nil {
		_, cmd = m.Update(cmd())
	}
	if gotModel != "gpt-5" {
		t.Fatalf("server saw model %q, want gpt-5", gotModel)
	}
	if gotPrompt != "执行安全审计: internal/auth" {
		t.Fatalf("server saw prompt %q, want expanded template", gotPrompt)
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "审计完成") {
		t.Fatalf("expected model reply in View:\n%s", ansi.Strip(m.View().Content))
	}
}

func TestAtFileFuzzyAutocompleteWithoutPrematureSubmit(t *testing.T) {
	workDir := t.TempDir()
	for _, rel := range []string{
		"README.md",
		"go/sdk/sdk.go",
		"go/internal/cli/cli.go",
		"go/internal/tui/app.go",
	} {
		full := filepath.Join(workDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("package x\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	var submitted string
	a := sdk.NewAt(workDir)
	a.Model = func(_ context.Context, q sdk.Request) (sdk.Message, error) {
		for i := len(q.Messages) - 1; i >= 0; i-- {
			if q.Messages[i].Role == "user" {
				submitted = q.Messages[i].Text
				break
			}
		}
		return sdk.Message{Role: "assistant", Text: "checked"}, nil
	}

	m := newModel(a, nil)
	defer m.close()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	// Typing "@" at the end opens file menu with files only (no directories ending with "/").
	m.editor.SetValue("请查看 @")
	opts := m.options()
	if len(opts) != 4 {
		t.Fatalf("expected 4 workspace files in @ menu, got %+v", opts)
	}
	for _, c := range opts {
		if !strings.HasPrefix(c.cmd, "@") || strings.HasSuffix(c.cmd, "/") {
			t.Fatalf("unexpected @ candidate: %+v", c)
		}
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "引用文件") {
		t.Fatalf("expected @ file panel header in View:\n%s", ansi.Strip(m.View().Content))
	}

	// Esc dismisses @ menu WITHOUT losing draft text.
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.isAtMenu() {
		t.Fatal("expected Esc to dismiss @ menu")
	}
	if m.editor.Value() != "请查看 @" {
		t.Fatalf("expected Esc to preserve draft, got %q", m.editor.Value())
	}

	// Fuzzy filter "@cli" matches go/internal/cli/cli.go; Enter inserts "@go/internal/cli/cli.go " WITHOUT submitting!
	m.editor.SetValue("请查看 @cli")
	m.atDismissed = ""
	opts = m.options()
	if len(opts) == 0 || opts[0].cmd != "@go/internal/cli/cli.go" {
		t.Fatalf("expected top fuzzy match @go/internal/cli/cli.go, got %+v", opts)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.busy {
		t.Fatal("Enter on @file candidate must not submit prompt prematurely")
	}
	if got := m.editor.Value(); got != "请查看 @go/internal/cli/cli.go " {
		t.Fatalf("after Enter completion, editor = %q, want %q", got, "请查看 @go/internal/cli/cli.go ")
	}
	if m.isAtMenu() {
		t.Fatal("expected @ menu to close after inserting trailing space")
	}

	// Tab completion on a second @file token also inserts cleanly.
	m.editor.SetValue(m.editor.Value() + "以及 @tuapp")
	opts = m.options()
	if len(opts) == 0 || opts[0].cmd != "@go/internal/tui/app.go" {
		t.Fatalf("expected fuzzy subsequence match @go/internal/tui/app.go, got %+v", opts)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if m.busy {
		t.Fatal("Tab on @file candidate must not submit prompt")
	}
	if got := m.editor.Value(); got != "请查看 @go/internal/cli/cli.go 以及 @go/internal/tui/app.go " {
		t.Fatalf("after Tab completion, editor = %q", got)
	}

	// Pressing Enter now submits the completed prompt.
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	for m.busy && cmd != nil {
		_, cmd = m.Update(cmd())
	}
	if submitted != "请查看 @go/internal/cli/cli.go 以及 @go/internal/tui/app.go" {
		t.Fatalf("submitted prompt = %q", submitted)
	}
}

func TestCachedAndReasoningFooterAndNarrowLayout(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	m := newModelWithOptions(a, nil, Options{Plan: true, Model: "deepseek-reasoner"})
	defer m.close()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	m.receive(sdk.Event{Kind: sdk.BudgetEstimated, Estimate: 12800, Window: 128000})
	m.receive(sdk.Event{Kind: sdk.UsageReported, Usage: sdk.Usage{
		InputTokens:     200,
		OutputTokens:    100,
		TotalTokens:     300,
		CachedTokens:    150,
		ReasoningTokens: 60,
	}})

	plain := ansi.Strip(m.View().Content)
	for _, want := range []string{"[Plan 只读]", "本轮 300 tokens (缓存 150) (思考 60)", "上下文约 10%"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("footer missing %q:\n%s", want, plain)
		}
	}

	// Verify narrow layout bounds still hold with plan badge + cached/reasoning stats.
	for _, size := range [][2]int{{100, 30}, {44, 16}, {24, 9}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		v := m.View().Content
		lines := strings.Split(v, "\n")
		if len(lines) != size[1] {
			t.Fatalf("size %v line count = %d, want %d", size, len(lines), size[1])
		}
		for _, line := range lines {
			if ansi.StringWidth(line) > size[0] {
				t.Fatalf("size %v line width %d > %d: %q", size, ansi.StringWidth(line), size[0], line)
			}
		}
	}

	// restore() resets cached and reasoning counters.
	m.restore()
	if m.tokens != 0 || m.cached != 0 || m.reasoning != 0 {
		t.Fatalf("expected restore() to reset counters, got tokens=%d cached=%d reasoning=%d", m.tokens, m.cached, m.reasoning)
	}
}
