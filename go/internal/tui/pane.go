package tui

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/AraceaeDai/e-agent/go/internal/interactive"
	"github.com/AraceaeDai/e-agent/go/sdk"
	sdkmodel "github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
	"github.com/charmbracelet/x/ansi"
)

type modalResult int

const (
	modalPass modalResult = iota
	modalHandled
	modalClose
)

type bottomModal interface {
	kind() string
	handleKey(m *model, k string, msg tea.KeyPressMsg) (modalResult, tea.Cmd)
	handlePaste(m *model, content string) modalResult
	renderBody(m *model, w, maxH int) []string
	renderFooter(m *model, w int) []string
	hint() string
}

type bottomPane struct {
	stack []bottomModal
}

func (p *bottomPane) empty() bool {
	return len(p.stack) == 0
}

func (p *bottomPane) top() bottomModal {
	if len(p.stack) == 0 {
		return nil
	}
	return p.stack[len(p.stack)-1]
}

func (p *bottomPane) push(v bottomModal) {
	if v == nil {
		return
	}
	p.stack = append(p.stack, v)
}

func (p *bottomPane) pop() bottomModal {
	if len(p.stack) == 0 {
		return nil
	}
	top := p.stack[len(p.stack)-1]
	p.stack = p.stack[:len(p.stack)-1]
	return top
}

func (p *bottomPane) replaceKind(v bottomModal) {
	if v == nil {
		return
	}
	k := v.kind()
	filtered := p.stack[:0]
	for _, existing := range p.stack {
		if existing.kind() != k {
			filtered = append(filtered, existing)
		}
	}
	p.stack = append(filtered, v)
}

func (p *bottomPane) clear() {
	p.stack = nil
}

func (m *model) activeModal() bottomModal {
	if m.ask != nil {
		return &approvalModal{ask: m.ask}
	}
	return m.pane.top()
}

type approvalModal struct {
	ask *approval
}

func (a *approvalModal) kind() string { return "approval" }

func (a *approvalModal) hint() string {
	if a.ask != nil && a.ask.onceOnly {
		return "y 允许一次   n/Esc 拒绝   ←→ 选择   Enter 确认   ↑↓ 滚动"
	}
	return "y 允许一次   a 本会话允许   n/Esc 拒绝   ←→ 选择   Enter 确认   ↑↓ 滚动"
}

func (a *approvalModal) handleKey(m *model, k string, _ tea.KeyPressMsg) (modalResult, tea.Cmd) {
	q := a.ask
	if q == nil {
		return modalClose, nil
	}
	canAllow := m.width >= 24 && m.height >= 6
	finishAsk := func(dec sdk.ApprovalDecision) {
		if !canAllow {
			dec = sdk.Deny
		}
		q.reply <- dec
		m.ask = nil
		m.offset = 0
		if m.busy {
			m.statusStage = "执行中"
		}
	}
	switch strings.ToLower(k) {
	case "y":
		finishAsk(sdk.AllowOnce)
	case "a":
		if !q.onceOnly {
			finishAsk(sdk.AllowSession)
		}
	case "n", "esc":
		finishAsk(sdk.Deny)
	case "left":
		q.choice = moveApprovalChoice(q.choice, -1)
		if q.onceOnly {
			q.choice = sdk.AllowOnce
		}
	case "right":
		q.choice = moveApprovalChoice(q.choice, 1)
		if q.onceOnly {
			q.choice = sdk.Deny
		}
	case "up":
		m.scroll(-1)
	case "down":
		m.scroll(1)
	case "enter":
		finishAsk(q.choice)
	}
	return modalHandled, nil
}

func (a *approvalModal) handlePaste(_ *model, _ string) modalResult {
	// Never allow pasted text to approve, deny, or mutate input while approval is active.
	return modalHandled
}

