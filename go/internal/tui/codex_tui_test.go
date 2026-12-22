package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/AraceaeDai/e-agent/go/sdk"
	sdkmodel "github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/charmbracelet/x/ansi"
)

func TestReasoningStreamingCollapseExpandAndRestore(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	m := newModel(a, nil)
	defer m.close()
	m.Update(tea.WindowSizeMsg{Width: 90, Height: 24})

	m.receive(sdk.Event{Kind: sdk.ModelDelta, Delta: sdk.Delta{Reasoning: "step one\nstep two"}})
	liveView := ansi.Strip(m.View().Content)
	if !strings.Contains(liveView, "思考中") || !strings.Contains(liveView, "step two") {
		t.Fatalf("expected live reasoning view, got:\n%s", liveView)
	}

	// Text delta finalizes reasoning into a compact collapsed cell.
	m.receive(sdk.Event{Kind: sdk.ModelDelta, Delta: sdk.Delta{Text: "final answer"}})
	collapsedView := ansi.Strip(m.View().Content)
	if !strings.Contains(collapsedView, "已思考") || !strings.Contains(collapsedView, "step one") || !strings.Contains(collapsedView, "共 2 行") {
		t.Fatalf("expected compact collapsed reasoning summary, got:\n%s", collapsedView)
	}
	if strings.Contains(collapsedView, "step two") {
		t.Fatalf("expected collapsed reasoning to hide line 2, got:\n%s", collapsedView)
	}

	// Ctrl+O expands full reasoning text.
	m.Update(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	expandedView := ansi.Strip(m.View().Content)
	if !strings.Contains(expandedView, "│ step one") || !strings.Contains(expandedView, "│ step two") {
		t.Fatalf("expected expanded reasoning lines, got:\n%s", expandedView)
	}

	// restore() restores saved assistant reasoning from History.
	a.History = []sdk.Message{
		{Role: "user", Text: "why?"},
		{Role: "assistant", Reasoning: "saved thought\nline two", Text: "because"},
	}
	m.expanded = false
	m.restore()
	restored := ansi.Strip(m.View().Content)
	if !strings.Contains(restored, "已思考") || !strings.Contains(restored, "saved thought") || !strings.Contains(restored, "because") {
		t.Fatalf("expected restored reasoning and text, got:\n%s", restored)
	}
}

func TestNewlineGatedMarkdownStreaming(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	m := newModel(a, nil)
	defer m.close()
	m.Update(tea.WindowSizeMsg{Width: 64, Height: 24})

	// Unterminated inline markdown stays literal until newline/finish.
	m.receive(sdk.Event{Kind: sdk.ModelDelta, Delta: sdk.Delta{Text: "**unclosed"}})
	v1 := ansi.Strip(m.View().Content)
	if !strings.Contains(v1, "**unclosed") {
		t.Fatalf("expected literal **unclosed while incomplete, got:\n%s", v1)
	}
	if m.items[m.live].cache == nil || m.items[m.live].cache.committedBytes != 0 {
		t.Fatalf("expected 0 committed bytes before first newline, got %+v", m.items[m.live].cache)
	}

	// Commit heading, list with inline bold/code, blockquote, and rounded fenced code via newlines.
	m.receive(sdk.Event{Kind: sdk.ModelDelta, Delta: sdk.Delta{Text: " heading\n- item **bold** and `code`\n> quote line\n```go\nfmt.Println()\n```\n"}})
	v2 := m.View().Content
	plain2 := ansi.Strip(v2)
	for _, want := range []string{"unclosed heading", "• item bold and code", "▎ quote line", "╭─ go", "│ fmt.Println()", "╰─"} {
		if !strings.Contains(plain2, want) {
			t.Fatalf("missing rendered markdown %q in:\n%s", want, plain2)
		}
	}
	if m.items[m.live].cache.committedBytes == 0 {
		t.Fatal("expected committedBytes to advance after newlines")
	}

	// Verify line widths respect narrow resizing cleanly.
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 20})
	vNarrow := m.View().Content
	for _, line := range strings.Split(vNarrow, "\n") {
		if ansi.StringWidth(line) > 30 {
			t.Fatalf("line exceeded width 30 (%d): %q", ansi.StringWidth(line), line)
		}
	}
}

