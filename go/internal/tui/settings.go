package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type settingsTab int

const (
	tabGeneral settingsTab = iota
	tabAppearance
	tabFooter
	tabTelemetry
)

var settingsTabTitles = []string{"常规", "外观", "底栏", "运行统计"}

type settingRow struct {
	isHeader bool
	label    string
	value    func(cfg *UIConfig) string
	toggle   func(m *model) tea.Cmd
}

func boolLabel(v bool) string {
	if v {
		return "开启"
	}
	return "关闭"
}

func settingsRowsForTab(tab settingsTab) []settingRow {
	switch tab {
	case tabGeneral:
		return []settingRow{
			{isHeader: true, label: "界面"},
			{
				label: "品牌顶部栏",
				value: func(c *UIConfig) string { return boolLabel(c.Header) },
				toggle: func(m *model) tea.Cmd {
					m.uiCfg.Header = !m.uiCfg.Header
					return nil
				},
			},
			{
				label: "底栏嵌入边框",
				value: func(c *UIConfig) string { return boolLabel(c.InlineFooter) },
				toggle: func(m *model) tea.Cmd {
					m.uiCfg.InlineFooter = !m.uiCfg.InlineFooter
					return nil
				},
			},
			{isHeader: true, label: "消息与工具"},
			{
				label: "思考预览",
				value: func(c *UIConfig) string {
					switch c.ThinkingPeekLines {
					case 0:
						return "关闭"
					case 2:
						return "2 行"
					default:
						return "1 行"
					}
				},
				toggle: func(m *model) tea.Cmd {
					m.uiCfg.ThinkingPeekLines = (m.uiCfg.ThinkingPeekLines + 1) % 3
					invalidateItemCaches(m.items)
					return nil
				},
			},
			{
				label: "工具视图样式",
				value: func(c *UIConfig) string {
					if c.ToolView == ToolViewClassic {
						return "经典"
					}
					return "紧凑"
				},
				toggle: func(m *model) tea.Cmd {
					if m.uiCfg.ToolView == ToolViewClassic {
						m.uiCfg.ToolView = ToolViewCompact
					} else {
						m.uiCfg.ToolView = ToolViewClassic
					}
					invalidateItemCaches(m.items)
					return nil
				},
			},
		}
	case tabAppearance:
		return []settingRow{
			{isHeader: true, label: "图标"},
			{
				label: "图标模式",
				value: func(c *UIConfig) string {
					switch c.IconMode {
					case IconModeAuto:
						return "auto"
					case IconModeNerd:
						return "nerd"
					case IconModeASCII:
						return "ascii"
					default:
						return "unicode"
					}
				},
				toggle: func(m *model) tea.Cmd {
					order := []IconMode{IconModeUnicode, IconModeAuto, IconModeNerd, IconModeASCII}
					next := IconModeUnicode
					for i, mode := range order {
						if mode == m.uiCfg.IconMode {
							next = order[(i+1)%len(order)]
							break
						}
					}
					m.uiCfg.IconMode = next
					invalidateItemCaches(m.items)
					return nil
				},
			},
			{
				label: "Nerd 图标后加空格",
				value: func(c *UIConfig) string { return boolLabel(c.FooterSegments.NerdIconSpacing) },
				toggle: func(m *model) tea.Cmd {
					m.uiCfg.FooterSegments.NerdIconSpacing = !m.uiCfg.FooterSegments.NerdIconSpacing
					return nil
				},
			},
			{isHeader: true, label: "输入框"},
			{
				label: "光标样式",
				value: func(c *UIConfig) string {
					switch c.CursorStyle {
					case CursorStyleBlock:
						return "块状 (block)"
					case CursorStyleUnderline:
						return "下划线 (underline)"
					default:
						return "竖线 (bar)"
					}
				},
				toggle: func(m *model) tea.Cmd {
					order := []CursorStyle{CursorStyleBar, CursorStyleBlock, CursorStyleUnderline}
					next := CursorStyleBar
					for i, s := range order {
						if s == m.uiCfg.CursorStyle {
							next = order[(i+1)%len(order)]
							break
						}
					}
					m.uiCfg.CursorStyle = next
					m.applyEditorCursorStyle()
					return nil
				},
			},
		}
	case tabFooter:
		return []settingRow{
			{isHeader: true, label: "基础"},
			{
				label: "当前目录",
				value: func(c *UIConfig) string { return boolLabel(c.FooterSegments.Cwd) },
				toggle: func(m *model) tea.Cmd {
					m.uiCfg.FooterSegments.Cwd = !m.uiCfg.FooterSegments.Cwd
					return nil
				},
			},
			{
				label: "目录格式",
				value: func(c *UIConfig) string {
					switch c.FooterCwdFormat {
					case CwdFormatBasename:
						return "仅目录名"
					case CwdFormatFull:
						return "绝对路径"
					default:
						return "~ 相对路径"
					}
				},
				toggle: func(m *model) tea.Cmd {
					order := []CwdFormat{CwdFormatRelative, CwdFormatBasename, CwdFormatFull}
					next := CwdFormatRelative
					for i, f := range order {
						if f == m.uiCfg.FooterCwdFormat {
							next = order[(i+1)%len(order)]
							break
						}
					}
					m.uiCfg.FooterCwdFormat = next
					return nil
				},
			},
			{
				label: "主机名",
				value: func(c *UIConfig) string { return boolLabel(c.FooterSegments.Hostname) },
				toggle: func(m *model) tea.Cmd {
					m.uiCfg.FooterSegments.Hostname = !m.uiCfg.FooterSegments.Hostname
					return nil
				},
			},
			{
				label: "会话 ID",
				value: func(c *UIConfig) string { return boolLabel(c.FooterSegments.SessionID) },
				toggle: func(m *model) tea.Cmd {
					m.uiCfg.FooterSegments.SessionID = !m.uiCfg.FooterSegments.SessionID
					return nil
				},
			},
			{isHeader: true, label: "Git"},
			{
				label: "Git 分支",
				value: func(c *UIConfig) string { return boolLabel(c.FooterSegments.GitBranch) },
				toggle: func(m *model) tea.Cmd {
					m.uiCfg.FooterSegments.GitBranch = !m.uiCfg.FooterSegments.GitBranch
					if m.uiCfg.FooterSegments.GitBranch {
						return m.refreshGitCmd()
					}
					return nil
				},
			},
			{
				label: "Git 状态计数",
				value: func(c *UIConfig) string { return boolLabel(c.FooterSegments.GitStatus) },
				toggle: func(m *model) tea.Cmd {
					m.uiCfg.FooterSegments.GitStatus = !m.uiCfg.FooterSegments.GitStatus
					if m.uiCfg.FooterSegments.GitStatus {
						return m.refreshGitCmd()
					}
					return nil
				},
			},
			{
				label: "游离 HEAD 提交",
				value: func(c *UIConfig) string { return boolLabel(c.FooterSegments.GitCommit) },
				toggle: func(m *model) tea.Cmd {
					m.uiCfg.FooterSegments.GitCommit = !m.uiCfg.FooterSegments.GitCommit
					if m.uiCfg.FooterSegments.GitCommit {
						return m.refreshGitCmd()
					}
					return nil
				},
			},
			{isHeader: true, label: "运行状态与用量"},
			{
				label: "项目运行环境",
				value: func(c *UIConfig) string { return boolLabel(c.FooterSegments.Runtime) },
				toggle: func(m *model) tea.Cmd {
					m.uiCfg.FooterSegments.Runtime = !m.uiCfg.FooterSegments.Runtime
					if m.uiCfg.FooterSegments.Runtime && m.runtimeInfo == nil {
						return m.detectRuntimeCmd()
					}
					return nil
				},
			},
			{
				label: "实时速度 (TPS)",
				value: func(c *UIConfig) string { return boolLabel(c.FooterSegments.LiveTPS) },
				toggle: func(m *model) tea.Cmd {
					m.uiCfg.FooterSegments.LiveTPS = !m.uiCfg.FooterSegments.LiveTPS
					return nil
				},
			},
			{
				label: "上下文用量",
				value: func(c *UIConfig) string { return boolLabel(c.FooterSegments.Context) },
				toggle: func(m *model) tea.Cmd {
					m.uiCfg.FooterSegments.Context = !m.uiCfg.FooterSegments.Context
					return nil
				},
			},
			{
				label: "上下文进度条",
				value: func(c *UIConfig) string { return boolLabel(c.FooterSegments.ContextBar) },
				toggle: func(m *model) tea.Cmd {
					m.uiCfg.FooterSegments.ContextBar = !m.uiCfg.FooterSegments.ContextBar
					return nil
				},
			},
			{
				label: "会话 Token 统计",
				value: func(c *UIConfig) string { return boolLabel(c.FooterSegments.Tokens) },
				toggle: func(m *model) tea.Cmd {
					m.uiCfg.FooterSegments.Tokens = !m.uiCfg.FooterSegments.Tokens
					return nil
				},
			},
		}
	default:
		return []settingRow{
			{isHeader: true, label: "总开关"},
			{
				label: "启用运行统计",
				value: func(c *UIConfig) string { return boolLabel(c.Telemetry.Enabled) },
				toggle: func(m *model) tea.Cmd {
					m.uiCfg.Telemetry.Enabled = !m.uiCfg.Telemetry.Enabled
					if !m.uiCfg.Telemetry.Enabled {
						m.telemetryNotice = ""
					}
					return nil
				},
			},
			{isHeader: true, label: "统计项"},
			{
				label: "输出速度 (TPS)",
				value: func(c *UIConfig) string { return boolLabel(c.Telemetry.TPS) },
				toggle: func(m *model) tea.Cmd {
					m.uiCfg.Telemetry.TPS = !m.uiCfg.Telemetry.TPS
					return nil
				},
			},
			{
				label: "首字延迟 (TTFT)",
				value: func(c *UIConfig) string { return boolLabel(c.Telemetry.TTFT) },
				toggle: func(m *model) tea.Cmd {
					m.uiCfg.Telemetry.TTFT = !m.uiCfg.Telemetry.TTFT
					return nil
				},
			},
			{
				label: "总耗时",
				value: func(c *UIConfig) string { return boolLabel(c.Telemetry.Duration) },
				toggle: func(m *model) tea.Cmd {
					m.uiCfg.Telemetry.Duration = !m.uiCfg.Telemetry.Duration
					return nil
				},
			},
			{
				label: "本轮 Token",
				value: func(c *UIConfig) string { return boolLabel(c.Telemetry.Tokens) },
				toggle: func(m *model) tea.Cmd {
					m.uiCfg.Telemetry.Tokens = !m.uiCfg.Telemetry.Tokens
					return nil
				},
			},
			{
				label: "输出卡顿 (stall)",
				value: func(c *UIConfig) string { return boolLabel(c.Telemetry.Stalls) },
				toggle: func(m *model) tea.Cmd {
					m.uiCfg.Telemetry.Stalls = !m.uiCfg.Telemetry.Stalls
					return nil
				},
			},
		}
	}
}

