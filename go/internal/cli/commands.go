package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"github.com/AraceaeDai/e-agent/go/extensions/plugin"
	"github.com/AraceaeDai/e-agent/go/internal/models"
	"github.com/AraceaeDai/e-agent/go/internal/output"
	"github.com/AraceaeDai/e-agent/go/internal/review"
	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
)

type runtimeConfig struct {
	project        *review.Project
	stopProjectMCP func()
	reloadMCP      func() string
	buildPolicy    *policy.Policy
	selection      *models.State
	useStream      bool
	planMode       bool
	inline         bool
}

func (cfg *runtimeConfig) models(a *sdk.Agent) *models.State {
	if cfg == nil {
		return &models.State{Stream: a.Stream != nil}
	}
	if cfg.selection == nil {
		cfg.selection = &models.State{Stream: cfg.useStream || a.Stream != nil}
	}
	return cfg.selection
}

func resume(a *sdk.Agent, cfg *runtimeConfig, id string) string {
	pending, err := a.Resume(id)
	if err != nil {
		return err.Error()
	}
	if cfg != nil {
		cfg.buildPolicy.ResetSession()
		if err := cfg.models(a).Restore(a); err != nil {
			return err.Error()
		}
	}
	notice := "resumed " + id
	for _, m := range pending {
		notice += " " + m.ID + " " + m.Text
	}
	return notice
}

func local(a *sdk.Agent, s string) string {
	return localWithConfig(a, nil, s)
}

func localWithConfig(a *sdk.Agent, cfg *runtimeConfig, s string) string {
	if result, ok := extraCommand(a, cfg, s); ok {
		return result
	}
	switch {
	case s == "/cost":
		return output.CostReport(a.UsageByModel)
	case s == "/trust" || strings.HasPrefix(s, "/trust "):
		if cfg == nil || cfg.project == nil {
			return "无法读取项目信任配置"
		}
		p := cfg.project
		switch s {
		case "/trust":
			if p.Enabled() {
				return "已信任 " + a.Root + "，AI 逐次审批中。/trust off 撤销"
			}
			return "未信任 " + a.Root + "，手动审批。/trust on 开启 AI 逐次审批，并允许启动或 /reload 时加载项目 .mcp.json"
		case "/trust on", "/trust off":
			on := s == "/trust on"
			if err := p.Set(on); err != nil {
				return "无法更新项目信任配置：" + err.Error()
			}
			a.Policy.ResetSession()
			cfg.buildPolicy.ResetSession()
			if on {
				return "已信任 " + a.Root + "，AI 逐次审批已开启（额外模型请求）。可用 /reload 加载项目 .mcp.json"
			}
			if cfg.stopProjectMCP != nil {
				cfg.stopProjectMCP()

			}
			return "已撤销信任，恢复手动审批"
		default:
			return "usage: /trust [on|off]"
		}
	case s == "/plan":
		var project *review.Project
		if cfg != nil {
			cfg.planMode = true
			project = cfg.project
		}
		a.Policy = project.Policy(policy.PlanModeRules()...)
		return "mode: plan (read-only)"
	case s == "/build":
		if cfg != nil && cfg.buildPolicy != nil {
			a.Policy = cfg.buildPolicy
		} else {
			a.Policy = policy.NewPolicy()
		}
		if cfg != nil {
			cfg.planMode = false
		}
		return "mode: build"
	case s == "/model" || strings.HasPrefix(s, "/model "):
		state := cfg.models(a)
		name := strings.TrimSpace(strings.TrimPrefix(s, "/model"))
		if name != "" && name != "--refresh" {
			if err := state.Switch(a, name); err != nil {
				return err.Error()
			}
			return "model: " + state.Name
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		next := state.Discover(ctx, name == "--refresh")
		if ctx.Err() != nil {
			return "已取消读取模型列表"
		}
		if err := state.ApplyCatalog(a, next); err != nil {
			return err.Error()
		}
		msg := "model: " + state.Name
		if state.Name == "" {
			msg = "usage: /model <name>"
		}
		if state.Actual() != state.Name {
			msg += " → " + state.Actual()
		}
		if state.Level != "" {
			msg += " · " + state.Level
		}
		for _, entry := range state.Catalog.Models {
			msg += "\nchatgpt/" + entry.ID + "  " + strings.Join(entry.Levels, " ")
		}
		if names := state.APIChoices(); len(names) > 0 {
			msg += "\n" + strings.Join(names, "\n")
		}
		if notice := state.CatalogNotice(); notice != "" {
			msg += "\n" + notice
		}
		return msg + "\n/model --refresh 刷新列表"
	case models.IsThinking(s):
		st := cfg.models(a)
		arg, save := models.ThinkingArgs(s)
		if arg == "" && !save {
			return st.Describe()
		}
		if arg == "" {
			arg = st.Level
		}
		if err := st.Set(a, arg, save); err != nil {
			return err.Error()
		}
		return st.Summary(save)
	case s == "/skills":
		var b strings.Builder
		for _, v := range a.Skills() {
			fmt.Fprintln(&b, v.Name, v.Description)
		}
		return b.String()
	case strings.HasPrefix(s, "/skill "):
		name := strings.TrimSpace(s[7:])
		if !a.SelectSkill(name) {
			return "unknown skill"
		}
		return "next task: " + name
	case s == "/new":
		if err := a.NewSession(); err != nil {
			return err.Error()
		}
		if cfg != nil {
			cfg.buildPolicy.ResetSession()
			st := cfg.models(a)
			if st.Name != "" {
				if err := st.Switch(a, st.Name); err != nil {
					return err.Error()
				}
			}
		}
		return a.ID
	case s == "/sessions":
		xs, err := session.ListSummaries(a.Dir, a.Root)
		if err != nil {
			return err.Error()
		}
		var b strings.Builder
		for _, v := range xs {
			if v.Name != "" {
				fmt.Fprintf(&b, "%s · ", v.Name)
			}
			if !v.UpdatedAt.IsZero() {
				fmt.Fprintf(&b, "%s %d messages %s %.80q\n", v.ID, v.Messages, v.UpdatedAt.UTC().Format("2006-01-02 15:04"), v.Stop)
			} else {
				fmt.Fprintf(&b, "%s %d messages %.80q\n", v.ID, v.Messages, v.Stop)
			}
		}
		return b.String()
	case strings.HasPrefix(s, "/resume "):
		return resume(a, cfg, strings.TrimSpace(s[8:]))
	}
	if fn := a.Commands()[s]; fn != nil {
		return fn()
	}
	return "unknown command"
}

func expandTemplateCommand(a *sdk.Agent, s string) (string, bool) {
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
