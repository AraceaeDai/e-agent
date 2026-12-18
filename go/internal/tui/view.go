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

var (
	violet = ink("#BB9AF7")
	blue   = ink("#7AA2F7")
	mint   = ink("#9ECE6A")
	cyan   = ink("#7DCFFF")
	muted  = ink("#8994B8")
	red    = ink("#F7768E")
	gold   = ink("#E0AF68")
)

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func ink(hex string) lipgloss.Style { return lipgloss.NewStyle().Foreground(lipgloss.Color(hex)) }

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
	text := cyan.Render(frame + " " + stage)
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
		lines = append(lines, muted.Render(fmt.Sprintf("  … 另有 %d 条排队输入", len(m.pendingQueue)-limit)))
	}
	return lines
}

// Reflow only changed messages while streaming or editing the next prompt.
func (m *model) transcript(w int) []string {
	return renderTranscriptSlice(m.items, w, m.expanded)
}

// Keep short conversations anchored at the top when opening a bottom panel.
func (m *model) withPanel(w, h int, panel []string) []string {
	room := h - len(panel) - 1
	if room < 0 {
		return panel[:h]
	}
	history := m.transcript(w)
	lines := append([]string{}, history[max(0, len(history)-room):]...)
	lines = append(lines, make([]string, room-len(lines))...)
	lines = append(lines, ink("#414868").Render(strings.Repeat("─", w)))
	return append(lines, panel...)
}

func (m *model) renderPopupOptions(opts []choice, maxH int) []string {
	title := "选择命令"
	if m.sessions != nil {
		title = "切换会话 · 输入关键词筛选"
	} else if m.isAtMenu() {
		title = "引用文件 · Tab/Enter 插入"
	}
	lines := []string{violet.Bold(true).Render(title)}
	limit := min(max(2, maxH), 8)
	start := max(0, m.selected-limit+2)
	for i := start; i < len(opts) && len(lines) < limit; i++ {
		c := opts[i]
		prefix := "  "
		style := muted
		if i == m.selected {
			prefix = "› "
			style = cyan.Bold(true)
		}
		if c.hint == "" {
			lines = append(lines, style.Render(prefix+single(c.cmd)))
		} else {
			lines = append(lines, style.Render(prefix+fmt.Sprintf("%-13s", single(c.cmd)))+"   "+single(c.hint))
		}
	}
	return lines
}

func (m *model) body(w, h int) []string {
	if modal := m.activeModal(); modal != nil {
		panel := modal.renderBody(m, w, h)
		if h < 3 && m.ask != nil {
			return panel
		}
		return m.withPanel(w, h, panel)
	}
	opts := m.options()
	if len(opts) > 0 || m.sessions != nil {
		return m.withPanel(w, h, m.renderPopupOptions(opts, h))
	}
	if len(m.items) == 0 {
		pad := strings.Repeat(" ", max(0, (w-32)/2))
		mark := blue.Render("╱") + cyan.Render("╱") + violet.Render("╱")
		return []string{
			pad + mark + "  " + violet.Bold(true).Render("e-agent"),
			"",
			pad + "今天想在这个项目里做什么？",
			"",
			pad + cyan.Render("/sessions") + "    恢复会话",
			pad + cyan.Render("/model") + "       切换模型",
			pad + cyan.Render("/skills") + "      选择技能",
			pad + cyan.Render("/help") + "        键盘操作",
		}
	}
	lines := m.transcript(w)
	m.offset = min(m.offset, max(0, len(lines)-h))
	end := len(lines) - m.offset
	return lines[max(0, end-h):end]
}