type settingsModal struct {
	tab    settingsTab
	cursor int
}

func openSettingsModal(m *model) {
	sm := &settingsModal{tab: tabGeneral}
	sm.ensureSelectableCursor()
	m.pane.replaceKind(sm)
}

func (s *settingsModal) kind() string { return "settings" }

func (s *settingsModal) hint() string {
	return "Tab/←→ 切换分页 · ↑↓ 选择 · Enter/Space 切换 · Esc/q 关闭"
}

func (s *settingsModal) ensureSelectableCursor() {
	rows := settingsRowsForTab(s.tab)
	if len(rows) == 0 {
		s.cursor = 0
		return
	}
	if s.cursor >= 0 && s.cursor < len(rows) && !rows[s.cursor].isHeader {
		return
	}
	for i, r := range rows {
		if !r.isHeader {
			s.cursor = i
			return
		}
	}
	s.cursor = 0
}

func (s *settingsModal) moveCursor(delta int) {
	rows := settingsRowsForTab(s.tab)
	if len(rows) == 0 {
		return
	}
	s.ensureSelectableCursor()
	cur := s.cursor
	for range len(rows) {
		cur = (cur + delta + len(rows)) % len(rows)
		if !rows[cur].isHeader {
			s.cursor = cur
			return
		}
	}
}