func (a *approvalModal) renderBody(m *model, w, maxH int) []string {
	q := a.ask
	if q == nil {
		return nil
	}
	title := "需要审批"
	if q.req.Tool != "" {
		title += " · " + single(q.req.Tool)
	}
	content := q.req.Preview
	if content == "" {
		content = q.req.EffectiveDetail()
	}
	if q.req.Source != "" && !strings.Contains(content, q.req.Source) {
		content = "来源: " + q.req.Source + "\n" + content
	}
	boxed := maxH >= 5 && w >= 28
	contentW := w
	visibleH := max(1, maxH-2)
	if boxed {
		contentW = w - 4
	}
	var lines []string
	if isUnifiedDiff(content) {
		lines = renderDiffLines(content, contentW)
	} else {
		lines = prose(content, contentW, false)
	}
	maxOff := max(0, len(lines)-visibleH)
	m.offset = min(m.offset, maxOff)
	if maxH < 3 {
		return lines[m.offset:min(len(lines), m.offset+maxH)]
	}
	end := min(len(lines), m.offset+visibleH)
	rangeInfo := fmt.Sprintf("%d–%d / %d 行", m.offset+1, end, len(lines))
	if boxed {
		return renderBox(gold.Bold(true).Render("⚠ "+title), muted.Render(rangeInfo), lines[m.offset:end], w, borderWarn)
	}
	panel := []string{gold.Bold(true).Render(title) + "   " + muted.Render(rangeInfo)}
	panel = append(panel, lines[m.offset:end]...)
	return panel
}

func (a *approvalModal) renderFooter(_ *model, w int) []string {
	q := a.ask
	if q == nil {
		return nil
	}
	rule := borderIdle.Render(strings.Repeat("─", max(1, w)))
	once := muted.Render("  允许一次 (y)  ")
	always := muted.Render("  本会话允许 (a)  ")
	no := muted.Render("  拒绝 (n)  ")
	switch q.choice {
	case sdk.AllowOnce:
		once = pillDark.Background(lipgloss.Color("#A6E3A1")).Render("[ 允许一次 (y) ]")
	case sdk.AllowSession:
		always = pillDark.Background(lipgloss.Color("#89B4FA")).Render("[ 本会话允许 (a) ]")
	default:
		no = pillDark.Background(lipgloss.Color("#F38BA8")).Render("[ 拒绝 (n) ]")
	}
	hintLine := dim.Render(a.hint())
	if q.onceOnly {
		return []string{rule, once + "  " + no, hintLine}
	}
	return []string{rule, once + "  " + always + "  " + no, hintLine}
}

type pickerModal struct {
	modalKind   string
	title       string
	items       []choice
	allowCustom bool
	onSelect    func(m *model, chosen choice, query string) tea.Cmd
	onClose     func(m *model)
	onSave      func(*model, choice) tea.Cmd
}

func (p *pickerModal) kind() string { return p.modalKind }

func (p *pickerModal) hint() string {
	if p.modalKind == "model" {
		return "↑↓ 选择   输入筛选或自定义   Ctrl+R 刷新   Enter 确认   Esc 返回"
	}
	if p.onSave != nil {
		return "↑↓ 选择   Enter 本次会话   Ctrl+S 保存为此模型默认值   Esc 返回"
	}
	if p.allowCustom {
		return "↑↓ 选择   输入关键词筛选或自定义   Enter 确认   Esc 返回"
	}
	return "↑↓ 选择   输入关键词筛选   Enter 确认   Esc 返回"
}

func (p *pickerModal) filtered(query string) []choice {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return p.items
	}
	var out []choice
	for _, c := range p.items {
		if strings.Contains(strings.ToLower(c.cmd+" "+c.hint), q) {
			out = append(out, c)
		}
	}
	return out
}

