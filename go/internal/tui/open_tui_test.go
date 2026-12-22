package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/AraceaeDai/e-agent/go/internal/review"
	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/charmbracelet/x/ansi"
)

func isolateConfigDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("AppData", dir)
	return dir
}

func TestOpenTUIHeaderResponsiveAndToggle(t *testing.T) {
	isolateConfigDir(t)
	a := sdk.NewAt(t.TempDir())
	m := newModelWithOptions(a, nil, Options{Model: "deepseek-v4", Version: "0.9.1", Reasoning: "high"})
	defer m.close()

	// Wide screen renders dual-column header with logo, version, model, effort, and commands.
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	wide := ansi.Strip(m.View().Content)
	for _, want := range []string{">_ e-agent v0.9.1", "███████", "Let's build something great", "deepseek-v4 · build · high", "Welcome", "Commands", "/ui", "/model"} {
		if !strings.Contains(wide, want) {
			t.Fatalf("wide header missing %q:\n%s", want, wide)
		}
	}

	// Medium width collapses to single column without right Welcome pane.
	m.Update(tea.WindowSizeMsg{Width: 46, Height: 24})
	med := ansi.Strip(m.View().Content)
	if !strings.Contains(med, "Let's build something great") || strings.Contains(med, "Welcome") {
		t.Fatalf("expected single-column header at width 46:\n%s", med)
	}

	// Very narrow width falls back to compact two-line header.
	m.Update(tea.WindowSizeMsg{Width: 28, Height: 16})
	narrow := ansi.Strip(m.View().Content)
	if !strings.Contains(narrow, "e-agent v0.9.1") || strings.Contains(narrow, "███████") {
		t.Fatalf("expected compact fallback header at width 28:\n%s", narrow)
	}

	// Disabling Header hides the logo box.
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	m.uiCfg.Header = false
	hidden := ansi.Strip(m.View().Content)
	if strings.Contains(hidden, "███████") || strings.Contains(hidden, "Let's build something great") {
		t.Fatalf("expected header hidden when uiCfg.Header=false:\n%s", hidden)
	}
}

func TestOpenTUIFramedEditorCursorStylesAndEmbeddedFooter(t *testing.T) {
	isolateConfigDir(t)
	a := sdk.NewAt(t.TempDir())
	for _, inline := range []bool{false, true} {
		m := newModelWithOptions(a, nil, Options{Inline: inline, Model: "gpt-5"})
		defer m.close()
		m.Init()
		m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

		// Verify cursor shapes for bar/block/underline.
		cases := []struct {
			style CursorStyle
			shape tea.CursorShape
		}{
			{CursorStyleBar, tea.CursorBar},
			{CursorStyleBlock, tea.CursorBlock},
			{CursorStyleUnderline, tea.CursorUnderline},
		}
		for _, tc := range cases {
			m.uiCfg.CursorStyle = tc.style
			m.applyEditorCursorStyle()
			v := m.View()
			if v.Cursor == nil || v.Cursor.Shape != tc.shape {
				t.Fatalf("inline=%v style=%s: cursor=%+v want shape=%v", inline, tc.style, v.Cursor, tc.shape)
			}
			if v.Cursor.X != 6 {
				t.Fatalf("inline=%v style=%s: cursor X=%d want 6", inline, tc.style, v.Cursor.X)
			}
		}

		// Enable embedded footer in editor border and ensure 2 fewer footer rows and intact bounds.
		normalLines, _ := m.buildFooter(96, inline)
		m.uiCfg.InlineFooter = true
		m.gitState = gitStatus{Branch: "feat/ui", Modified: 2}
		embedLines, edIdx := m.buildFooter(96, inline)
		if len(embedLines) >= len(normalLines) {
			t.Fatalf("inline=%v: expected embedded footer (%d rows) shorter than separate footer (%d rows)", inline, len(embedLines), len(normalLines))
		}
		if edIdx != 1 {
			t.Fatalf("inline=%v: embedded editorIdx=%d want 1", inline, edIdx)
		}
		joined := ansi.Strip(strings.Join(embedLines, "\n"))
		for _, want := range []string{"feat/ui", "!2", "gpt-5"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("inline=%v: embedded footer missing %q:\n%s", inline, want, joined)
			}
		}

		// Narrow width falls back to separate footer even with InlineFooter=true.
		narrowLines, _ := m.buildFooter(36, inline)
		if len(narrowLines) < 5 {
			t.Fatalf("inline=%v: expected separate footer fallback at width 36, got %d lines", inline, len(narrowLines))
		}
	}
}