func (s *settingsModal) handleKey(m *model, k string, _ tea.KeyPressMsg) (modalResult, tea.Cmd) {
	switch k {
	case "esc", "q":
		return modalClose, nil
	case "tab", "right":
		s.tab = settingsTab((int(s.tab) + 1) % len(settingsTabTitles))
		s.cursor = 0
		s.ensureSelectableCursor()
		return modalHandled, nil
	case "shift+tab", "left":
		s.tab = settingsTab((int(s.tab) + len(settingsTabTitles) - 1) % len(settingsTabTitles))
		s.cursor = 0
		s.ensureSelectableCursor()
		return modalHandled, nil
	case "up":
		s.moveCursor(-1)
		return modalHandled, nil
	case "down":
		s.moveCursor(1)
		return modalHandled, nil
	case "enter", " ":
		rows := settingsRowsForTab(s.tab)
		s.ensureSelectableCursor()
		if s.cursor < len(rows) && !rows[s.cursor].isHeader && rows[s.cursor].toggle != nil {
			cmd := rows[s.cursor].toggle(m)
			if err := saveUIConfig(m.uiCfg); err != nil {
				m.notice = "设置保存失败，仅对当前会话生效: " + err.Error()
			} else {
				m.notice = "设置已保存"
			}
			return modalHandled, cmd
		}
		return modalHandled, nil
	}
	return modalHandled, nil
}