func (p *pickerModal) handleKey(m *model, k string, _ tea.KeyPressMsg) (modalResult, tea.Cmd) {
	if k == "ctrl+r" && p.modalKind == "model" {
		selected := m.selected
		if p.onClose != nil {
			p.onClose(m)
		}
		openModelPicker(m)
		m.selected = selected
		return modalHandled, m.fetchCatalog(true)
	}
	opts := p.filtered(m.editor.Value())
	switch k {
	case "esc":
		m.editor.Reset()
		m.selected = 0
		m.atDismissed = ""
		if p.onClose != nil {
			p.onClose(m)
		}
		return modalClose, nil
	case "up", "down":
		if len(opts) > 0 {
			d := 1
			if k == "up" {
				d = -1
			}
			m.selected = (m.selected + d + len(opts)) % len(opts)
		}
		return modalHandled, nil
	case "enter", "tab", "ctrl+s":
		if k == "ctrl+s" && p.onSave == nil {
			return modalHandled, nil
		}
		query := m.editor.Value()
		if len(opts) > 0 {
			chosen := opts[min(m.selected, len(opts)-1)]
			m.editor.Reset()
			m.selected = 0
			m.atDismissed = ""
			if p.onClose != nil {
				p.onClose(m)
			}
			if k == "ctrl+s" {
				return modalClose, p.onSave(m, chosen)
			}
			var cmd tea.Cmd
			if p.onSelect != nil {
				cmd = p.onSelect(m, chosen, query)
			}
			return modalClose, cmd
		}
		if p.allowCustom && strings.TrimSpace(query) != "" {
			custom := strings.TrimSpace(query)
			m.editor.Reset()
			m.selected = 0
			m.atDismissed = ""
			if p.onClose != nil {
				p.onClose(m)
			}
			var cmd tea.Cmd
			if p.onSelect != nil {
				cmd = p.onSelect(m, choice{cmd: custom}, query)
			}
			return modalClose, cmd
		}
		return modalHandled, nil
	}
	return modalPass, nil
}

func (p *pickerModal) handlePaste(m *model, content string) modalResult {
	s := strings.TrimSpace(single(content))
	if s != "" {
		m.editor.InsertString(s)
		m.selected = 0
	}
	return modalHandled
}

func (p *pickerModal) renderBody(m *model, w, maxH int) []string {
	opts := p.filtered(m.editor.Value())
	boxed := w >= 28 && maxH >= 4
	innerW := w
	maxRows := min(max(1, maxH-1), 10)
	if boxed {
		innerW = w - 4
		maxRows = min(max(1, maxH-2), 10)
	}
	var rows []string
	if len(opts) == 0 {
		if p.allowCustom && strings.TrimSpace(m.editor.Value()) != "" {
			rows = append(rows, muted.Render("  回车将使用自定义项: "+ansi.Truncate(single(strings.TrimSpace(m.editor.Value())), max(1, innerW-22), "…")))
		} else {
			rows = append(rows, muted.Render("  (无匹配项)"))
		}
	} else {
		rows = renderAlignedChoices(opts, m.selected, innerW, maxRows)
	}
	if boxed {
		badge := dim.Render(fmt.Sprintf("%d / %d 项", len(opts), len(p.items)))
		return renderBox(strong.Render(p.title), badge, rows, w, borderFocus)
	}
	return append([]string{strong.Render(p.title)}, rows...)
}

func (p *pickerModal) renderFooter(_ *model, _ int) []string {
	return nil
}

func openTreePicker(m *model, cmd string) {
	rows, err := interactive.Rows(&m.agent.Session, cmd == "/fork")
	if err != nil {
		m.notice = err.Error()
		return
	}
	if len(rows) == 0 {
		m.notice = "暂无可选节点"
		return
	}
	var list []choice
	for _, row := range rows {
		list = append(list, choice{cmd + " " + strconv.Itoa(row.ID), row.Label})
	}
	title := "切换分支 · * 当前路径 · ↳ 父节点"
	if cmd == "/fork" {
		title = "新建会话 · 选择要重新编辑的提问"
	}
	m.selected = len(list) - 1
	m.pane.replaceKind(&pickerModal{modalKind: "tree", title: title, items: list,
		onSelect: func(m *model, c choice, _ string) tea.Cmd { return m.submit(c.cmd, false) }})
}

