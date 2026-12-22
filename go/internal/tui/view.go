package tui

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		if unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) {
			return '\uFFFD'
		}
		return r
	}, strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\t", "    "))
}

func single(s string) string { return strings.ReplaceAll(clean(s), "\n", " ") }

func pair(a, b string, w int) string {
	n := w - ansi.StringWidth(a) - ansi.StringWidth(b)
	if n < 2 {
		return ansi.Truncate(a, w, "…")
	}
	return a + strings.Repeat(" ", n) + b
}

func wrap(s string, w int) []string { return strings.Split(ansi.Hardwrap(s, max(1, w), true), "\n") }

func formatElapsed(d time.Duration) string {
	if d < time.Second {
		return ""
	}
	secs := int(d.Seconds())
	if secs < 60 {
		return fmt.Sprintf("%ds", secs)
	}
	return fmt.Sprintf("%dm%ds", secs/60, secs%60)
}

func (m *model) renderStatusIndicator() string {
	frame := spinnerFrames[m.tickFrame%len(spinnerFrames)]
	stage := single(m.statusStage)
	if stage == "" {
		stage = "执行中"
	}
	text := accent.Render(frame) + " " + primary.Render(stage)
	if !m.busySince.IsZero() {
		if elapsed := formatElapsed(time.Since(m.busySince)); elapsed != "" {
			text += muted.Render(" · " + elapsed)
		}
	}
	return text
}

func (m *model) renderQueueBar(w int) []string {
	if len(m.pendingQueue) == 0 {
		return nil
	}
	limit := min(3, len(m.pendingQueue))
	lines := make([]string, 0, limit+1)
	for i := 0; i < limit; i++ {
		q := m.pendingQueue[i]
		badge := cyan.Render("↳ 待补充 ")
		if q.kind == "follow_up" {
			badge = gold.Render("⇥ 待排队 ")
		}
		avail := max(1, w-ansi.StringWidth(badge))
		lines = append(lines, badge+muted.Render(ansi.Truncate(single(q.text), avail, "…")))
	}
	if len(m.pendingQueue) > limit {
		lines = append(lines, dim.Render(fmt.Sprintf("  … 另有 %d 条排队输入", len(m.pendingQueue)-limit)))
	}
	return lines
}

// Reflow only changed messages while streaming or editing the next prompt.
func (m *model) transcript(w int) []string {
	itemsLines := renderTranscriptSlice(m.items, w, m.currentRenderOptions())
	if m.uiCfg.Header && m.height >= 14 {
		hdr := m.renderHeaderBox(w, m.height, false)
		out := make([]string, 0, len(hdr)+1+len(itemsLines))
		out = append(out, hdr...)
		out = append(out, "")
		out = append(out, itemsLines...)
		return out
	}
	return itemsLines
}

// Keep short conversations anchored at the top when opening a bottom panel.
func (m *model) withPanel(w, h int, panel []string, boxed bool) []string {
	sepLines := 1
	if boxed {
		sepLines = 0
	}
	room := h - len(panel) - sepLines
	if room < 0 {
		return panel[:h]
	}
	history := renderTranscriptSlice(m.items, w, m.currentRenderOptions())
	lines := append([]string{}, history[max(0, len(history)-room):]...)
	lines = append(lines, make([]string, room-len(lines))...)
	if !boxed {
		lines = append(lines, borderIdle.Render(strings.Repeat("─", w)))
	}
	return append(lines, panel...)
}

func (m *model) renderPopupOptions(opts []choice, maxH, w int) ([]string, bool) {
	title := "选择命令"
	if m.sessions != nil {
		title = "切换会话 · 输入关键词筛选"
	} else if m.isAtMenu() {
		title = "引用文件 · Tab/Enter 插入"
	}
	boxed := w >= 28 && maxH >= 4
	if boxed {
		innerW := w - 4
		maxRows := min(max(1, maxH-2), 8)
		rows := renderAlignedChoices(opts, m.selected, innerW, maxRows)
		count := dim.Render(fmt.Sprintf("%d 项", len(opts)))
		return renderBox(strong.Render(title), count, rows, w, borderFocus), true
	}
	lines := []string{strong.Render(title)}
	limit := min(max(1, maxH-1), 8)
	lines = append(lines, renderAlignedChoices(opts, m.selected, w, limit)...)
	return lines, false
}