func (s *settingsModal) handlePaste(_ *model, _ string) modalResult {
	return modalHandled
}

func (s *settingsModal) renderBody(m *model, w, maxH int) []string {
	s.ensureSelectableCursor()
	boxed := w >= 28 && maxH >= 5
	innerW := w
	if boxed {
		innerW = w - 4
	}

	var tabParts []string
	for i, name := range settingsTabTitles {
		if settingsTab(i) == s.tab {
			tabParts = append(tabParts, pillDark.Background(lipgloss.Color("#CBA6F7")).Render(" "+name+" "))
		} else {
			tabParts = append(tabParts, muted.Render(" "+name+" "))
		}
	}
	tabBar := ansi.Truncate(strings.Join(tabParts, " "), innerW, "…")

	rows := settingsRowsForTab(s.tab)
	availRows := max(1, maxH-3)
	if boxed {
		availRows = max(1, maxH-4)
	}
	start := 0
	if s.cursor >= availRows {
		start = s.cursor - availRows + 1
	}
	if start > 0 && rows[start-1].isHeader {
		start--
	}
	end := min(len(rows), start+availRows)

	bg := lipgloss.Color(selBgHex)
	body := []string{tabBar, borderIdle.Render(strings.Repeat("─", max(1, innerW)))}
	for i := start; i < end; i++ {
		r := rows[i]
		if r.isHeader {
			body = append(body, accent.Bold(true).Render(ansi.Truncate(r.label, innerW, "…")))
			continue
		}
		val := ""
		if r.value != nil {
			val = r.value(&m.uiCfg)
		}
		isSel := i == s.cursor
		prefix := "  "
		labelStyle := primary
		valStyle := cyan
		if val == "关闭" {
			valStyle = dim
		}
		if isSel {
			prefix = lipgloss.NewStyle().Foreground(lipgloss.Color("#CBA6F7")).Background(bg).Bold(true).Render("› ")
			labelStyle = lipgloss.NewStyle().Background(bg).Bold(true)
			valStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#A6E3A1")).Background(bg).Bold(true)
			if val == "关闭" {
				valStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#BAC2DE")).Background(bg)
			}
		}
		valW := ansi.StringWidth(val)
		availLabel := max(1, innerW-2-valW-2)
		lbl := ansi.Truncate(r.label, availLabel, "…")
		gap := max(1, innerW-2-ansi.StringWidth(lbl)-valW)
		spacer := strings.Repeat(" ", gap)
		if isSel {
			spacer = selBg.Render(spacer)
		}
		line := prefix + labelStyle.Render(lbl) + spacer + valStyle.Render(val)
		body = append(body, line)
	}

	if boxed {
		return renderBox(strong.Render("界面设置"), dim.Render("/ui"), body, w, borderFocus)
	}
	return append([]string{strong.Render("界面设置")}, body...)
}

func (s *settingsModal) renderFooter(m *model, w int) []string {
	lines := []string{
		borderIdle.Render(strings.Repeat("─", max(1, w))),
		dim.Render(ansi.Truncate(s.hint(), w, "…")),
	}
	if m.notice != "" {
		lines = append(lines, gold.Render(ansi.Truncate(single(m.notice), w, "…")))
	}
	return lines
}