func TestOpenTUIStarshipFooterAndCJKConvergence(t *testing.T) {
	isolateConfigDir(t)
	// Ensure fitSegmentsByPriority terminates cleanly on wide CJK strings and drops lowest priority first.
	segs := []prioritizedSegment{
		{
			text:        "📁 ~/中文长路径/第一层目录/第二层目录/第三层目录/项目名",
			compactText: "📁 项目名",
			priority:    4,
			truncate: func(cur string, maxW int, ellipsis string) string {
				return cur // intentionally non-shrinking to test safety valve
			},
		},
		{text: "🌿 feat/很长的中文分支名称", priority: 1},
		{text: "go 1.25.0", priority: 0},
	}
	fitted := fitSegmentsByPriority(segs, 26, "…", 2)
	if len(fitted) != 3 {
		t.Fatalf("unexpected fitted len %d", len(fitted))
	}
	if fitted[2] != "" {
		t.Fatalf("expected lowest priority runtime segment dropped first, got %q", fitted[2])
	}

	// Verify context bar colors & ASCII fallback.
	fullLow, _ := renderContextBarSegment(10000, 100000, 80, resolveGlyphs(IconModeUnicode), IconModeUnicode, true)
	fullHigh, _ := renderContextBarSegment(95000, 100000, 80, resolveGlyphs(IconModeUnicode), IconModeUnicode, true)
	if !strings.Contains(ansi.Strip(fullLow), "10.0% · 10k/100k") || !strings.Contains(ansi.Strip(fullLow), "█") {
		t.Fatalf("unexpected unicode context bar: %q", ansi.Strip(fullLow))
	}
	if fullLow == fullHigh {
		t.Fatal("expected distinct stress styling between 10% and 95% context bars")
	}
	fullASCII, _ := renderContextBarSegment(50000, 100000, 80, resolveGlyphs(IconModeASCII), IconModeASCII, true)
	if !strings.Contains(ansi.Strip(fullASCII), "[######------]") {
		t.Fatalf("unexpected ascii context bar: %q", ansi.Strip(fullASCII))
	}
}

