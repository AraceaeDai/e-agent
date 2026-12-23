// Package tui owns the interactive terminal. Redirected streams use the line CLI.
package tui

import (
	"context"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/AraceaeDai/e-agent/go/extensions/plugin"
	"github.com/AraceaeDai/e-agent/go/internal/attachment"
	"github.com/AraceaeDai/e-agent/go/internal/models"
	"github.com/AraceaeDai/e-agent/go/internal/review"
	"github.com/AraceaeDai/e-agent/go/providers/codex"
	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
	localws "github.com/AraceaeDai/e-agent/go/workspace/local"
)

// Options configures optional initial TUI state when launched from the CLI.
type Options struct {
	Project     *review.Project
	Plan        bool
	Stream      bool
	Inline      bool
	Model       string
	Reasoning   string
	Selection   *models.State
	Version     string
	BuildPolicy *policy.Policy
}

type choice struct{ cmd, hint string }

type loginResult struct{ err error }

type tickMsg time.Time

type model struct {
	project                                *review.Project
	agent                                  *sdk.Agent
	local                                  func(string) string
	ctx                                    context.Context
	stop, cancel                           context.CancelFunc
	work                                   sync.WaitGroup
	events                                 chan tea.Msg
	editor                                 textarea.Model
	clips                                  attachment.Clipboard
	clipID                                 int
	items                                  []item
	history                                []string
	histIdx                                int
	draft                                  string
	commands, sessions                     []choice
	files                                  []string
	filesLoaded                            bool
	atDismissed                            string
	width, height                          int
	offset, selected, live, liveReasoning  int
	estimate, window, tokens               int
	cached, reasoning                      int
	busy, expanded, cancelling, ownsPolicy bool
	planMode                               bool
	selection                              *models.State
	inline, transcriptOverlay              bool
	pendingInlineFlush                     bool
	flushedCount                           int
	busySince                              time.Time
	runningSessionID                       string
	tickFrame                              int
	statusStage                            string
	pendingQueue                           []queuedEntry
	pane                                   bottomPane
	reasoningMode                          string
	buildPolicy                            *policy.Policy
	ask                                    *approval
	notice, root, name                     string
	version                                string
	uiCfg                                  UIConfig
	gitState                               gitStatus
	runtimeInfo                            *runtimeInfo
	gitRefreshing                          bool
	lastGitRefresh                         time.Time
	gitDirtyAfterTool                      bool
	telemetry                              telemetryTracker
	sessionUsage                           sessionUsage
	lastDoneDuration                       time.Duration
	telemetryNotice                        string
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

func codexEditorStylesWithCursor(style CursorStyle) textarea.Styles {
	clean := lipgloss.NewStyle()
	placeholder := lipgloss.NewStyle().Foreground(lipgloss.Color("#7F849C"))
	state := textarea.StyleState{
		Base:             clean,
		CursorLine:       clean,
		CursorLineNumber: clean,
		EndOfBuffer:      clean,
		LineNumber:       clean,
		Placeholder:      placeholder,
		Prompt:           clean,
		Text:             clean,
	}
	shape := tea.CursorBar
	blink := true
	switch style {
	case CursorStyleBlock:
		shape = tea.CursorBlock
		blink = false
	case CursorStyleUnderline:
		shape = tea.CursorUnderline
		blink = true
	}
	return textarea.Styles{
		Focused: state,
		Blurred: state,
		Cursor: textarea.CursorStyle{
			Color: lipgloss.Color("#F5E0DC"),
			Shape: shape,
			Blink: blink,
		},
	}
}

func (m *model) applyEditorCursorStyle() {
	m.editor.SetStyles(codexEditorStylesWithCursor(m.uiCfg.CursorStyle))
}

func newModel(a *sdk.Agent, local func(string) string) *model {
	return newModelWithOptions(a, local, Options{})
}

func newModelWithOptions(a *sdk.Agent, local func(string) string, opts Options) *model {
	ctx, stop := context.WithCancel(context.Background())
	uiCfg, cfgWarn := loadUIConfig()
	ed := textarea.New()
	ed.ShowLineNumbers = false
	ed.Prompt = ""
	ed.Placeholder = "Ask anything"
	ed.CharLimit = 0
	ed.SetVirtualCursor(false)
	ed.SetStyles(codexEditorStylesWithCursor(uiCfg.CursorStyle))
	name := strings.TrimSpace(opts.Model)
	if opts.Selection != nil {
		name = opts.Selection.Actual()
		opts.Reasoning = opts.Selection.Level
	}
	if name == "" {
		name = strings.TrimSpace(os.Getenv("OPENAI_MODEL"))
	}
	if opts.Selection == nil {
		opts.Selection = &models.State{Name: name, Level: opts.Reasoning, Stream: opts.Stream || a.Stream != nil}
	}
	if name == "" {
		name = "未配置模型"
	}
	ver := strings.TrimSpace(opts.Version)
	if ver == "" {
		ver = "dev"
	}
	m := &model{
		project:       opts.Project,
		agent:         a,
		local:         local,
		ctx:           ctx,
		stop:          stop,
		events:        make(chan tea.Msg, 64),
		editor:        ed,
		histIdx:       -1,
		live:          -1,
		liveReasoning: -1,
		root:          a.Root,
		name:          name,
		version:       ver,
		uiCfg:         uiCfg,
		notice:        cfgWarn,
		selection:     opts.Selection,
		inline:        opts.Inline,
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
		a.Policy = m.project.Policy(policy.PlanModeRules()...)
	}
	m.loadCommands()
	m.restore()
	m.resize(80, 24)
	return m
}

func (m *model) loadCommands() {
	a := m.agent
	m.commands = []choice{
		{"/new", "新建会话"},
		{"/sessions", "切换会话"},
		{"/continue", "继续当前项目最近会话"},
		{"/tree", "浏览并切换会话分支"},
		{"/fork", "从历史提问创建独立会话"},
		{"/clone", "复制当前分支到新会话"},
		{"/name", "查看名称，后接名称可重命名"},
		{"/export", "导出 HTML 或 JSONL"},
		{"/import ", "从 JSONL 导入新会话"},
		{"/copy", "复制最后一条助手回复"},
		{"/reload", "重载技能、模板、界面和 MCP"},
		{"/cost", "查看会话费用和各模型用量"},
		{"/plan", "只读规划模式"},
		{"/build", "读写构建模式"},
		{"/trust", "查看项目信任与 AI 审批状态"},
		{"/trust on", "信任项目，AI 逐次审批，可用 /reload 加载项目 MCP"},
		{"/trust off", "撤销项目信任，恢复手动审批"},
		{"/login", "登录 ChatGPT 订阅并切换模型"},
		{"/login --device-auth", "使用设备码登录 ChatGPT"},
		{"/model ", "切换模型"},
		{"/thinking", "选择推理强度 · Ctrl+R 循环切换"},
		{"/reasoning", "选择推理强度 · /thinking 别名"},
		{"/skills", "选择技能"},
		{"/skill ", "启用技能"},
		{"/compact", "压缩历史"},
		{"/inline", "内联滚动模式"},
		{"/fullscreen", "全屏视图模式"},
		{"/ui", "界面与底栏设置"},
		{"/open-tui", "打开界面设置"},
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
}

func tickCmd(busy bool) tea.Cmd {
	d := 300 * time.Millisecond
	if busy {
		d = 120 * time.Millisecond
	}
	return tea.Tick(d, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// SetPlanMode toggles read-only plan mode vs build mode while preserving the underlying build policy.
func (m *model) SetPlanMode(plan bool) {
	if plan {
		if !m.planMode && m.agent.Policy != nil {
			m.buildPolicy = m.agent.Policy
		}
		m.planMode = true
		m.agent.Policy = m.project.Policy(policy.PlanModeRules()...)
		return
	}
	m.planMode = false
	if m.buildPolicy == nil {
		m.buildPolicy = policy.NewPolicy()
	}
	m.agent.Policy = m.buildPolicy
}

func (m *model) switchModel(name string) {
	err := m.selection.Switch(m.agent, name)
	m.syncModel()
	if err != nil {
		m.add("错误", err.Error())
		return
	}
	m.notice = "已切换模型: " + m.name
	m.add("会话", m.notice)
}

func (m *model) useFramedEditor() bool {
	return m.width >= 28
}

func (m *model) resize(w, h int) {
	m.width = max(1, w)
	m.height = max(1, h)
	inner := max(2, w-6)
	if m.useFramedEditor() {
		inner = max(2, w-10)
	}
	m.editor.SetWidth(inner)
	rows := 0
	for _, line := range strings.Split(m.editor.Value(), "\n") {
		rows += max(1, (lipgloss.Width(line)+max(1, inner-1))/inner)
	}
	m.editor.SetHeight(min(4, max(1, h-9), max(1, rows)))
}

func (m *model) Init() tea.Cmd {
	return tea.Batch(m.editor.Focus(), tickCmd(false), m.refreshGitCmd(), m.detectRuntimeCmd(), m.flushInlineCmd())
}

func (m *model) add(label, body string) {
	m.items = append(m.items, item{kind: cellMessage, label: label, body: body, done: true})
}

func (m *model) addLive(kind cellKind, label, parentID string) int {
	m.items = append(m.items, item{kind: kind, label: label, parentID: parentID, done: false})
	return len(m.items) - 1
}

func (m *model) atChoices() []choice {
	if m.busy || m.ask != nil || m.sessions != nil || !m.pane.empty() || m.histIdx >= 0 {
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
	if pm, ok := m.pane.top().(*pickerModal); ok {
		return pm.filtered(m.editor.Value())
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
			m.clips = nil
			m.editor.Reset()
			m.histIdx = -1
			m.draft = ""
			m.interrupt()
			return nil
		}
		if strings.HasPrefix(s, "!") {
			m.notice = "请等当前任务结束后再执行本地命令"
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
	defer func() {
		if m.editor.Value() == "" {
			m.clips = nil
		}
	}()
	m.editor.Reset()
	m.sessions = nil
	m.pane.clear()
	m.atDismissed = ""
	m.notice = ""
	m.offset = 0
	if s != "/exit" && !strings.HasPrefix(s, "!!") {
		m.recordHistory(s)
	}
	switch s {
	case "/exit":
		return tea.Quit
	case "/help":
		m.add("操作", "/tree 切换分支   /fork 从提问分叉   /clone 复制   /name 命名   /continue 继续最近会话\n/export 导出   /import 导入   /copy 复制回复   /reload 重新加载\n!命令 将结果加入上下文   !!命令 仅本地显示\n/ 打开命令列表   @ 引用文件或附加图片   Windows Ctrl+V / Alt+V 粘贴截图\nShift+Tab 切换只读规划   ↑↓ 选择/历史   Enter 确认\nAlt+Enter 换行   PgUp/PgDn 翻页   Ctrl+O 展开工具与思考   Ctrl+T 内联全屏记录\n/ui（或 /open-tui）打开界面与底栏设置   /login 登录 ChatGPT 订阅   /model 选择模型   /model --refresh 刷新列表   /cost 查看费用\n/thinking 调整推理强度   Ctrl+R 循环   选择器内 Ctrl+S 保存默认值   /skills 选择技能\n/inline 与 /fullscreen 切换视口   运行中 Enter 补充指令，Tab 排队，Esc 取消\n/trust 查看状态，/trust on 信任项目并启用 AI 逐次审批，/trust off 撤销\n审批时 y 允许一次，a 本会话允许（仅手动模式），n/Esc 拒绝，←→ 选择后 Enter 确认")
		return m.flushInlineCmd()
	case "/ui", "/open-tui":
		openSettingsModal(m)
		return nil
	case "/plan":
		m.SetPlanMode(true)
		m.notice = "已切换至 Plan 只读模式"
		m.add("会话", m.notice)
		return m.flushInlineCmd()
	case "/build":
		m.SetPlanMode(false)
		m.notice = "已切换至 Build 读写模式"
		m.add("会话", m.notice)
		return m.flushInlineCmd()
	case "/login", "/login chatgpt", "/login --device-auth":
		args := []string{"login"}
		if s == "/login --device-auth" {
			args = append(args, "--device-auth")
		}
		cmd, err := codex.Command(m.ctx, args...)
		if err != nil {
			m.add("错误", err.Error())
			return m.flushInlineCmd()
		}
		return tea.ExecProcess(cmd, func(err error) tea.Msg { return loginResult{err} })
	case "/model", "/model --refresh":
		openModelPicker(m)
		return m.fetchCatalog(s == "/model --refresh")
	case "/skills":
		openSkillsPicker(m)
		return nil
	case "/tree", "/fork":
		openTreePicker(m, s)
		return nil
	case "/sessions":
		openSessionsPicker(m)
		return nil
	case "/inline":
		return m.setInline(true)
	case "/fullscreen":
		return m.setInline(false)
	case "/compact":
		return m.start(s)
	default:
		if models.IsThinking(s) {
			level, save := models.ThinkingArgs(s)
			if level == "" && !save {
				return m.openThinkingPicker()
			}
			if level == "" {
				level = m.selection.Level
			}
			return m.setThinking(level, save)
		}
		if strings.HasPrefix(s, "/model ") {
			name := strings.TrimSpace(strings.TrimPrefix(s, "/model "))
			if name == "" {
				openModelPicker(m)
				return nil
			}
			m.switchModel(name)
			return m.flushInlineCmd()
		}
		if !strings.HasPrefix(s, "/") {
			return m.start(s)
		}
		if expanded, ok := expandCommandTemplate(m.agent, s); ok {
			return m.startTurn(s, expanded, false)
		}
		if m.local == nil {
			m.add("会话", "unknown command")
			return m.flushInlineCmd()
		}
		draft := treeDraft(m, s)
		result := m.local(s)
		if s == "/reload" {
			m.buildPolicy.ResetSession()
			m.loadCommands()
			m.files, m.filesLoaded = nil, false
			var warning string
			m.uiCfg, warning = loadUIConfig()
			m.applyEditorCursorStyle()
			m.resize(m.width, m.height)
			if warning != "" {
				result += "\n" + warning
			}
		}
		if s == "/trust on" || s == "/trust off" {
			m.buildPolicy.ResetSession()
		}
		if (s == "/new" && result == m.agent.ID) || strings.HasPrefix(result, "resumed ") {
			m.buildPolicy.ResetSession()
			m.syncModel()
			m.restore()
			if draft != nil {
				text, clips := attachment.RestoreDraft(*draft, &m.clipID)
				m.clips = clips
				if strings.HasPrefix(text, "!") || strings.HasPrefix(text, "/") {
					text = "原提问 " + text
				}
				m.editor.SetValue(clean(text))
				m.editor.CursorEnd()
				m.resize(m.width, m.height)
			}
		}
		m.add("会话", result)
		return m.flushInlineCmd()
	}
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
		m.statusStage = "正在取消"
		m.notice = "正在取消"
	}
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case catalogResult:
		if !m.busy && m.pane.top() == v.picker && v.picker != nil {
			opts := v.picker.filtered(m.editor.Value())
			selected := ""
			if m.selected >= 0 && m.selected < len(opts) {
				selected = opts[m.selected].cmd
			}
			err := m.selection.ApplyCatalog(m.agent, v.state)
			m.syncModel()
			openModelPicker(m)
			if err != nil {
				m.notice = err.Error()
			}
			for i, c := range m.pane.top().(*pickerModal).filtered(m.editor.Value()) {
				if c.cmd == selected {
					m.selected = i
					break
				}
			}
			m.resize(m.width, m.height)
		}
		return m, nil
	case loginResult:
		if v.err != nil {
			m.add("错误", "ChatGPT 登录失败，未切换模型")
		} else {
			m.selection.LoadCatalog(m.ctx)
			m.switchModel("chatgpt/auto")
		}
		return m, m.flushInlineCmd()
	case tea.WindowSizeMsg:
		m.resize(v.Width, v.Height)
		return m, nil
	case tickMsg:
		if m.busy {
			m.tickFrame = (m.tickFrame + 1) % len(spinnerFrames)
		}
		if m.pendingInlineFlush && m.inline && !m.transcriptOverlay {
			m.pendingInlineFlush = false
			if f := m.flushInlineCmd(); f != nil {
				return m, tea.Batch(tickCmd(m.busy), f)
			}
		}
		return m, tickCmd(m.busy)
	case gitStatusMsg:
		m.gitRefreshing = false
		m.gitState = v.status
		if m.busy {
			return m, m.wait()
		}
		return m, nil
	case runtimeInfoMsg:
		m.runtimeInfo = v.info
		if m.busy {
			return m, m.wait()
		}
		return m, nil
	case flushInlineMsg:
		m.pendingInlineFlush = false
		return m, m.flushInlineCmd()
	case sdk.Event:
		m.receive(v)
		if v.Kind == sdk.ToolResult && m.gitDirtyAfterTool {
			m.maybeScheduleGitRefresh()
		}
		if f := m.flushInlineCmd(); f != nil {
			return m, tea.Batch(f, m.wait())
		}
		return m, m.wait()
	case *approval:
		if !m.cancelling {
			m.ask = v
			m.offset = 0
			m.statusStage = "等待审批"
		}
		return m, m.wait()
	case finished:
		m.cancelling = false
		m.finish(v)
		var cmds []tea.Cmd
		if f := m.flushInlineCmd(); f != nil {
			cmds = append(cmds, f)
		}
		if m.gitDirtyAfterTool {
			m.gitDirtyAfterTool = false
			if g := m.refreshGitCmd(); g != nil {
				cmds = append(cmds, g)
			}
		}
		return m, tea.Batch(cmds...)
	case tea.MouseWheelMsg:
		if !m.inline || m.transcriptOverlay || m.ask != nil {
			if v.Button == tea.MouseWheelUp {
				m.scroll(-3)
			} else if v.Button == tea.MouseWheelDown {
				m.scroll(3)
			}
		}
		return m, nil
	case pastedImage:
		if _, pending := m.clips[v.marker]; !pending {
			return m, nil
		}
		if v.err != nil {
			delete(m.clips, v.marker)
			m.notice = v.err.Error()
		} else {
			m.clips[v.marker] = v.part
			m.notice = v.marker + " 已就绪"
		}
		return m, nil
	case tea.PasteMsg:
		if m.inline && m.transcriptOverlay {
			return m, nil
		}
		if modal := m.activeModal(); modal != nil {
			if modal.handlePaste(m, v.Content) == modalHandled {
				m.resize(m.width, m.height)
				return m, nil
			}
		}
		pasted := strings.ReplaceAll(v.Content, "\r\n", "\n")
		pasted = strings.ReplaceAll(pasted, "\r", "\n")
		pasted = clean(pasted)
		if pasted != "" {
			m.editor.InsertString(pasted)
			m.histIdx = -1
			m.draft = ""
			m.atDismissed = ""
			m.selected = 0
			m.resize(m.width, m.height)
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
		case "ctrl+t":
			if m.inline {
				m.transcriptOverlay = !m.transcriptOverlay
				m.offset = 0
				if !m.transcriptOverlay {
					return m, m.flushInlineCmd()
				}
				return m, nil
			}
			m.notice = "当前为全屏模式（PgUp/PgDn 可回看，/inline 可切换内联滚动）"
			return m, nil
		case "pgup":
			if !m.inline || m.transcriptOverlay || m.ask != nil {
				m.scroll(-max(1, m.height-10))
			}
			return m, nil
		case "pgdown":
			if !m.inline || m.transcriptOverlay || m.ask != nil {
				m.scroll(max(1, m.height-10))
			}
			return m, nil
		}

		// Tier 0: Full-screen transcript overlay in inline mode.
		if m.inline && m.transcriptOverlay {
			switch k {
			case "esc":
				m.transcriptOverlay = false
				m.offset = 0
				return m, m.flushInlineCmd()
			case "up":
				m.scroll(-1)
			case "down":
				m.scroll(1)
			case "ctrl+o":
				m.expanded = !m.expanded
			}
			return m, nil
		}

		// Tier 1: Active modal view (approval takes highest priority above BottomPane stack).
		if modal := m.activeModal(); modal != nil {
			res, cmd := modal.handleKey(m, k, v)
			switch res {
			case modalHandled:
				return m, cmd
			case modalClose:
				if m.pane.top() == modal {
					m.pane.pop()
				}
				m.resize(m.width, m.height)
				return m, cmd
			}
			// modalPass falls through to editor filtering below without triggering Tier 2 shortcuts.
			m.selected = 0
			before := m.editor.Value()
			var edCmd tea.Cmd
			m.editor, edCmd = m.editor.Update(msg)
			if m.editor.Value() != before {
				m.histIdx = -1
				m.draft = ""
				m.atDismissed = ""
			}
			m.resize(m.width, m.height)
			return m, edCmd
		}

		// Tier 2: Inline composer popups (@ files, / commands, or direct sessions fallback).
		atOpts := m.atChoices()
		opts := m.options()
		switch k {
		case "ctrl+v", "alt+v":
			if cmd := m.pasteImage(); cmd != nil {
				return m, cmd
			}
			if k == "alt+v" {
				m.notice = "未检测到剪贴板图片，可用 @文件名 附加项目图片"
				return m, nil
			}
		case "ctrl+r":
			if m.busy {
				return m, nil
			}
			return m, m.thinkingResult(m.selection.Cycle(m.agent), false)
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
				m.clips = nil
				m.editor.Reset()
				m.histIdx = -1
				m.draft = ""
				m.atDismissed = ""
				m.selected = 0
			} else if m.busy {
				m.interrupt()
			} else {
				m.offset = 0
				m.clips = nil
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
				if path := strings.TrimPrefix(chosen, "@"); attachment.IsImage(path) && strings.ContainsAny(path, " \t") {
					chosen = "@\"" + path + "\""
				}
				m.editor.SetValue(prefix + chosen + " ")
				m.editor.CursorEnd()
				m.resize(m.width, m.height)
				return m, nil
			}
			s := m.editor.Value()
			if len(opts) > 0 {
				s = opts[min(m.selected, len(opts)-1)].cmd
				m.selected = 0
				if k == "enter" && s == "/model " && m.editor.Value() == "/model" {
					s = "/model"
				}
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

	// Tier 3: Editor fallback.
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