func treeDraft(m *model, s string) *sdk.Message {
	cmd, arg, _ := strings.Cut(s, " ")
	if cmd != "/tree" && cmd != "/fork" {
		return nil
	}
	id, err := strconv.Atoi(strings.TrimSpace(arg))
	if err != nil {
		return nil
	}
	nodes, err := m.agent.Session.Tree()
	if err != nil || id < 1 || id > len(nodes) {
		return nil
	}
	msg := nodes[id-1].Messages[0]
	if msg.Role == "user" {
		return &msg
	}
	return nil
}

func openSessionsPicker(m *model) {
	xs, err := session.ListSummaries(m.agent.Dir, m.agent.Root)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		m.notice = err.Error()
		return
	}
	var list []choice
	for _, x := range xs {
		hint := x.Stop
		if !x.UpdatedAt.IsZero() {
			ts := x.UpdatedAt.Local().Format("01-02 15:04")
			if hint != "" {
				hint = ts + " · " + hint
			} else {
				hint = ts
			}
		}
		if x.Name != "" {
			hint = x.Name + " · " + hint
		}
		list = append(list, choice{"/resume " + x.ID, hint})
	}
	if len(list) == 0 {
		m.notice = "暂无已保存的会话"
		m.sessions = nil
		return
	}
	m.sessions = list
	m.selected = 0
	m.pane.replaceKind(&pickerModal{
		modalKind: "sessions",
		title:     "切换会话 · 输入关键词筛选",
		items:     list,
		onClose: func(m *model) {
			m.sessions = nil
		},
		onSelect: func(m *model, chosen choice, _ string) tea.Cmd {
			return m.submit(chosen.cmd, false)
		},
	})
}

func openModelPicker(m *model) {
	m.notice = "当前模型: " + m.name
	seen := map[string]bool{}
	var list []choice
	addModel := func(name string, current bool) {
		name = strings.TrimSpace(name)
		if name == "" || name == "未配置模型" || seen[name] {
			return
		}
		seen[name] = true
		hint := fmt.Sprintf("窗口 %dk", sdkmodel.DefaultWindow(name)/1000)
		if strings.HasPrefix(name, "chatgpt/") {
			hint = "ChatGPT 订阅 · " + hint
		}
		if current {
			hint = "当前 · " + hint
		}
		list = append(list, choice{cmd: name, hint: hint})
	}
	addModel(m.name, true)
	addModel("chatgpt/auto", false)
	for _, entry := range m.selection.Catalog.Models {
		addModel("chatgpt/"+entry.ID, false)
	}
	if notice := m.selection.CatalogNotice(); notice != "" {
		m.notice = notice
	}
	for _, name := range m.selection.APIChoices() {
		addModel(name, false)
	}
	m.selected = 0
	m.pane.replaceKind(&pickerModal{
		modalKind:   "model",
		title:       "切换模型 · 选择或输入自定义模型名",
		items:       list,
		allowCustom: true,
		onSelect: func(m *model, chosen choice, _ string) tea.Cmd {
			m.switchModel(chosen.cmd)
			return m.flushInlineCmd()
		},
	})
}

func openSkillsPicker(m *model) {
	skills := m.agent.Skills()
	if len(skills) == 0 {
		m.notice = "暂无项目技能"
		return
	}
	list := make([]choice, 0, len(skills))
	for _, s := range skills {
		list = append(list, choice{cmd: s.Name, hint: single(s.Description)})
	}
	m.selected = 0
	m.pane.replaceKind(&pickerModal{
		modalKind: "skills",
		title:     "选择技能 · 输入关键词筛选",
		items:     list,
		onSelect: func(m *model, chosen choice, _ string) tea.Cmd {
			if m.local != nil {
				res := m.local("/skill " + chosen.cmd)
				m.notice = res
				m.add("会话", res)
			} else if m.agent.SelectSkill(chosen.cmd) {
				m.notice = "已启用技能: " + chosen.cmd
				m.add("会话", m.notice)
			} else {
				m.notice = "未知技能: " + chosen.cmd
			}
			return m.flushInlineCmd()
		},
	})
}
