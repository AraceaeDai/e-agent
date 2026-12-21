package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/AraceaeDai/e-agent/go/extensions/plugin"
	"github.com/AraceaeDai/e-agent/go/internal/review"
	"github.com/AraceaeDai/e-agent/go/providers/openai"
	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
)

type runtimeConfig struct {
	project        *review.Project
	stopProjectMCP func()
	buildPolicy    *policy.Policy
	modelName      string
	reasoning      string
	useStream      bool
	planMode       bool
	inline         bool
}

func resume(a *sdk.Agent, id string) string {
	pending, err := a.Resume(id)
	if err != nil {
		return err.Error()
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
	switch {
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
			return "未信任 " + a.Root + "，手动审批。/trust on 开启 AI 逐次审批，并允许下次启动加载项目 .mcp.json"
		case "/trust on", "/trust off":
			on := s == "/trust on"
			if err := p.Set(on); err != nil {
				return "无法更新项目信任配置：" + err.Error()
			}
			a.Policy.ResetSession()
			cfg.buildPolicy.ResetSession()
			if on {
				return "已信任 " + a.Root + "，AI 逐次审批已开启（额外模型请求）。下次启动将加载项目 .mcp.json"
			}
			if cfg.stopProjectMCP != nil {
				cfg.stopProjectMCP()
				cfg.stopProjectMCP = nil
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
		name := strings.TrimSpace(strings.TrimPrefix(s, "/model"))
		if name == "" {
			cur := ""
			if cfg != nil {
				cur = strings.TrimSpace(cfg.modelName)
			}
			if cur == "" {
				cur = strings.TrimSpace(os.Getenv("OPENAI_MODEL"))
			}
			if cur == "" {
				return "usage: /model <name>"
			}
			return "model: " + cur
		}
		ocfg := openai.ConfigFromEnv()
		ocfg.Model = name
		if cfg != nil && cfg.reasoning != "" {
			ocfg.Reasoning = cfg.reasoning
		}
		client := openai.NewClient(ocfg)
		a.Model = client.Online
		if a.Stream != nil || (cfg != nil && cfg.useStream) {
			a.Stream = client.Stream
		}
		if os.Getenv("EAGENT_WINDOW") == "" {
			a.Window = model.DefaultWindow(name)
		}
		if cfg != nil {
			cfg.modelName = name
		}
		return "model: " + name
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
		return a.ID
	case s == "/sessions":
		xs, err := session.ListSummaries(a.Dir, a.Root)
		if err != nil {
			return err.Error()
		}
		var b strings.Builder
		for _, v := range xs {
			if !v.UpdatedAt.IsZero() {
				fmt.Fprintf(&b, "%s %d messages %s %.80q\n", v.ID, v.Messages, v.UpdatedAt.UTC().Format("2006-01-02 15:04"), v.Stop)
			} else {
				fmt.Fprintf(&b, "%s %d messages %.80q\n", v.ID, v.Messages, v.Stop)
			}
		}
		return b.String()
	case strings.HasPrefix(s, "/resume "):
		return resume(a, strings.TrimSpace(s[8:]))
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