func TestColoredDiffAndSummary(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	m := newModel(a, nil)
	defer m.close()
	m.Update(tea.WindowSizeMsg{Width: 90, Height: 24})

	diffBody := "version v1\n--- a/foo.go\n+++ b/foo.go\n@@ -1,2 +1,3 @@\n keep\n-old\n+new1\n+new2\n"
	m.receive(sdk.Event{Kind: sdk.ToolRequested, CallID: "e1", Tool: "edit_file", Arguments: `{"path":"foo.go"}`})
	m.receive(sdk.Event{Kind: sdk.ToolResult, CallID: "e1", Tool: "edit_file", Text: diffBody})

	collapsed := ansi.Strip(m.View().Content)
	if !strings.Contains(collapsed, "● Edit(foo.go)") || !strings.Contains(collapsed, "+2 -1") {
		t.Fatalf("expected +/- diff summary in collapsed view, got:\n%s", collapsed)
	}

	// Expand and check diff lines are styled with ANSI escape codes.
	m.Update(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	rawExpanded := m.View().Content
	plainExpanded := ansi.Strip(rawExpanded)
	for _, want := range []string{"--- a/foo.go", "+++ b/foo.go", "@@ -1,2 +1,3 @@", "-old", "+new1", "+new2"} {
		if !strings.Contains(plainExpanded, want) {
			t.Fatalf("expanded diff missing %q:\n%s", want, plainExpanded)
		}
	}
	if rawExpanded == plainExpanded {
		t.Fatal("expected ANSI color styling in expanded diff view")
	}
}

func TestReadOnlyGroupingAndSubagentNesting(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	m := newModel(a, nil)
	defer m.close()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	m.receive(sdk.Event{Kind: sdk.ToolRequested, CallID: "r1", Tool: "read_file", Arguments: `{"path":"a.go"}`})
	m.receive(sdk.Event{Kind: sdk.ToolResult, CallID: "r1", Tool: "read_file", Text: "ok"})
	m.receive(sdk.Event{Kind: sdk.ToolRequested, CallID: "r2", Tool: "search", Arguments: `{"query":"main"}`})
	m.receive(sdk.Event{Kind: sdk.ToolResult, CallID: "r2", Tool: "search", Text: "a.go:1"})
	m.receive(sdk.Event{Kind: sdk.ToolRequested, CallID: "r3", Tool: "list_files", Arguments: `{"path":"go"}`})
	m.receive(sdk.Event{Kind: sdk.ToolResult, CallID: "r3", Tool: "list_files", Text: "main.go"})

	// Failed read-only tool is NOT merged into the group.
	m.receive(sdk.Event{Kind: sdk.ToolRequested, CallID: "r4", Tool: "read_file", Arguments: `{"path":"missing.go"}`})
	m.receive(sdk.Event{Kind: sdk.ToolResult, CallID: "r4", Tool: "read_file", Text: "error: not found"})

	// Subagent child event with ParentCallID renders with tree prefix.
	m.receive(sdk.Event{Kind: sdk.ToolRequested, CallID: "sub1", ParentCallID: "parent-1", Tool: "run_command", Arguments: `{"argv":["go","version"]}`})
	m.receive(sdk.Event{Kind: sdk.ToolResult, CallID: "sub1", ParentCallID: "parent-1", Tool: "run_command", Text: `{"exit":0,"stdout":"go1.25","stderr":""}`})

	collapsed := ansi.Strip(m.View().Content)
	if !strings.Contains(collapsed, "已探索 3 项") {
		t.Fatalf("expected 3 consecutive read-only tools to group, got:\n%s", collapsed)
	}
	if !strings.Contains(collapsed, "● Read(missing.go)") || !strings.Contains(collapsed, "not found") {
		t.Fatalf("expected failed read-only tool outside group, got:\n%s", collapsed)
	}
	if !strings.Contains(collapsed, "└ ● Run(go version)") {
		t.Fatalf("expected indented subagent tree prefix, got:\n%s", collapsed)
	}

	// Ctrl+O expands individual read-only tools.
	m.Update(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	expanded := ansi.Strip(m.View().Content)
	if strings.Contains(expanded, "已探索 3 项") {
		t.Fatalf("expected grouped header to expand on Ctrl+O:\n%s", expanded)
	}
	for _, want := range []string{"Read(a.go)", `Search("main")`, "List(go)"} {
		if !strings.Contains(expanded, want) {
			t.Fatalf("expanded view missing individual tool %q:\n%s", want, expanded)
		}
	}
}

func TestBottomPaneModalsAndApprovalPreemption(t *testing.T) {
	for _, key := range []string{"OPENAI_API_KEY", "OPENAI_RESPONSES_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY", "ANTHROPIC_API_KEY"} {
		t.Setenv(key, "")
	}
	workDir := t.TempDir()
	skillDir := filepath.Join(workDir, ".agents", "skills", "deploy-check")
	if err := os.MkdirAll(skillDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: deploy-check\ndescription: Verify deploy readiness\n---\nCheck env.\n"), 0600); err != nil {
		t.Fatal(err)
	}

	a := sdk.NewAt(workDir)
	m := newModel(a, nil)
	defer m.close()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	// /model opens searchable model picker; typing filters and Enter switches model.
	m.submit("/model", false)
	if m.activeModal() == nil || m.activeModal().kind() != "model" {
		t.Fatalf("expected model picker modal, got %v", m.activeModal())
	}
	m.editor.SetValue("claude")
	v := ansi.Strip(m.View().Content)
	if !strings.Contains(v, "切换模型") || !strings.Contains(v, "claude-sonnet-4") {
		t.Fatalf("expected filtered claude-sonnet-4 in model picker:\n%s", v)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.name != "claude-sonnet-4" || a.Window != sdkmodel.DefaultWindow("claude-sonnet-4") {
		t.Fatalf("expected model switched to claude-sonnet-4, got %q window=%d", m.name, a.Window)
	}
	if m.activeModal() != nil {
		t.Fatal("expected model picker modal to close after Enter")
	}

	// Custom model entry fallback when query doesn't match curated list.
	m.submit("/model", false)
	m.editor.SetValue("custom-vllm-70b")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.name != "custom-vllm-70b" {
		t.Fatalf("expected custom model name custom-vllm-70b, got %q", m.name)
	}

	// /skills opens picker and activates skill; approval preempts picker and restores it after decision.
	m.submit("/skills", false)
	if m.activeModal() == nil || m.activeModal().kind() != "skills" {
		t.Fatalf("expected skills picker modal, got %v", m.activeModal())
	}
	reply := make(chan sdk.ApprovalDecision, 1)
	m.Update(&approval{
		req:   sdk.ApprovalRequest{Tool: "run_command", Source: workDir, Preview: "go test ./..."},
		reply: reply,
	})
	if m.activeModal() == nil || m.activeModal().kind() != "approval" {
		t.Fatalf("expected approval to preempt skills modal, got %v", m.activeModal())
	}
	m.Update(tea.KeyPressMsg{Code: 'n', Text: "n"})
	if dec := <-reply; dec != sdk.Deny {
		t.Fatalf("expected Deny, got %v", dec)
	}
	if m.activeModal() == nil || m.activeModal().kind() != "skills" {
		t.Fatalf("expected underlying skills modal to remain after approval, got %v", m.activeModal())
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !strings.Contains(m.notice, "deploy-check") {
		t.Fatalf("expected deploy-check skill activation notice, got %q", m.notice)
	}
}

func TestStatusSpinnerQueueBarAndPasteProtection(t *testing.T) {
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
			return sdk.Message{Role: "assistant", Text: "done"}, nil
		case <-ctx.Done():
			return sdk.Message{}, ctx.Err()
		}
	}

	m := newModel(a, nil)
	defer m.close()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

	// Bracketed paste with newlines and tabs must insert literally without submitting.
	m.Update(tea.PasteMsg{Content: "first line\nsecond\tpart"})
	if m.busy {
		t.Fatal("PasteMsg must not submit prompt")
	}
	if got := m.editor.Value(); got != "first line\nsecond    part" {
		t.Fatalf("unexpected pasted editor content: %q", got)
	}
	m.editor.Reset()

	// Start run and verify spinner tick, elapsed timer, and queue bar.
	cmd := m.start("work")
	<-started
	m.busySince = time.Now().Add(-3 * time.Second)
	m.receive(sdk.Event{Kind: sdk.ModelDelta, Delta: sdk.Delta{Reasoning: "analyzing"}})
	beforeFrame := m.tickFrame
	m.Update(tickMsg(time.Now()))
	if m.tickFrame == beforeFrame {
		t.Fatal("expected tickMsg to advance spinner frame while busy")
	}
	m.submit("/steer check tests", false)
	m.submit("/follow write summary", false)
	v := ansi.Strip(m.View().Content)
	for _, want := range []string{"思考中", "3s", "↳ 待补充 check tests", "⇥ 待排队 write summary"} {
		if !strings.Contains(v, want) {
			t.Fatalf("expected %q in running view:\n%s", want, v)
		}
	}

	// InputAccepted removes matching entry from queue bar.
	m.receive(sdk.Event{Kind: sdk.InputAccepted, InputKind: "steer", Text: "check tests"})
	vAfterAccept := ansi.Strip(m.View().Content)
	if strings.Contains(vAfterAccept, "↳ 待补充 check tests") || !strings.Contains(vAfterAccept, "⇥ 待排队 write summary") {
		t.Fatalf("expected steer entry removed and follow_up kept:\n%s", vAfterAccept)
	}

	// Paste during active approval must NOT approve or mutate editor.
	m.editor.SetValue("untouched")
	reply := make(chan sdk.ApprovalDecision, 1)
	m.ask = &approval{
		req:   sdk.ApprovalRequest{Tool: "write_file", Preview: "content"},
		reply: reply,
	}
	m.Update(tea.PasteMsg{Content: "y\n"})
	select {
	case dec := <-reply:
		t.Fatalf("PasteMsg unexpectedly resolved approval with %v", dec)
	default:
	}
	if m.ask == nil || m.editor.Value() != "untouched" {
		t.Fatalf("PasteMsg mutated approval or editor: ask=%v editor=%q", m.ask, m.editor.Value())
	}
	m.ask = nil

	close(release)
	for m.busy && cmd != nil {
		_, cmd = m.Update(cmd())
	}
}

func TestInlineModeFlushingAndTranscriptOverlay(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	m := newModelWithOptions(a, nil, Options{Inline: true})
	defer m.close()
	m.Update(tea.WindowSizeMsg{Width: 90, Height: 24})

	v := m.View()
	if v.AltScreen {
		t.Fatal("expected AltScreen=false in inline mode")
	}
	if v.MouseMode != tea.MouseModeNone {
		t.Fatalf("expected MouseModeNone in inline mode for native selection/scroll, got %v", v.MouseMode)
	}

	// Consecutive read-only tools are held together while busy, then flushed once as a group when complete or interrupted by another event.
	m.busy = true
	m.add("你", "inspect")
	flushed1 := m.takeInlineFlushLines(86)
	if !strings.Contains(ansi.Strip(strings.Join(flushed1, "\n")), "inspect") {
		t.Fatalf("expected user prompt flushed, got %v", flushed1)
	}
	if again := m.takeInlineFlushLines(86); len(again) != 0 {
		t.Fatalf("expected no duplicate flush, got %v", again)
	}

	m.receive(sdk.Event{Kind: sdk.ToolRequested, CallID: "r1", Tool: "read_file", Arguments: `{"path":"a.go"}`})
	m.receive(sdk.Event{Kind: sdk.ToolResult, CallID: "r1", Tool: "read_file", Text: "ok"})
	m.receive(sdk.Event{Kind: sdk.ToolRequested, CallID: "r2", Tool: "search", Arguments: `{"query":"x"}`})
	m.receive(sdk.Event{Kind: sdk.ToolResult, CallID: "r2", Tool: "search", Text: "a.go:1"})
	if held := m.takeInlineFlushLines(86); len(held) != 0 {
		t.Fatalf("expected trailing read-only group to be held while busy, got %v", held)
	}

	m.finish(finished{result: sdk.Result{Text: "all inspected"}})
	flushed2 := ansi.Strip(strings.Join(m.takeInlineFlushLines(86), "\n"))
	if !strings.Contains(flushed2, "已探索 2 项") || !strings.Contains(flushed2, "all inspected") {
		t.Fatalf("expected grouped tools and reply flushed on finish, got:\n%s", flushed2)
	}
	if m.flushedCount != len(m.items) {
		t.Fatalf("flushedCount=%d want %d", m.flushedCount, len(m.items))
	}

	// Ctrl+T opens full-screen TranscriptOverlay showing all flushed items.
	m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	ov := m.View()
	if !ov.AltScreen || ov.MouseMode != tea.MouseModeCellMotion {
		t.Fatalf("expected AltScreen=true and MouseModeCellMotion in TranscriptOverlay, got alt=%v mouse=%v", ov.AltScreen, ov.MouseMode)
	}
	ovPlain := ansi.Strip(ov.Content)
	if !strings.Contains(ovPlain, "完整记录") || !strings.Contains(ovPlain, "inspect") || !strings.Contains(ovPlain, "all inspected") {
		t.Fatalf("TranscriptOverlay missing full history:\n%s", ovPlain)
	}

	// Esc exits TranscriptOverlay back to inline mode without re-flushing.
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.View().AltScreen {
		t.Fatal("expected Esc to exit TranscriptOverlay back to inline mode")
	}
	if again := m.takeInlineFlushLines(86); len(again) != 0 {
		t.Fatalf("expected no duplicate flush after overlay exit, got %v", again)
	}

	// /fullscreen and /inline switch cleanly, deferring AltScreen->Inline flush via flushInlineMsg.
	m.submit("/fullscreen", false)
	if !m.View().AltScreen {
		t.Fatal("expected /fullscreen to enable AltScreen")
	}
	switchCmd := m.submit("/inline", false)
	if m.View().AltScreen || !m.pendingInlineFlush || switchCmd == nil {
		t.Fatalf("expected /inline to disable AltScreen and defer flush, alt=%v pending=%v cmd=%v", m.View().AltScreen, m.pendingInlineFlush, switchCmd != nil)
	}
	m.add("会话", "after switch")
	_, flushCmd := m.Update(flushInlineMsg{})
	if m.pendingInlineFlush || flushCmd == nil {
		t.Fatalf("expected flushInlineMsg to clear pendingInlineFlush and emit tea.Println cmd")
	}
}

func TestModernCardLayoutBoundsAndModes(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	m := newModelWithOptions(a, nil, Options{Model: "deepseek-v4-flash"})
	defer m.close()

	// Fullscreen idle welcome card in Build mode.
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	fsBuild := ansi.Strip(m.View().Content)
	for _, want := range []string{"╭", "╰", ">_ e-agent", "deepseek-v4-flash", "build", "/model"} {
		if !strings.Contains(fsBuild, want) {
			t.Fatalf("fullscreen welcome card missing %q:\n%s", want, fsBuild)
		}
	}

	// Switch to Plan mode and check amber plan badge.
	m.SetPlanMode(true)
	fsPlan := ansi.Strip(m.View().Content)
	if !strings.Contains(fsPlan, "[Plan 只读]") {
		t.Fatalf("expected [Plan 只读] in Plan mode welcome card:\n%s", fsPlan)
	}
	m.SetPlanMode(false)

	// Verify strict width and height bounds across desktop and narrow terminals.
	for _, size := range [][2]int{{120, 32}, {80, 24}, {44, 16}, {24, 9}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		v := m.View().Content
		lines := strings.Split(v, "\n")
		if len(lines) != size[1] {
			t.Fatalf("fullscreen size %v got %d lines, want %d:\n%s", size, len(lines), size[1], ansi.Strip(v))
		}
		for _, line := range lines {
			if w := ansi.StringWidth(line); w > size[0] {
				t.Fatalf("fullscreen size %v line width %d > %d: %q", size, w, size[0], ansi.Strip(line))
			}
		}
	}

	// Verify boxed /model picker bounds across sizes.
	m.submit("/model", false)
	for _, size := range [][2]int{{100, 28}, {44, 16}, {24, 9}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		v := m.View().Content
		lines := strings.Split(v, "\n")
		if len(lines) != size[1] {
			t.Fatalf("picker size %v got %d lines, want %d", size, len(lines), size[1])
		}
		for _, line := range lines {
			if w := ansi.StringWidth(line); w > size[0] {
				t.Fatalf("picker size %v line width %d > %d: %q", size, w, size[0], ansi.Strip(line))
			}
		}
	}
	m.pane.clear()

	// Verify inline idle welcome card renders compact rounded box with AltScreen=false.
	mi := newModelWithOptions(a, nil, Options{Inline: true, Model: "deepseek-v4-flash"})
	defer mi.close()
	for _, size := range [][2]int{{100, 24}, {44, 16}} {
		mi.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		ov := mi.View()
		if ov.AltScreen {
			t.Fatal("expected AltScreen=false for inline welcome card")
		}
		plain := ansi.Strip(ov.Content)
		if !strings.Contains(plain, "╭") || !strings.Contains(plain, "╰") || !strings.Contains(plain, "e-agent") {
			t.Fatalf("inline welcome card missing box or brand at %v:\n%s", size, plain)
		}
		for _, line := range strings.Split(ov.Content, "\n") {
			if w := ansi.StringWidth(line); w > size[0] {
				t.Fatalf("inline size %v line width %d > %d: %q", size, w, size[0], ansi.Strip(line))
			}
		}
	}
}

func TestComposerRealCursorPosition(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	for _, inline := range []bool{false, true} {
		m := newModelWithOptions(a, nil, Options{Inline: inline, Model: "deepseek-v4-flash"})
		defer m.close()
		m.Init()
		m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

		vEmpty := m.View()
		if vEmpty.Cursor == nil {
			t.Fatalf("inline=%v: expected non-nil real cursor when focused", inline)
		}
		if vEmpty.Cursor.X != 6 {
			t.Fatalf("inline=%v: empty cursor X=%d, want 6 (2 margin + 2 '│ ' + 2 '› ')", inline, vEmpty.Cursor.X)
		}

		m.editor.SetValue("你好")
		m.editor.CursorEnd()
		m.resize(100, 24)
		vCJK := m.View()
		if vCJK.Cursor == nil {
			t.Fatalf("inline=%v: expected non-nil cursor after CJK input", inline)
		}
		if vCJK.Cursor.X != 10 {
			t.Fatalf("inline=%v: CJK cursor X=%d, want 10 (6 + 4 cols for '你好')", inline, vCJK.Cursor.X)
		}

		m.ask = &approval{
			req:   sdk.ApprovalRequest{Tool: "run_command", Preview: "go test ./..."},
			reply: make(chan sdk.ApprovalDecision, 1),
		}
		if vAsk := m.View(); vAsk.Cursor != nil {
			t.Fatalf("inline=%v: expected nil cursor during approval modal, got %+v", inline, vAsk.Cursor)
		}
	}
}
