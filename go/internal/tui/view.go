package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/AraceaeDai/e-agent/go/sdk"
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

func ink(hex string) lipgloss.Style { return lipgloss.NewStyle().Foreground(lipgloss.Color(hex)) }
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		if unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) {
			return '�'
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
func prose(body string, w int, markdown bool) []string {
	var out []string
	code := false
	for _, line := range strings.Split(clean(body), "\n") {
		style := lipgloss.NewStyle()
		if markdown {
			switch {
			case strings.HasPrefix(line, "\x60\x60\x60"):
				code = !code
				line = "─ " + strings.TrimPrefix(line, "\x60\x60\x60")
				style = muted
			case code:
				style = cyan
				line = "│ " + line
			case strings.HasPrefix(line, "#") && strings.HasPrefix(strings.TrimLeft(line, "#"), " "):
				style = violet.Bold(true)
				line = strings.TrimLeft(line, "# ")
			case strings.HasPrefix(line, "- "):
				line = "• " + line[2:]
			}
		}
		for _, part := range wrap(line, w) {
			out = append(out, style.Render(part))
		}
	}
	return out
}

type renderedItem struct {
	width                     int
	expanded, done            bool
	label, body, args, detail string
	lines                     []string
}

// Reflow only changed messages while streaming or editing the next prompt.
func (m *model) transcript(w int) []string {
	var lines []string
	for i := range m.items {
		it := &m.items[i]
		c := it.cache
		if c == nil || c.width != w || c.expanded != m.expanded || c.done != it.done || c.label != it.label || c.body != it.body || c.args != it.args || c.detail != it.detail {
			it.cache = &renderedItem{w, m.expanded, it.done, it.label, it.body, it.args, it.detail, it.render(w, m.expanded)}
		}
		lines = append(lines, it.cache.lines...)
	}
	return lines
}
func (it item) render(w int, expanded bool) []string {
	if it.id != "" {
		mark := gold.Render("●")
		if it.done {
			mark = muted.Render("◇")
		}
		detail := it.detail
		if it.done && it.body == "run_command" {
			var result struct {
				Exit           *int
				Stdout, Stderr string
			}
			if json.Unmarshal([]byte(detail), &result) == nil && result.Exit != nil {
				mark = mint.Render("✓")
				if *result.Exit != 0 {
					mark = red.Render("×")
				}
				detail = fmt.Sprintf("退出码 %d   %s", *result.Exit, strings.TrimSpace(result.Stdout+" "+result.Stderr))
			}
		}
		if it.done && strings.HasPrefix(detail, "error:") {
			mark = red.Render("×")
		}
		head := mark + " " + cyan.Render(single(it.body))
		if it.args != "" {
			head += " " + single(it.args)
		}
		if it.done {
			if preview := ansi.Truncate(single(detail), max(1, w/2), "…"); preview != "" {
				head += "  " + muted.Render(preview)
			}
		}
		lines := []string{head}
		if expanded {
			if it.detail != "" {
				lines = append(lines, prose(it.detail, w, false)...)
			}
		} else if !it.done && it.detail != "" {
			liveLines := prose(strings.TrimRight(it.detail, "\n"), max(1, w-2), false)
			const maxLiveLines = 4
			if len(liveLines) > maxLiveLines {
				liveLines = liveLines[len(liveLines)-maxLiveLines:]
			}
			for _, l := range liveLines {
				lines = append(lines, muted.Render("  "+l))
			}
		}
		return lines
	}
	tone := muted
	switch it.label {
	case "你":
		tone = blue
	case "e-agent":
		tone = violet
	case "提醒", "未完成", "未发送":
		tone = red
	}
	lines := []string{tone.Bold(true).Render(it.label)}
	lines = append(lines, prose(it.body, w, it.label == "e-agent")...)
	return append(lines, "")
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

func (m *model) body(w, h int) []string {
	if m.ask != nil {
		title := "需要审批"
		if m.ask.req.Tool != "" {
			title += " · " + single(m.ask.req.Tool)
		}
		content := m.ask.req.Preview
		if content == "" {
			content = m.ask.req.EffectiveDetail()
		}
		if m.ask.req.Source != "" && !strings.Contains(content, m.ask.req.Source) {
			content = "来源: " + m.ask.req.Source + "\n" + content
		}
		lines := prose(content, w, false)
		m.offset = min(m.offset, max(0, len(lines)-max(1, h-2)))
		if h < 3 {
			return lines[m.offset:min(len(lines), m.offset+h)]
		}
		end := min(len(lines), m.offset+h-2)
		panel := []string{gold.Bold(true).Render(title) + "   " + muted.Render(fmt.Sprintf("%d–%d / %d 行", m.offset+1, end, len(lines)))}
		panel = append(panel, lines[m.offset:end]...)
		return m.withPanel(w, h, panel)
	}
	opts := m.options()
	atMenu := m.isAtMenu()
	if len(opts) > 0 || m.sessions != nil {
		title := "选择命令"
		if m.sessions != nil {
			title = "切换会话 · 输入关键词筛选"
		} else if atMenu {
			title = "引用文件 · Tab/Enter 插入"
		}
		lines := []string{violet.Bold(true).Render(title)}
		limit := min(h, 8)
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
		return m.withPanel(w, h, lines)
	}
	if len(m.items) == 0 {
		pad := strings.Repeat(" ", max(0, (w-32)/2))
		mark := blue.Render("╱") + cyan.Render("╱") + violet.Render("╱")
		return []string{pad + mark + "  " + violet.Bold(true).Render("e-agent"), "", pad + "今天想在这个项目里做什么？", "", pad + cyan.Render("/sessions") + "    恢复会话", pad + cyan.Render("/skills") + "      查看项目技能", pad + cyan.Render("/help") + "        键盘操作"}
	}
	lines := m.transcript(w)
	m.offset = min(m.offset, max(0, len(lines)-h))
	end := len(lines) - m.offset
	return lines[max(0, end-h):end]
}
func (m *model) View() tea.View {
	w := max(1, m.width-4)
	status := mint.Render("● 就绪")
	if m.busy {
		status = cyan.Render("● 执行中")
	}
	if m.offset > 0 && m.ask == nil {
		status = gold.Render("回看中 · Esc 返回")
	}
	if m.cancelling {
		status = gold.Render("正在取消")
	}
	header := pair(violet.Bold(true).Render("e-agent")+"   "+muted.Render(ansi.Truncate(single(m.root), max(1, w-28), "…")), status, w)
	rule := ink("#414868").Render(strings.Repeat("─", w))
	hint := "Enter 发送   Alt+Enter 换行   / 命令   @ 文件   Shift+Tab 模式   Ctrl+O 工具"
	if m.busy {
		hint = "Enter 补充   Tab 排队   Esc 取消   Ctrl+O 工具   PgUp 回看"
	}
	if m.isAtMenu() {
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
	footer := []string{rule}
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
	if q := m.ask; q != nil {
		header = pair(violet.Bold(true).Render("e-agent")+"   "+muted.Render(single(m.root)), gold.Render("等待确认"), w)
		once := "  允许一次 (y)  "
		always := "  本会话允许 (a)  "
		no := "  拒绝 (n)  "
		switch q.choice {
		case sdk.AllowOnce:
			once = mint.Bold(true).Render("[ 允许一次 (y) ]")
		case sdk.AllowSession:
			always = cyan.Bold(true).Render("[ 本会话允许 (a) ]")
		default:
			no = red.Bold(true).Render("[ 拒绝 (n) ]")
		}
		footer = []string{rule, once + "  " + always + "  " + no, muted.Render("y 允许一次   a 本会话允许   n/Esc 拒绝   ←→ 选择   Enter 确认   ↑↓ 滚动")}
	}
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
		if m.ask == nil && len(m.items) == 0 && len(m.options()) == 0 && m.sessions == nil {
			top := pad / 2
			lines = append(lines, make([]string, top)...)
			pad -= top
		}
		if m.ask != nil || len(m.options()) > 0 || m.sessions != nil {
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