func overlayJumpPill(body []string, w int) []string {
	if len(body) == 0 || w < 28 {
		return body
	}
	pill := lipgloss.NewStyle().Foreground(lipgloss.Color("#CDD6F4")).Background(lipgloss.Color(selBgHex)).Render(" ↓ 回到最新 · Esc ")
	pw := ansi.StringWidth(pill)
	if pw >= w-2 {
		return body
	}
	last := body[len(body)-1]
	maxLeft := w - pw - 1
	trimmed := ansi.Truncate(last, maxLeft, "…")
	gap := max(1, w-ansi.StringWidth(trimmed)-pw)
	body[len(body)-1] = trimmed + strings.Repeat(" ", gap) + pill
	return body
}

func (m *model) body(w, h int) []string {
	if modal := m.activeModal(); modal != nil {
		panel := modal.renderBody(m, w, h)
		if h < 3 && m.ask != nil {
			return panel
		}
		boxed := len(panel) > 0 && strings.HasPrefix(ansi.Strip(panel[0]), "╭")
		return m.withPanel(w, h, panel, boxed)
	}
	opts := m.options()
	if len(opts) > 0 || m.sessions != nil {
		panel, boxed := m.renderPopupOptions(opts, h, w)
		return m.withPanel(w, h, panel, boxed)
	}
	if len(m.items) == 0 {
		if m.uiCfg.Header {
			return m.renderHeaderBox(w, h, false)
		}
		return []string{dim.Render(ansi.Truncate("输入任务开始 · / 命令 · @ 文件 · /ui 设置 · /help 快捷键", w, "…"))}
	}
	lines := m.transcript(w)
	m.offset = min(m.offset, max(0, len(lines)-h))
	end := len(lines) - m.offset
	slice := append([]string{}, lines[max(0, end-h):end]...)
	if m.offset > 0 {
		slice = overlayJumpPill(slice, w)
	}
	return slice
}

func (m *model) footerHint(inlineMode bool) string {
	if modal := m.activeModal(); modal != nil {
		return modal.hint()
	}
	if m.isAtMenu() {
		return "↑↓ 选择 · Tab/Enter 插入 · Esc 关闭"
	}
	if len(m.options()) > 0 || m.sessions != nil {
		return "↑↓ 选择 · Enter 确认 · Esc 返回"
	}
	if m.busy {
		if inlineMode {
			return "Enter 补充 · Tab 排队 · Esc 取消 · Ctrl+T 记录"
		}
		return "Enter 补充 · Tab 排队 · Esc 取消"
	}
	if inlineMode {
		return "/ 命令 · @ 文件 · /ui 设置 · Ctrl+T 记录"
	}
	return "/ 命令 · @ 文件 · /ui 设置 · Shift+Tab 模式"
}

func (m *model) topBorderStatus() string {
	if m.ask != nil {
		return ""
	}
	switch {
	case m.cancelling:
		return gold.Render("正在取消")
	case m.busy:
		return m.renderStatusIndicator()
	case m.offset > 0:
		return gold.Render("↑ 回看中 · Esc 返回")
	default:
		return ""
	}
}

func (m *model) editorBorderStyle() lipgloss.Style {
	switch {
	case m.planMode:
		return borderPlan
	case m.busy:
		return cyan
	default:
		return accent
	}
}

func (m *model) renderFramedEditor(w int, rawEditor []string, embed bool, embedded inlineFooterPair) (lines []string, editorIdx int) {
	border := m.editorBorderStyle()
	status := m.topBorderStatus()
	topLeft := status
	topRight := ""
	bottomLeft := ""
	bottomRight := ""
	if embed {
		if status != "" && embedded.topLeft != "" {
			topLeft = status + dim.Render(" · ") + embedded.topLeft
		} else if status == "" {
			topLeft = embedded.topLeft
		}
		topRight = embedded.topRight
		bottomLeft = embedded.bottomLeft
		bottomRight = embedded.bottomRight
	}

	chevron := accent.Bold(true)
	switch {
	case m.planMode:
		chevron = gold.Bold(true)
	case m.busy:
		chevron = cyan.Bold(true)
	}

	innerW := max(2, w-4)
	side := border.Render("│")
	lines = append(lines, renderFramedBorderLine("╭", "╮", topLeft, topRight, w, border))
	editorIdx = len(lines)
	for i, line := range rawEditor {
		prefix := "  "
		if i == 0 {
			prefix = chevron.Render("› ")
		}
		lines = append(lines, side+" "+padRight(prefix+line, innerW)+" "+side)
	}
	lines = append(lines, renderFramedBorderLine("╰", "╯", bottomLeft, bottomRight, w, border))
	return lines, editorIdx
}