func (m *model) buildFooter(w int, inlineMode bool) []string {
	if modal := m.activeModal(); modal != nil {
		if mf := modal.renderFooter(m, w); mf != nil {
			return mf
		}
	}

	rule := ink("#414868").Render(strings.Repeat("─", w))
	hint := "Enter 发送   Alt+Enter 换行   / 命令   @ 文件   Shift+Tab 模式   Ctrl+O 工具"
	if inlineMode {
		hint += "   Ctrl+T 记录"
	}
	if m.busy {
		hint = "Enter 补充   Tab 排队   Esc 取消   Ctrl+O 工具"
		if inlineMode {
			hint += "   Ctrl+T 记录"
		} else {
			hint += "   PgUp 回看"
		}
	}
	if modal := m.activeModal(); modal != nil {
		hint = modal.hint()
	} else if m.isAtMenu() {
		hint = "↑↓ 选择   Tab/Enter 插入   Esc 关闭列表"
	} else if len(m.options()) > 0 || m.sessions != nil {
		hint = "↑↓ 选择   Enter 确认   Esc 返回"
	}

	stats := ""
	if m.tokens > 0 {
		stats = fmt.Sprintf("本轮 %d tokens", m.tokens)
		if m.cached > 0 {
			stats += fmt.Sprintf(" (缓存 %d)", m.cached)
		}
		if m.reasoning > 0 {
			stats += fmt.Sprintf(" (思考 %d)", m.reasoning)
		}
	}
	if m.window > 0 {
		stats += fmt.Sprintf("   上下文约 %d%%", 100*m.estimate/m.window)
	}

	var footer []string
	if inlineMode && m.busy {
		footer = append(footer, m.renderStatusIndicator())
	}
	if len(m.pendingQueue) > 0 && m.ask == nil && (inlineMode || m.height >= 12) {
		footer = append(footer, m.renderQueueBar(w)...)
	}
	footer = append(footer, rule)
	for i, line := range strings.Split(m.editor.View(), "\n") {
		prefix := "  "
		if i == 0 {
			prefix = cyan.Bold(true).Render("› ")
		}
		footer = append(footer, prefix+line)
	}
	modelLabel := blue.Render(single(m.name))
	if m.planMode {
		modelLabel += "  " + gold.Bold(true).Render("[Plan 只读]")
	}
	footer = append(footer, rule, pair(modelLabel, muted.Render(stats), w), muted.Render(hint))
	if m.notice != "" {
		footer = append(footer, gold.Render(single(m.notice)))
	}
	return footer
}

func (m *model) View() tea.View {
	if m.inline && m.transcriptOverlay {
		return m.viewTranscriptOverlay()
	}
	if m.inline {
		return m.viewInline()
	}

	w := max(1, m.width-4)
	status := mint.Render("● 就绪")
	if m.busy {
		status = m.renderStatusIndicator()
	}
	if m.offset > 0 && m.ask == nil {
		status = gold.Render("回看中 · Esc 返回")
	}
	if m.cancelling {
		status = gold.Render("正在取消")
	}
	if m.ask != nil {
		status = gold.Render("等待确认")
	}
	header := pair(violet.Bold(true).Render("e-agent")+"   "+muted.Render(ansi.Truncate(single(m.root), max(1, w-28), "…")), status, w)
	rule := ink("#414868").Render(strings.Repeat("─", w))
	footer := m.buildFooter(w, false)

	h := m.height - len(footer) - 2
	var lines []string
	if h < 1 || w < 20 {
		lines = []string{"请放大终端窗口", "Ctrl+C 取消或退出"}
	} else {
		lines = []string{header, rule}
		body := m.body(w, h)
		if len(body) > h {
			body = body[:h]
		}
		pad := max(0, h-len(body))
		modal := m.activeModal()
		if modal == nil && len(m.items) == 0 && len(m.options()) == 0 && m.sessions == nil {
			top := pad / 2
			lines = append(lines, make([]string, top)...)
			pad -= top
		}
		if modal != nil || len(m.options()) > 0 || m.sessions != nil {
			lines = append(lines, make([]string, pad)...)
			pad = 0
		}
		lines = append(lines, body...)
		lines = append(lines, make([]string, pad)...)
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
	return v
}
