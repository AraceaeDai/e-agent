// Package tui owns the interactive terminal. Redirected streams use the line CLI.
package tui

import (
	"context"
	"errors"
	"io"
	"os"
	"sort"
	"strings"
	"sync"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
)

type item struct {
	cache                         *renderedItem
	label, body, args, id, detail string
	done                          bool
}
type choice struct{ cmd, hint string }
type model struct {
	agent                                  *sdk.Agent
	local                                  func(string) string
	ctx                                    context.Context
	stop, cancel                           context.CancelFunc
	work                                   sync.WaitGroup
	events                                 chan tea.Msg
	editor                                 textarea.Model
	items                                  []item
	history                                []string
	histIdx                                int
	draft                                  string
	commands, sessions                     []choice
	width, height                          int
	offset, selected, live                 int
	estimate, window, tokens               int
	busy, expanded, cancelling, ownsPolicy bool
	ask                                    *approval
	notice, root, name                     string
}

func Run(a *sdk.Agent, in io.Reader, out io.Writer, local func(string) string) error {
	m := newModel(a, local)
	defer m.close()
	_, err := tea.NewProgram(m, tea.WithInput(in), tea.WithOutput(out)).Run()
	return err
}
func newModel(a *sdk.Agent, local func(string) string) *model {
	ctx, stop := context.WithCancel(context.Background())
	ed := textarea.New()
	ed.ShowLineNumbers = false
	ed.Prompt = ""
	ed.Placeholder = "输入任务，或按 / 选择命令"
	ed.CharLimit = 0
	m := &model{agent: a, local: local, ctx: ctx, stop: stop, events: make(chan tea.Msg, 64), editor: ed, histIdx: -1, live: -1, root: a.Root, name: os.Getenv("OPENAI_MODEL")}
	if a.Policy == nil {
		a.Policy = policy.NewPolicy()
		m.ownsPolicy = true
	}
	if m.name == "" {
		m.name = "未配置模型"
	}
	m.commands = []choice{{"/new", "新建会话"}, {"/sessions", "切换会话"}, {"/skills", "查看技能"}, {"/skill ", "选择技能"}, {"/compact", "压缩历史"}, {"/resume ", "按 ID 恢复"}, {"/help", "操作说明"}, {"/exit", "退出"}}
	var names []string
	for n := range a.Commands() {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		m.commands = append(m.commands, choice{n, "插件"})
	}
	m.resize(80, 24)
	return m
}
func (m *model) resize(w, h int) {
	m.width = max(1, w)
	m.height = max(1, h)
	m.editor.SetWidth(max(2, w-6))
	rows := 0
	for _, line := range strings.Split(m.editor.Value(), "\n") {
		rows += max(1, (lipgloss.Width(line)+max(1, w-7))/max(1, w-6))
	}
	m.editor.SetHeight(min(4, max(1, h-9), max(1, rows)))
}
func (m *model) Init() tea.Cmd          { return m.editor.Focus() }
func (m *model) add(label, body string) { m.items = append(m.items, item{label: label, body: body}) }
func (m *model) options() []choice {
	if m.histIdx >= 0 && m.sessions == nil {
		return nil
	}
	s := m.editor.Value()
	list := m.sessions
	if list == nil {
		if !strings.HasPrefix(s, "/") || strings.ContainsAny(s, " \n") {
			return nil
		}
		list = m.commands
		if m.busy {
			list = []choice{{"/steer ", "补充指令"}, {"/follow ", "排队执行"}, {"/cancel", "取消任务"}}
		}
	}
	var out []choice
	for _, c := range list {
		if strings.Contains(strings.ToLower(c.cmd+" "+c.hint), strings.ToLower(s)) {
			out = append(out, c)
		}
	}
	return out
}
func (m *model) submit(s string, follow bool) tea.Cmd {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	raw := s
	if m.busy {
		if s == "/cancel" {
			m.editor.Reset()
			m.histIdx = -1
			m.draft = ""
			m.interrupt()
			return nil
		}
		if strings.HasPrefix(s, "/follow ") {
			follow = true
			s = strings.TrimPrefix(s, "/follow ")
		} else if strings.HasPrefix(s, "/steer ") {
			s = strings.TrimPrefix(s, "/steer ")
		} else if strings.HasPrefix(s, "/") {
			m.notice = "运行中可用 /steer、/follow、/cancel"
			return nil
		}
		if m.queue(s, follow) {
			m.recordHistory(raw)
		}
		return nil
	}
	m.editor.Reset()
	m.sessions = nil
	m.notice = ""
	m.offset = 0
	if s != "/exit" {
		m.recordHistory(s)
	}
	switch s {
	case "/exit":
		return tea.Quit
	case "/help":
		m.add("操作", "/ 打开命令列表   ↑↓ 选择/历史   Enter 确认\nAlt+Enter 换行   PgUp/PgDn 翻页   Ctrl+O 工具详情\n运行中 Enter 补充指令，Tab 排队，Esc 取消\n审批时 y 允许一次，a 本会话允许，n/Esc 拒绝，←→ 选择后 Enter 确认")
	case "/sessions":
		xs, err := session.ListSummaries(m.agent.Dir, m.agent.Root)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			m.notice = err.Error()
			return nil
		}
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
			m.sessions = append(m.sessions, choice{"/resume " + x.ID, hint})
		}
		if len(m.sessions) == 0 {
			m.notice = "暂无已保存的会话"
		}
	case "/compact":
		return m.start(s)
	default:
		if !strings.HasPrefix(s, "/") {
			return m.start(s)
		}
		result := m.local(s)
		if (s == "/new" && result == m.agent.ID) || strings.HasPrefix(result, "resumed ") {
			m.restore()
		}
		m.add("会话", result)
	}
	return nil
}