func TestOpenTUIGitPorcelainAndRuntimeSecurity(t *testing.T) {
	raw := strings.Join([]string{
		"## feat/open-tui...origin/feat/open-tui [ahead 2, behind 1]",
		" M a.go",
		"M  b.go",
		"MM c.go",
		"?? d.go",
		"R  old.go -> new.go",
		" D del.go",
		"UU conflict.go",
	}, "\n")
	st := parseGitPorcelain(raw, true)
	if st.Branch != "feat/open-tui" || st.Ahead != 2 || st.Behind != 1 {
		t.Fatalf("unexpected branch/tracking: %+v", st)
	}
	if st.Modified != 2 || st.Staged != 2 || st.Untracked != 1 || st.Renamed != 1 || st.Deleted != 1 || st.Conflicted != 1 {
		t.Fatalf("unexpected status counts: %+v", st)
	}

	det := parseGitPorcelain("## HEAD (no branch)\n M x.go\n", true)
	if !det.Detached || det.Branch != "" || det.Modified != 1 {
		t.Fatalf("unexpected detached status: %+v", det)
	}

	// Go runtime detection falls back to go.mod version.
	goDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(goDir, "go.mod"), []byte("module example.com/demo\n\ngo 1.25.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rt := detectRuntime(context.Background(), goDir, false); rt == nil || rt.Name != "go" || rt.Version == "" {
		t.Fatalf("expected detected go runtime, got %+v", rt)
	}

	// Node runtime detection identifies package.json.
	nodeDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(nodeDir, "package.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rt := detectRuntime(context.Background(), nodeDir, false); rt == nil || rt.Name != "nodejs" {
		t.Fatalf("expected detected nodejs runtime, got %+v", rt)
	}

	// Python .venv/pyvenv.cfg MUST NOT be read when project is untrusted.
	pyDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(pyDir, "pyproject.toml"), []byte("[project]\nname='x'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	venvDir := filepath.Join(pyDir, ".venv")
	if err := os.MkdirAll(venvDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(venvDir, "pyvenv.cfg"), []byte("version = 3.12.7\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rt := detectRuntime(context.Background(), pyDir, false); rt == nil || rt.Name != "python" || rt.Version != "" {
		t.Fatalf("untrusted python project must not leak version, got %+v", rt)
	}
	if rt := detectRuntime(context.Background(), pyDir, true); rt == nil || rt.Name != "python" || rt.Version != "3.12.7" {
		t.Fatalf("trusted python project should read .venv/pyvenv.cfg, got %+v", rt)
	}

	// Symlink pyvenv.cfg must be rejected even when trusted.
	realCfg := filepath.Join(t.TempDir(), "pyvenv.cfg")
	if err := os.WriteFile(realCfg, []byte("version = 3.13.1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	symDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(symDir, ".venv"), 0o755)
	symCfg := filepath.Join(symDir, ".venv", "pyvenv.cfg")
	if err := os.Symlink(realCfg, symCfg); err == nil {
		if v := readPyvenvVersion(symCfg); v != "" {
			t.Fatalf("expected symlink pyvenv.cfg rejected, got %q", v)
		}
	}
}

func TestOpenTUICompactClassicToolsAndThinkingPeek(t *testing.T) {
	isolateConfigDir(t)
	a := sdk.NewAt(t.TempDir())
	m := newModel(a, nil)
	defer m.close()
	m.Update(tea.WindowSizeMsg{Width: 96, Height: 30})

	// Test Thinking Peek 0 / 1 / 2 lines.
	m.receive(sdk.Event{Kind: sdk.ModelDelta, Delta: sdk.Delta{Reasoning: "first thought\nsecond thought\nthird thought"}})
	m.uiCfg.ThinkingPeekLines = 0
	v0 := ansi.Strip(m.View().Content)
	if !strings.Contains(v0, "思考中") || strings.Contains(v0, "third thought") {
		t.Fatalf("peek=0 should hide reasoning tail:\n%s", v0)
	}
	m.uiCfg.ThinkingPeekLines = 1
	v1 := ansi.Strip(m.View().Content)
	if !strings.Contains(v1, "third thought") || strings.Contains(v1, "second thought") {
		t.Fatalf("peek=1 should show only latest line:\n%s", v1)
	}
	m.uiCfg.ThinkingPeekLines = 2
	v2 := ansi.Strip(m.View().Content)
	if !strings.Contains(v2, "second thought") || !strings.Contains(v2, "third thought") {
		t.Fatalf("peek=2 should show last two lines:\n%s", v2)
	}

	// Test compact vs classic tool views.
	m.receive(sdk.Event{Kind: sdk.ToolRequested, CallID: "r1", Tool: "read_file", Arguments: `{"path":"main.go"}`})
	m.receive(sdk.Event{Kind: sdk.ToolResult, CallID: "r1", Tool: "read_file", Text: "line1\nline2\nline3"})
	m.receive(sdk.Event{Kind: sdk.ToolRequested, CallID: "s1", Tool: "search", Arguments: `{"query":"hello"}`})
	m.receive(sdk.Event{Kind: sdk.ToolResult, CallID: "s1", Tool: "search", Text: "a:1\nb:2"})
	m.receive(sdk.Event{Kind: sdk.ToolRequested, CallID: "l1", Tool: "list_files", Arguments: `{"path":"go"}`})
	m.receive(sdk.Event{Kind: sdk.ToolResult, CallID: "l1", Tool: "list_files", Text: "a.go\nb.go"})
	m.receive(sdk.Event{Kind: sdk.ToolRequested, CallID: "g1", Tool: "mcp_custom", Arguments: `{"query":"x"}`})
	m.receive(sdk.Event{Kind: sdk.ToolResult, CallID: "g1", Tool: "mcp_custom", Text: "custom result"})

	m.expanded = true
	compact := ansi.Strip(strings.Join(renderTranscriptSlice(m.items, 90, m.currentRenderOptions()), "\n"))
	if !strings.Contains(compact, "● Read(main.go)") || !strings.Contains(compact, "● Search(\"hello\")") || !strings.Contains(compact, "● List(go)") || !strings.Contains(compact, "● mcp_custom(x)") {
		t.Fatalf("compact expanded view unexpected:\n%s", compact)
	}
	m.expanded = false
	m.items[1].duration = 120 * time.Millisecond
	singleRead := ansi.Strip(strings.Join(renderTranscriptSlice(m.items[1:2], 90, m.currentRenderOptions()), "\n"))
	if !strings.Contains(singleRead, "3 lines · 120ms") {
		t.Fatalf("expected line count and duration in compact Read summary:\n%s", singleRead)
	}
	groupedCollapsed := ansi.Strip(strings.Join(renderTranscriptSlice(m.items, 90, m.currentRenderOptions()), "\n"))
	if !strings.Contains(groupedCollapsed, "已探索 3 项") || !strings.Contains(groupedCollapsed, "● mcp_custom(x)") {
		t.Fatalf("expected grouped read-only tools and compact generic tool:\n%s", groupedCollapsed)
	}

	m.uiCfg.ToolView = ToolViewClassic
	classicSingle := ansi.Strip(strings.Join(renderTranscriptSlice(m.items[1:2], 90, m.currentRenderOptions()), "\n"))
	classicGeneric := ansi.Strip(strings.Join(renderTranscriptSlice(m.items[4:5], 90, m.currentRenderOptions()), "\n"))
	if !strings.Contains(classicSingle, "read_file main.go") || !strings.Contains(classicGeneric, "mcp_custom x") {
		t.Fatalf("expected classic tool view labels:\n%s\n%s", classicSingle, classicGeneric)
	}

	// Narrow markdown code block (<12 cols) falls back gracefully without box corners.
	var st mdState
	narrowOpen := ansi.Strip(strings.Join(renderMarkdownLine("```go", 10, &st), "\n"))
	if strings.Contains(narrowOpen, "╭") || !strings.Contains(narrowOpen, "─ go") {
		t.Fatalf("expected narrow code fence fallback, got %q", narrowOpen)
	}
}

func TestOpenTUITelemetryTrackingAndFormatting(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	tr := telemetryTracker{now: func() time.Time { return now }}
	tr.StartRun(now)

	// First token after 1s.
	now = now.Add(1 * time.Second)
	tr.OnDelta(sdk.Delta{Text: strings.Repeat("a", 40)})

	// Stall of 4s (>= 3s threshold).
	now = now.Add(4 * time.Second)
	tr.OnDelta(sdk.Delta{Text: strings.Repeat("b", 40)})

	// Live TPS should be measurable right after the second delta.
	if lt, ok := tr.LiveTPS(); !ok || lt.TPS <= 0 {
		t.Fatalf("expected positive live TPS, got (%+v, %v)", lt, ok)
	}

	// Tool runs for 10s — excluded from generation time.
	tr.OnToolStart()
	now = now.Add(10 * time.Second)
	tr.OnToolEnd()

	// Final generation segment of 5s.
	now = now.Add(5 * time.Second)
	tr.OnUsage(sdk.Usage{InputTokens: 1000, CachedTokens: 800, OutputTokens: 200, TotalTokens: 1200})

	summary, ok := tr.FinishRun()
	if !ok {
		t.Fatal("expected telemetry summary")
	}
	if summary.TTFT != time.Second {
		t.Fatalf("TTFT=%v want 1s", summary.TTFT)
	}
	if summary.Generation != 10*time.Second {
		t.Fatalf("Generation=%v want 10s (excluding 10s tool time)", summary.Generation)
	}
	if summary.TotalDuration != 20*time.Second {
		t.Fatalf("TotalDuration=%v want 20s", summary.TotalDuration)
	}
	if summary.TPS != 20.0 {
		t.Fatalf("TPS=%.1f want 20.0", summary.TPS)
	}
	if summary.StallCount != 1 || summary.StallDuration != 4*time.Second {
		t.Fatalf("unexpected stalls: count=%d dur=%v", summary.StallCount, summary.StallDuration)
	}

	formatted := ansi.Strip(formatTurnTelemetry(summary, defaultUIConfig().Telemetry, resolveGlyphs(IconModeUnicode)))
	for _, want := range []string{"TPS 20.0 tok/s", "TTFT 1.0s", "20s", "1.0k (U 200 + R 800)", "200", "stall 1x / 4.0s"} {
		if !strings.Contains(formatted, want) {
			t.Fatalf("telemetry missing %q in %q", want, formatted)
		}
	}

	// Toggle off TTFT and Stalls.
	cfg := defaultUIConfig().Telemetry
	cfg.TTFT = false
	cfg.Stalls = false
	partial := ansi.Strip(formatTurnTelemetry(summary, cfg, resolveGlyphs(IconModeUnicode)))
	if strings.Contains(partial, "TTFT") || strings.Contains(partial, "stall") || !strings.Contains(partial, "TPS 20.0 tok/s") {
		t.Fatalf("unexpected filtered telemetry: %q", partial)
	}
}

func TestOpenTUISettingsModalPersistenceAndApprovalPreemption(t *testing.T) {
	cfgRoot := isolateConfigDir(t)
	a := sdk.NewAt(t.TempDir())
	project, err := review.Load(a.Root)
	if err != nil {
		t.Fatal(err)
	}
	m := newModelWithOptions(a, nil, Options{Project: project, Model: "gpt-5"})
	defer m.close()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})

	// /open-tui opens settings modal.
	m.submit("/open-tui", false)
	if m.activeModal() == nil || m.activeModal().kind() != "settings" {
		t.Fatalf("expected settings modal, got %v", m.activeModal())
	}

	// Toggle Header off on tabGeneral and verify persistence.
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.uiCfg.Header {
		t.Fatal("expected Enter on first item to toggle Header off")
	}
	cfgPath := filepath.Join(cfgRoot, "eagent", "open-tui.json")
	if _, err := os.Stat(cfgPath); err != nil {
		t.Fatalf("expected open-tui.json persisted at %s: %v", cfgPath, err)
	}

	// Reload into fresh model and verify persisted Header=false.
	reloaded, warn := loadUIConfig()
	if warn != "" || reloaded.Header {
		t.Fatalf("reloaded cfg=%+v warn=%q, want Header=false", reloaded, warn)
	}

	// Switch tabs with Tab and Arrow keys.
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if !strings.Contains(ansi.Strip(m.View().Content), "图标模式") {
		t.Fatalf("expected Appearance tab contents:\n%s", ansi.Strip(m.View().Content))
	}

	// Approval preempts settings modal and restores it after decision.
	reply := make(chan sdk.ApprovalDecision, 1)
	m.Update(&approval{
		req:   sdk.ApprovalRequest{Tool: "run_command", Preview: "go test ./..."},
		reply: reply,
	})
	if m.activeModal() == nil || m.activeModal().kind() != "approval" {
		t.Fatalf("expected approval preemption, got %v", m.activeModal())
	}
	m.Update(tea.KeyPressMsg{Code: 'n', Text: "n"})
	<-reply
	if m.activeModal() == nil || m.activeModal().kind() != "settings" {
		t.Fatalf("expected settings modal restored after approval, got %v", m.activeModal())
	}

	// q closes settings modal.
	m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if m.activeModal() != nil {
		t.Fatal("expected q to close settings modal")
	}

	// Corrupted JSON gracefully falls back to defaults with warning.
	if err := os.WriteFile(cfgPath, []byte("{broken json"), 0o600); err != nil {
		t.Fatal(err)
	}
	fallback, warn := loadUIConfig()
	if warn == "" || !fallback.Header || fallback.IconMode != IconModeUnicode {
		t.Fatalf("expected fallback defaults with warning on corrupt JSON, got cfg=%+v warn=%q", fallback, warn)
	}
}

func TestOpenTUIMatrixResizeBounds(t *testing.T) {
	isolateConfigDir(t)
	a := sdk.NewAt(t.TempDir())
	m := newModelWithOptions(a, nil, Options{Model: "deepseek-reasoner", Reasoning: "high", Version: "1.2.3"})
	defer m.close()
	m.gitState = gitStatus{Branch: "feat/very-long-branch-name-for-bounds", Modified: 3, Staged: 1, Ahead: 2}
	m.runtimeInfo = &runtimeInfo{Name: "go", Version: "1.25.0"}
	m.receive(sdk.Event{Kind: sdk.BudgetEstimated, Estimate: 42000, Window: 128000})
	m.receive(sdk.Event{Kind: sdk.UsageReported, Usage: sdk.Usage{InputTokens: 20000, CachedTokens: 15000, OutputTokens: 1200, TotalTokens: 21200, ReasoningTokens: 400}})
	m.add("你", "检查一下中文宽字符换行和圆角代码块")
	m.add("e-agent", "```go\nfmt.Println(\"你好世界\")\n```")

	sizes := [][2]int{{120, 32}, {100, 24}, {80, 24}, {60, 20}, {44, 16}, {24, 9}, {20, 6}}
	for _, inlineFooter := range []bool{false, true} {
		m.uiCfg.InlineFooter = inlineFooter
		for _, sz := range sizes {
			m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			v := m.View().Content
			lines := strings.Split(v, "\n")
			if len(lines) != sz[1] {
				t.Fatalf("embed=%v size=%v line count=%d want %d:\n%s", inlineFooter, sz, len(lines), sz[1], ansi.Strip(v))
			}
			for _, line := range lines {
				if lw := ansi.StringWidth(line); lw > sz[0] {
					t.Fatalf("embed=%v size=%v line width %d > %d: %q", inlineFooter, sz, lw, sz[0], ansi.Strip(line))
				}
			}
		}
	}
}
