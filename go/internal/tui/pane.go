package tui

import (
	"errors"
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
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
		finishAsk(sdk.AllowSession)
	case "n", "esc":
		finishAsk(sdk.Deny)
	case "left":
		q.choice = moveApprovalChoice(q.choice, -1)
	case "right":
		q.choice = moveApprovalChoice(q.choice, 1)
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
	var lines []string
	if isUnifiedDiff(content) {
		lines = renderDiffLines(content, w)
	} else {
		lines = prose(content, w, false)
	}
	maxOff := max(0, len(lines)-max(1, maxH-2))
	m.offset = min(m.offset, maxOff)
	if maxH < 3 {
		return lines[m.offset:min(len(lines), m.offset+maxH)]
	}
	end := min(len(lines), m.offset+maxH-2)
	panel := []string{gold.Bold(true).Render(title) + "   " + muted.Render(fmt.Sprintf("%d–%d / %d 行", m.offset+1, end, len(lines)))}
	panel = append(panel, lines[m.offset:end]...)
	return panel
}

func (a *approvalModal) renderFooter(_ *model, w int) []string {
	q := a.ask
	if q == nil {
		return nil
	}
	rule := ink("#414868").Render(strings.Repeat("─", max(1, w)))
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
	return []string{rule, once + "  " + always + "  " + no, muted.Render(a.hint())}
}

type pickerModal struct {
	modalKind   string
	title       string
	items       []choice
	allowCustom bool
	onSelect    func(m *model, chosen choice, query string) tea.Cmd
	onClose     func(m *model)
}

func (p *pickerModal) kind() string { return p.modalKind }

func (p *pickerModal) hint() string {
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
	case "enter", "tab":
		query := m.editor.Value()
		if len(opts) > 0 {
			chosen := opts[min(m.selected, len(opts)-1)]
			m.editor.Reset()
			m.selected = 0
			m.atDismissed = ""
			if p.onClose != nil {
				p.onClose(m)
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
	lines := []string{violet.Bold(true).Render(p.title)}
	limit := min(max(2, maxH), 10)
	if len(opts) == 0 {
		if p.allowCustom && strings.TrimSpace(m.editor.Value()) != "" {
			lines = append(lines, muted.Render("  回车将使用自定义项: "+ansi.Truncate(single(strings.TrimSpace(m.editor.Value())), max(1, w-22), "…")))
		} else {
			lines = append(lines, muted.Render("  (无匹配项)"))
		}
		return lines
	}
	sel := min(m.selected, len(opts)-1)
	start := max(0, sel-limit+2)
	for i := start; i < len(opts) && len(lines) < limit; i++ {
		c := opts[i]
		prefix := "  "
		style := muted
		if i == sel {
			prefix = "› "
			style = cyan.Bold(true)
		}
		if c.hint == "" {
			lines = append(lines, style.Render(prefix+single(c.cmd)))
		} else {
			cmdCol := fmt.Sprintf("%-18s", single(c.cmd))
			lines = append(lines, style.Render(prefix+cmdCol)+"  "+muted.Render(single(c.hint)))
		}
	}
	return lines
}

func (p *pickerModal) renderFooter(_ *model, _ int) []string {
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

var curatedModelNames = []string{
	"gpt-5",
	"gpt-5-mini",
	"gpt-4.1",
	"gpt-4o",
	"o3",
	"o4-mini",
	"claude-sonnet-4",
	"deepseek-chat",
	"deepseek-reasoner",
	"qwen3-coder",
	"kimi-k2",
	"glm-4.5",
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
		if current {
			hint = "当前 · " + hint
		}
		list = append(list, choice{cmd: name, hint: hint})
	}
	addModel(m.name, true)
	for _, name := range curatedModelNames {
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
