package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type flushInlineMsg struct{}

func (m *model) setInline(enable bool) tea.Cmd {
	if enable {
		if m.inline {
			m.transcriptOverlay = false
			m.notice = "当前已是内联滚动模式"
			return nil
		}
		m.inline = true
		m.transcriptOverlay = false
		m.offset = 0
		m.pendingInlineFlush = true
		m.notice = "已切换至内联滚动模式（Ctrl+T 全屏回看）"
		return tea.Tick(15*time.Millisecond, func(time.Time) tea.Msg {
			return flushInlineMsg{}
		})
	}
	m.inline = false
	m.transcriptOverlay = false
	m.pendingInlineFlush = false
	m.offset = 0
	m.notice = "已切换至全屏模式"
	return nil
}

func (m *model) flushableEnd() int {
	end := m.flushedCount
	for end < len(m.items) {
		if end == m.live || end == m.liveReasoning || !m.items[end].done {
			break
		}
		if !m.expanded && isGroupableReadOnly(m.items[end]) {
			parent := m.items[end].parentID
			j := end + 1
			for j < len(m.items) && isGroupableReadOnly(m.items[j]) && m.items[j].parentID == parent {
				j++
			}
			if j == len(m.items) && m.busy {
				break
			}
			end = j
			continue
		}
		end++
	}
	return end
}

func (m *model) takeInlineFlushLines(w int) []string {
	end := m.flushableEnd()
	if end <= m.flushedCount {
		return nil
	}
	raw := renderTranscriptSlice(m.items[m.flushedCount:end], w, m.currentRenderOptions())
	m.flushedCount = end
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, len(raw))
	for i, l := range raw {
		out[i] = ansi.Truncate("  "+l, m.width, "…")
	}
	return out
}

func (m *model) flushInlineCmd() tea.Cmd {
	if !m.inline || m.transcriptOverlay || m.pendingInlineFlush {
		return nil
	}
	lines := m.takeInlineFlushLines(max(1, m.width-4))
	if len(lines) == 0 {
		return nil
	}
	return tea.Println(strings.Join(lines, "\n"))
}

func (m *model) viewInline() tea.View {
	w := max(1, m.width-4)
	if w < 20 || m.height < 6 {
		lines := []string{
			ansi.Truncate("  请放大终端窗口", m.width, "…"),
			ansi.Truncate("  Ctrl+C 取消或退出", m.width, "…"),
		}
		v := tea.NewView(strings.Join(lines, "\n"))
		v.AltScreen = false
		v.MouseMode = tea.MouseModeNone
		return v
	}

	rule := borderIdle.Render(strings.Repeat("─", w))
	footer, editorIdx := m.buildFooter(w, true)

	modal := m.activeModal()
	opts := m.options()
	var upper []string
	if m.flushedCount < len(m.items) && m.ask == nil {
		upper = append(upper, renderTranscriptSlice(m.items[m.flushedCount:], w, m.currentRenderOptions())...)
	} else if len(m.items) == 0 && modal == nil && len(opts) == 0 && m.sessions == nil && m.uiCfg.Header {
		upper = append(upper, m.renderHeaderBox(w, m.height, true)...)
	}

	var overlayPanel []string
	panelBoxed := false
	maxPanelH := max(3, m.height-len(footer)-2)
	if modal != nil {
		overlayPanel = modal.renderBody(m, w, maxPanelH)
		panelBoxed = len(overlayPanel) > 0 && strings.HasPrefix(ansi.Strip(overlayPanel[0]), "╭")
	} else if len(opts) > 0 || m.sessions != nil {
		overlayPanel, panelBoxed = m.renderPopupOptions(opts, maxPanelH, w)
	}

	var lines []string
	lines = append(lines, upper...)
	if len(overlayPanel) > 0 {
		if len(lines) > 0 {
			if panelBoxed {
				lines = append(lines, "")
			} else {
				lines = append(lines, rule)
			}
		}
		lines = append(lines, overlayPanel...)
	}

	// Keep the bottom composer/modal/status always visible if live output exceeds terminal height.
	availUpper := max(0, m.height-len(footer))
	if len(lines) > availUpper {
		lines = lines[len(lines)-availUpper:]
	}
	editorRowY := -1
	if editorIdx >= 0 {
		editorRowY = len(lines) + editorIdx
	}
	lines = append(lines, footer...)
	if len(lines) > m.height {
		trim := len(lines) - m.height
		lines = lines[trim:]
		if editorRowY >= 0 {
			editorRowY -= trim
		}
	}
	for i, s := range lines {
		lines[i] = ansi.Truncate("  "+s, m.width, "…")
	}

	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = false
	v.MouseMode = tea.MouseModeNone
	v.Cursor = m.composerCursor(editorRowY)
	return v
}

func (m *model) viewTranscriptOverlay() tea.View {
	w := max(1, m.width-4)
	rule := borderIdle.Render(strings.Repeat("─", w))
	footer := []string{
		rule,
		dim.Render(ansi.Truncate("↑↓ / PgUp / PgDn 滚动 · Ctrl+O 展开/折叠 · Esc / Ctrl+T 返回", w, "…")),
	}
	h := m.height - len(footer) - 2
	var lines []string
	if h < 1 || w < 20 {
		lines = []string{"请放大终端窗口", "Esc 或 Ctrl+T 返回"}
	} else {
		all := m.transcript(w)
		m.offset = min(m.offset, max(0, len(all)-h))
		end := len(all) - m.offset
		body := all[max(0, end-h):end]
		statusInfo := fmt.Sprintf("共 %d 行 · Esc/Ctrl+T 返回", len(all))
		if m.offset > 0 {
			statusInfo = fmt.Sprintf("上翻 %d 行 / 共 %d 行 · Esc/Ctrl+T 返回", m.offset, len(all))
		}
		header := pair(brandMark()+" "+strong.Render("e-agent")+dim.Render(" · ")+muted.Render("完整记录"), gold.Render(statusInfo), w)
		lines = append(lines, header, rule)
		lines = append(lines, body...)
		if pad := max(0, h-len(body)); pad > 0 {
			lines = append(lines, make([]string, pad)...)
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
	return v
}