func (m *model) buildFooter(w int, inlineMode bool) ([]string, int) {
	if modal := m.activeModal(); modal != nil {
		if mf := modal.renderFooter(m, w); mf != nil {
			return mf, -1
		}
	}

	var footer []string
	if len(m.pendingQueue) > 0 && m.ask == nil && (inlineMode || m.height >= 12) {
		footer = append(footer, m.renderQueueBar(w)...)
	}

	row1, row2, embedded := m.renderFooterRows(w, inlineMode)
	rawEditor := strings.Split(m.editor.View(), "\n")
	embed := m.uiCfg.InlineFooter && w >= 44 && m.activeModal() == nil

	var editorIdx int
	if m.useFramedEditor() {
		edLines, relIdx := m.renderFramedEditor(w, rawEditor, embed, embedded)
		editorIdx = len(footer) + relIdx
		footer = append(footer, edLines...)
		if !embed {
			footer = append(footer, row1, row2)
		}
	} else {
		if st := m.topBorderStatus(); st != "" {
			footer = append(footer, ansi.Truncate(st, w, "…"))
		}
		footer = append(footer, borderIdle.Render(strings.Repeat("─", w)))
		editorIdx = len(footer)
		for i, line := range rawEditor {
			prefix := "  "
			if i == 0 {
				prefix = accent.Bold(true).Render("› ")
			}
			footer = append(footer, prefix+line)
		}
		footer = append(footer, row1, row2)
	}

	if m.telemetryNotice != "" && !m.busy && m.height >= 10 {
		footer = append(footer, ansi.Truncate(m.telemetryNotice, w, "…"))
	}
	if m.notice != "" {
		footer = append(footer, gold.Render(ansi.Truncate(single(m.notice), w, "…")))
	}
	return footer, editorIdx
}

func (m *model) composerCursor(editorRowY int) *tea.Cursor {
	if m.activeModal() != nil || editorRowY < 0 {
		return nil
	}
	c := m.editor.Cursor()
	if c == nil {
		return nil
	}
	leftOff := 4 // "  " outer margin + "› "
	if m.useFramedEditor() {
		leftOff = 6 // "  " outer margin + "│ " + "› "
	}
	switch m.uiCfg.CursorStyle {
	case CursorStyleBlock:
		c.Shape = tea.CursorBlock
		c.Blink = false
	case CursorStyleUnderline:
		c.Shape = tea.CursorUnderline
		c.Blink = true
	default:
		c.Shape = tea.CursorBar
		c.Blink = true
	}
	c.X = min(max(0, m.width-1), max(0, c.X+leftOff))
	c.Y = min(max(0, m.height-1), max(0, c.Y+editorRowY))
	return c
}

func (m *model) View() tea.View {
	if m.inline && m.transcriptOverlay {
		return m.viewTranscriptOverlay()
	}
	if m.inline {
		return m.viewInline()
	}

	w := max(1, m.width-4)
	footer, editorIdx := m.buildFooter(w, false)
	topPad := 0
	if m.height >= 12 {
		topPad = 1
	}

	h := m.height - len(footer) - topPad
	editorRowY := -1
	var lines []string
	if h < 1 || w < 20 {
		lines = []string{"请放大终端窗口", "Ctrl+C 取消或退出"}
	} else {
		if topPad > 0 {
			lines = append(lines, "")
		}
		body := m.body(w, h)
		if len(body) > h {
			body = body[:h]
		}
		pad := max(0, h-len(body))
		modal := m.activeModal()
		if modal != nil || len(m.options()) > 0 || m.sessions != nil {
			lines = append(lines, make([]string, pad)...)
			pad = 0
		}
		lines = append(lines, body...)
		lines = append(lines, make([]string, pad)...)
		if editorIdx >= 0 {
			editorRowY = len(lines) + editorIdx
		}
		lines = append(lines, footer...)
	}
	for len(lines) < m.height {
		lines = append(lines, "")
	}
	lines = lines[:m.height]
	for i, s := range lines {
		lines[i] = ansi.Truncate("  "+s, m.width, "…")
	}
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.Cursor = m.composerCursor(editorRowY)
	return v
}
