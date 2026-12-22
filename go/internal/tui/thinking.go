package tui

import (
	"context"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/AraceaeDai/e-agent/go/internal/models"
)

type catalogResult struct {
	picker *pickerModal
	state  models.State
}

func (m *model) fetchCatalog(force bool) tea.Cmd {
	picker, _ := m.pane.top().(*pickerModal)
	ctx, cancel := context.WithCancel(m.ctx)
	picker.onClose = func(m *model) { cancel(); m.notice = "" }
	picker.title = "切换模型 · 正在读取列表…"
	state := *m.selection
	return func() tea.Msg {
		defer cancel()
		return catalogResult{picker, state.Discover(ctx, force)}
	}
}

func (m *model) syncModel() {
	m.name = m.selection.Actual()
	if m.name == "" {
		m.name = "未配置模型"
	}
	m.reasoningMode = m.selection.Level
	if m.window > 0 {
		m.window = m.agent.Window
	}
}

func (m *model) thinkingResult(err error, save bool) tea.Cmd {
	m.syncModel()
	if err != nil {
		m.notice = err.Error()
		m.add("错误", m.notice)
	} else {
		m.notice = m.selection.Summary(save)
		m.add("会话", m.notice)
	}
	return m.flushInlineCmd()
}

func (m *model) setThinking(level string, save bool) tea.Cmd {
	return m.thinkingResult(m.selection.Set(m.agent, level, save), save)
}

func (m *model) openThinkingPicker() tea.Cmd {
	levels := m.selection.Levels()
	if len(levels) == 0 || m.selection.Name == "" {
		m.add("会话", m.selection.Describe())
		return m.flushInlineCmd()
	}
	hints := map[string]string{"off": "关闭", "enabled": "开启", "minimal": "最低", "low": "低", "medium": "中", "high": "高", "xhigh": "很高", "max": "最大", "ultra": "最高强度，可自动委派任务", "persistent": "持续执行长任务"}
	var items []choice
	for _, level := range levels {
		hint := hints[level]
		if level == m.selection.Level {
			hint = "当前 · " + hint
		}
		items = append(items, choice{level, hint})
	}
	m.selected = max(0, slices.Index(levels, m.selection.Level))
	m.notice = "Enter 本次会话 · Ctrl+S 保存为此模型默认值"
	title := "推理强度 · " + strings.TrimPrefix(m.name, "chatgpt/")
	m.pane.replaceKind(&pickerModal{modalKind: "thinking", title: title, items: items,
		onSelect: func(m *model, c choice, _ string) tea.Cmd { return m.setThinking(c.cmd, false) },
		onSave:   func(m *model, c choice) tea.Cmd { return m.setThinking(c.cmd, true) },
	})
	return nil
}
