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
	"github.com/AraceaeDai/e-agent/go/extensions/plugin"
	"github.com/AraceaeDai/e-agent/go/providers/openai"
	"github.com/AraceaeDai/e-agent/go/sdk"
	sdkmodel "github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
	localws "github.com/AraceaeDai/e-agent/go/workspace/local"
)

// Options configures optional initial TUI state when launched from the CLI.
type Options struct {
	Plan        bool
	Stream      bool
	Model       string
	Reasoning   string
	BuildPolicy *policy.Policy
}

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
	files                                  []string
	filesLoaded                            bool
	atDismissed                            string
	width, height                          int
	offset, selected, live                 int
	estimate, window, tokens               int
	cached, reasoning                      int
	busy, expanded, cancelling, ownsPolicy bool
	planMode, useStream                    bool
	reasoningMode                          string
	buildPolicy                            *policy.Policy
	ask                                    *approval
	notice, root, name                     string
}

func Run(a *sdk.Agent, in io.Reader, out io.Writer, local func(string) string) error {
	return RunWithOptions(a, in, out, local, Options{})
}

func RunWithOptions(a *sdk.Agent, in io.Reader, out io.Writer, local func(string) string, opts Options) error {
	m := newModelWithOptions(a, local, opts)
	defer m.close()
	_, err := tea.NewProgram(m, tea.WithInput(in), tea.WithOutput(out)).Run()
	return err
}

func newModel(a *sdk.Agent, local func(string) string) *model {
	return newModelWithOptions(a, local, Options{})
}

func newModelWithOptions(a *sdk.Agent, local func(string) string, opts Options) *model {
	ctx, stop := context.WithCancel(context.Background())
	ed := textarea.New()
	ed.ShowLineNumbers = false
	ed.Prompt = ""
	ed.Placeholder = "输入任务，按 / 选择命令，按 @ 引用文件"
	ed.CharLimit = 0
	name := strings.TrimSpace(opts.Model)
	if name == "" {
		name = strings.TrimSpace(os.Getenv("OPENAI_MODEL"))
	}
	if name == "" {
		name = "未配置模型"
	}
	m := &model{
		agent:         a,
		local:         local,
		ctx:           ctx,
		stop:          stop,
		events:        make(chan tea.Msg, 64),
		editor:        ed,
		histIdx:       -1,
		live:          -1,
		root:          a.Root,
		name:          name,
		useStream:     opts.Stream || a.Stream != nil,
		reasoningMode: opts.Reasoning,
	}
	if a.Policy == nil {
		m.ownsPolicy = true
		if opts.BuildPolicy != nil {
			m.buildPolicy = opts.BuildPolicy
		} else {
			m.buildPolicy = policy.NewPolicy()
		}
		a.Policy = m.buildPolicy
	} else {
		if opts.BuildPolicy != nil {
			m.buildPolicy = opts.BuildPolicy
		} else if !opts.Plan {
			m.buildPolicy = a.Policy
		} else {
			m.buildPolicy = policy.NewPolicy()
		}
	}
	if opts.Plan {
		m.planMode = true
		a.Policy = policy.NewPolicy(policy.PlanModeRules()...)
	}
	m.commands = []choice{
		{"/new", "新建会话"},
		{"/sessions", "切换会话"},
		{"/plan", "只读规划模式"},
		{"/build", "读写构建模式"},
		{"/model ", "切换模型"},
		{"/skills", "查看技能"},
		{"/skill ", "选择技能"},
		{"/compact", "压缩历史"},
		{"/resume ", "按 ID 恢复"},
		{"/help", "操作说明"},
		{"/exit", "退出"},
	}
	pluginCmds := a.Commands()
	var names []string
	for n := range pluginCmds {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		m.commands = append(m.commands, choice{n, "插件"})
	}
	for _, tmpl := range plugin.LoadCommandTemplates(a.Root, nil) {
		if pluginCmds[tmpl.Name] != nil {
			continue
		}
		m.commands = append(m.commands, choice{tmpl.Name, tmpl.Description})
	}
	m.resize(80, 24)
	return m
}