func (m *model) recordHistory(s string) {
	if s != "" && (len(m.history) == 0 || m.history[len(m.history)-1] != s) {
		m.history = append(m.history, s)
	}
	m.histIdx = -1
	m.draft = ""
}

func (m *model) historyUp() {
	if len(m.history) == 0 {
		return
	}
	if m.histIdx == -1 {
		m.draft = m.editor.Value()
		m.histIdx = len(m.history) - 1
	} else if m.histIdx > 0 {
		m.histIdx--
	}
	m.editor.SetValue(m.history[m.histIdx])
	m.editor.CursorEnd()
	m.resize(m.width, m.height)
}

func (m *model) historyDown() {
	if m.histIdx == -1 {
		return
	}
	if m.histIdx < len(m.history)-1 {
		m.histIdx++
		m.editor.SetValue(m.history[m.histIdx])
	} else {
		m.histIdx = -1
		m.editor.SetValue(m.draft)
		m.draft = ""
	}
	m.editor.CursorEnd()
	m.resize(m.width, m.height)
}
func (m *model) interrupt() {
	if m.busy {
		m.cancelling = true
		m.cancel()
		m.ask = nil
		m.notice = "正在取消"
	}
}
func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(v.Width, v.Height)
		return m, nil
	case sdk.Event:
		m.receive(v)
		return m, m.wait()
	case *approval:
		if !m.cancelling {
			m.ask = v
			m.offset = 0
		}
		return m, m.wait()
	case finished:
		m.cancelling = false
		m.finish(v)
		return m, nil
	case tea.MouseWheelMsg:
		if v.Button == tea.MouseWheelUp {
			m.scroll(-3)
		} else if v.Button == tea.MouseWheelDown {
			m.scroll(3)
		}
		return m, nil
	case tea.KeyPressMsg:
		k := v.String()
		switch k {
		case "ctrl+c":
			if m.busy {
				m.interrupt()
				return m, nil
			}
			return m, tea.Quit
		case "pgup":
			m.scroll(-max(1, m.height-10))
			return m, nil
		case "pgdown":
			m.scroll(max(1, m.height-10))
			return m, nil
		}
		if q := m.ask; q != nil {
			canAllow := m.width >= 24 && m.height >= 6
			finishAsk := func(dec sdk.ApprovalDecision) {
				if !canAllow {
					dec = sdk.Deny
				}
				q.reply <- dec
				m.ask = nil
				m.offset = 0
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
			return m, nil
		}
		opts := m.options()
		switch k {
		case "esc":
			if m.sessions != nil || strings.HasPrefix(m.editor.Value(), "/") {
				m.sessions = nil
				m.editor.Reset()
				m.histIdx = -1
				m.draft = ""
				m.selected = 0
			} else if m.busy {
				m.interrupt()
			} else {
				m.offset = 0
				m.editor.Reset()
				m.histIdx = -1
				m.draft = ""
			}
			return m, nil
		case "ctrl+o":
			m.expanded = !m.expanded
			return m, nil
		case "ctrl+p":
			if m.editor.Value() == "" {
				m.editor.SetValue("/")
			}
			return m, nil
		case "up", "down":
			if len(opts) > 0 {
				d := 1
				if k == "up" {
					d = -1
				}
				m.selected = (m.selected + d + len(opts)) % len(opts)
				return m, nil
			}
			if k == "up" && m.editor.Line() == 0 {
				m.historyUp()
				return m, nil
			}
			if k == "down" && m.editor.Line() >= m.editor.LineCount()-1 {
				m.historyDown()
				return m, nil
			}
		case "alt+enter", "ctrl+j":
			m.editor.InsertString("\n")
			m.resize(m.width, m.height)
			return m, nil
		case "enter", "tab":
			s := m.editor.Value()
			if len(opts) > 0 {
				s = opts[min(m.selected, len(opts)-1)].cmd
				m.selected = 0
				if strings.HasSuffix(s, " ") || (k == "tab" && m.sessions == nil) {
					m.editor.SetValue(s)
					return m, nil
				}
			} else if m.sessions != nil {
				return m, nil
			}
			cmd := m.submit(s, k == "tab")
			m.resize(m.width, m.height)
			return m, cmd
		}
		m.selected = 0
	}
	if m.ask != nil {
		return m, nil
	}
	before := m.editor.Value()
	var cmd tea.Cmd
	m.editor, cmd = m.editor.Update(msg)
	if m.editor.Value() != before {
		m.histIdx = -1
		m.draft = ""
	}
	m.resize(m.width, m.height)
	return m, cmd
}
func (m *model) scroll(n int) {
	if m.ask != nil {
		m.offset = max(0, m.offset+n)
	} else {
		m.offset = max(0, m.offset-n)
	}
}

var approvalOrder = []sdk.ApprovalDecision{sdk.AllowOnce, sdk.AllowSession, sdk.Deny}

func moveApprovalChoice(cur sdk.ApprovalDecision, delta int) sdk.ApprovalDecision {
	idx := len(approvalOrder) - 1
	for i, d := range approvalOrder {
		if d == cur {
			idx = i
			break
		}
	}
	next := idx + delta
	if next < 0 {
		next = 0
	}
	if next >= len(approvalOrder) {
		next = len(approvalOrder) - 1
	}
	return approvalOrder[next]
}