// SetPlanMode toggles read-only plan mode vs build mode while preserving the underlying build policy.
func (m *model) SetPlanMode(plan bool) {
	if plan {
		if !m.planMode && m.agent.Policy != nil {
			m.buildPolicy = m.agent.Policy
		}
		m.planMode = true
		m.agent.Policy = policy.NewPolicy(policy.PlanModeRules()...)
		return
	}
	m.planMode = false
	if m.buildPolicy == nil {
		m.buildPolicy = policy.NewPolicy()
	}
	m.agent.Policy = m.buildPolicy
}

func (m *model) switchModel(name string) {
	cfg := openai.ConfigFromEnv()
	cfg.Model = name
	if m.reasoningMode != "" {
		cfg.Reasoning = m.reasoningMode
	}
	client := openai.NewClient(cfg)
	m.agent.Model = client.Online
	if m.useStream || m.agent.Stream != nil {
		m.agent.Stream = client.Stream
	}
	if os.Getenv("EAGENT_WINDOW") == "" {
		m.agent.Window = sdkmodel.DefaultWindow(name)
		if m.window > 0 {
			m.window = m.agent.Window
		}
	}
	m.name = name
	m.notice = "已切换模型: " + name
	m.add("会话", m.notice)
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

func (m *model) atChoices() []choice {
	if m.busy || m.ask != nil || m.sessions != nil || m.histIdx >= 0 {
		return nil
	}
	s := m.editor.Value()
	if m.atDismissed != "" && s == m.atDismissed {
		return nil
	}
	if strings.HasPrefix(s, "/") && !strings.ContainsAny(s, " \t\r\n") {
		return nil
	}
	_, query, ok := trailingAtToken(s)
	if !ok {
		return nil
	}
	return m.matchWorkspaceFiles(query)
}

func (m *model) isAtMenu() bool {
	return len(m.atChoices()) > 0
}

func (m *model) options() []choice {
	if at := m.atChoices(); len(at) > 0 {
		return at
	}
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
	m.atDismissed = ""
	m.notice = ""
	m.offset = 0
	if s != "/exit" {
		m.recordHistory(s)
	}
	switch s {
	case "/exit":
		return tea.Quit
	case "/help":
		m.add("操作", "/ 打开命令列表   @ 引用文件   Shift+Tab 切换只读规划   ↑↓ 选择/历史   Enter 确认\nAlt+Enter 换行   PgUp/PgDn 翻页   Ctrl+O 工具详情\n运行中 Enter 补充指令，Tab 排队，Esc 取消\n审批时 y 允许一次，a 本会话允许，n/Esc 拒绝，←→ 选择后 Enter 确认")
	case "/plan":
		m.SetPlanMode(true)
		m.notice = "已切换至 Plan 只读模式"
		m.add("会话", m.notice)
	case "/build":
		m.SetPlanMode(false)
		m.notice = "已切换至 Build 读写模式"
		m.add("会话", m.notice)
	case "/model":
		m.notice = "当前模型: " + m.name
		m.add("会话", m.notice)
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
		if strings.HasPrefix(s, "/model ") {
			name := strings.TrimSpace(strings.TrimPrefix(s, "/model "))
			if name == "" {
				m.notice = "当前模型: " + m.name
				m.add("会话", m.notice)
				return nil
			}
			m.switchModel(name)
			return nil
		}
		if !strings.HasPrefix(s, "/") {
			return m.start(s)
		}
		if expanded, ok := expandCommandTemplate(m.agent, s); ok {
			return m.start(expanded)
		}
		if m.local == nil {
			m.add("会话", "unknown command")
			return nil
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
		atOpts := m.atChoices()
		opts := m.options()
		switch k {
		case "shift+tab":
			if !m.busy {
				m.SetPlanMode(!m.planMode)
				if m.planMode {
					m.notice = "已切换至 Plan 只读模式"
				} else {
					m.notice = "已切换至 Build 读写模式"
				}
			}
			return m, nil
		case "esc":
			if len(atOpts) > 0 {
				m.atDismissed = m.editor.Value()
				m.selected = 0
			} else if m.sessions != nil || strings.HasPrefix(m.editor.Value(), "/") {
				m.sessions = nil
				m.editor.Reset()
				m.histIdx = -1
				m.draft = ""
				m.atDismissed = ""
				m.selected = 0
			} else if m.busy {
				m.interrupt()
			} else {
				m.offset = 0
				m.editor.Reset()
				m.histIdx = -1
				m.draft = ""
				m.atDismissed = ""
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
			if len(atOpts) > 0 {
				chosen := atOpts[min(m.selected, len(atOpts)-1)].cmd
				prefix, _, _ := trailingAtToken(m.editor.Value())
				m.selected = 0
				m.atDismissed = ""
				m.editor.SetValue(prefix + chosen + " ")
				m.editor.CursorEnd()
				m.resize(m.width, m.height)
				return m, nil
			}
			s := m.editor.Value()
			if len(opts) > 0 {
				s = opts[min(m.selected, len(opts)-1)].cmd
				m.selected = 0
				if strings.HasSuffix(s, " ") || (k == "tab" && m.sessions == nil) {
					m.editor.SetValue(s)
					m.editor.CursorEnd()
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
		m.atDismissed = ""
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

func expandCommandTemplate(a *sdk.Agent, s string) (string, bool) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "/") {
		return "", false
	}
	cmdName, cmdArgs := s, ""
	if idx := strings.IndexAny(s, " \t\r\n"); idx >= 0 {
		cmdName = s[:idx]
		cmdArgs = strings.TrimSpace(s[idx+1:])
	}
	if cmds := a.Commands(); cmds[s] != nil || cmds[cmdName] != nil {
		return "", false
	}
	for _, tmpl := range plugin.LoadCommandTemplates(a.Root, nil) {
		if tmpl.Name == cmdName {
			return tmpl.Expand(cmdArgs), true
		}
	}
	return "", false
}

const maxWorkspaceFileCandidates = 500

func trailingAtToken(s string) (prefix, query string, ok bool) {
	if s == "" {
		return "", "", false
	}
	idx := strings.LastIndexAny(s, " \t\r\n")
	tok := s[idx+1:]
	if !strings.HasPrefix(tok, "@") {
		return "", "", false
	}
	return s[:idx+1], tok[1:], true
}

func (m *model) workspaceFiles() []string {
	if m.filesLoaded {
		return m.files
	}
	m.filesLoaded = true
	if strings.TrimSpace(m.root) == "" {
		return nil
	}
	raw, err := localws.Dir(m.root).List(m.ctx, "", "", 4)
	if err != nil && raw == "" {
		return nil
	}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasSuffix(line, "/") || strings.HasSuffix(line, " [truncated]") {
			continue
		}
		m.files = append(m.files, line)
		if len(m.files) >= maxWorkspaceFileCandidates {
			break
		}
	}
	return m.files
}

type scoredFile struct {
	path  string
	score int
}

func (m *model) matchWorkspaceFiles(query string) []choice {
	files := m.workspaceFiles()
	if len(files) == 0 {
		return nil
	}
	if query == "" {
		out := make([]choice, len(files))
		for i, f := range files {
			out[i] = choice{cmd: "@" + f}
		}
		return out
	}
	var matched []scoredFile
	for _, f := range files {
		if score, ok := fuzzyScorePath(query, f); ok {
			matched = append(matched, scoredFile{path: f, score: score})
		}
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].score != matched[j].score {
			return matched[i].score > matched[j].score
		}
		return matched[i].path < matched[j].path
	})
	out := make([]choice, len(matched))
	for i, sf := range matched {
		out[i] = choice{cmd: "@" + sf.path}
	}
	return out
}

func fuzzyScorePath(query, path string) (int, bool) {
	q := strings.ToLower(query)
	p := strings.ToLower(path)
	base := p
	if idx := strings.LastIndexByte(p, '/'); idx >= 0 {
		base = p[idx+1:]
	}
	switch {
	case base == q:
		return 1000 - len(p), true
	case strings.HasPrefix(base, q):
		return 800 - len(p), true
	case strings.HasPrefix(p, q):
		return 700 - len(p), true
	case strings.Contains(base, q):
		return 600 - len(p), true
	case strings.Contains(p, q):
		return 500 - len(p), true
	}
	qr := []rune(q)
	pr := []rune(p)
	qi := 0
	bonus := 0
	prevMatch := -2
	for pi, r := range pr {
		if qi < len(qr) && r == qr[qi] {
			if pi == prevMatch+1 {
				bonus += 10
			}
			if pi == 0 || pr[pi-1] == '/' || pr[pi-1] == '_' || pr[pi-1] == '-' || pr[pi-1] == '.' {
				bonus += 15
			}
			prevMatch = pi
			qi++
		}
	}
	if qi == len(qr) {
		return 100 + bonus - len(pr), true
	}
	return 0, false
}
