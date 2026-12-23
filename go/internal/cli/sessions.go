package cli

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/AraceaeDai/e-agent/go/extensions/plugin"
	"github.com/AraceaeDai/e-agent/go/internal/interactive"
	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
	"github.com/atotto/clipboard"
)

func latest(dir, root string) (string, error) {
	xs, err := session.ListSummaries(dir, root)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	for _, x := range xs {
		var s session.Session
		if _, err := s.Restore(dir, root, x.ID); err == nil {
			return x.ID, nil
		}
	}
	return "", errors.New("当前项目没有可继续的会话")
}

func sessionCommand(a *sdk.Agent, cfg *runtimeConfig, cmd, arg string) string {
	next := a.Session
	var err error
	switch cmd {
	case "/name":
		if arg == "" {
			return "会话名称 " + a.Name
		}
		if !session.ValidName(arg) {
			return "名称最多 100 个字符，不能包含控制字符"
		}
		next.Name = arg
	case "/tree", "/fork":
		if arg == "" {
			rows, e := interactive.Rows(&a.Session, cmd == "/fork")
			if e != nil {
				return e.Error()
			}
			if len(rows) == 0 {
				return "暂无可选节点"
			}
			var b strings.Builder
			fmt.Fprintf(&b, "输入 %s 编号，* 表示当前路径，↳ 后为父节点编号\n", cmd)
			for _, r := range rows {
				fmt.Fprintf(&b, "%d %s\n", r.ID, r.Label)
			}
			return b.String()
		}
		id, e := strconv.Atoi(arg)
		if e != nil || id < 0 {
			return "请输入节点编号"
		}
		next, err = a.Session.Navigate(id, cmd == "/fork")
	case "/clone":
		if arg != "" {
			return "usage: /clone"
		}
		next = a.Session.ClonePath()
	case "/import":
		if arg == "" {
			return "usage: /import <file.jsonl>"
		}
		next, err = importSession(a, arg)
	}
	if err != nil {
		return err.Error()
	}
	if err := next.Save(a.Dir, a.Root); err != nil {
		return err.Error()
	}
	a.Session = next
	if cmd == "/name" {
		return "会话名称 " + next.Name
	}
	a.Policy.ResetSession()
	if cfg != nil {
		cfg.buildPolicy.ResetSession()
	}
	return "resumed " + next.ID + " · 仅切换对话，工作区文件未回滚"
}

func copyReply(a *sdk.Agent, write func(string) error) string {
	for i := len(a.History) - 1; i >= 0; i-- {
		m := a.History[i]
		if m.Role == "assistant" && len(m.Calls) == 0 && m.Text != "" {
			if err := write(m.Text); err != nil {
				return "复制失败 " + err.Error()
			}
			return "已复制最后一条回复"
		}
	}
	return "暂无可复制的回复"
}

func extraCommand(a *sdk.Agent, cfg *runtimeConfig, s string) (string, bool) {
	cmd, arg, _ := strings.Cut(s, " ")
	arg = strings.TrimSpace(arg)
	switch cmd {
	case "/name", "/tree", "/fork", "/clone", "/import":
		return sessionCommand(a, cfg, cmd, arg), true
	case "/export":
		return exportSession(a, arg), true
	case "/copy":
		return copyReply(a, clipboard.WriteAll), true
	case "/continue":
		id, err := latest(a.Dir, a.Root)
		if err != nil {
			return err.Error(), true
		}
		return resume(a, cfg, id), true
	case "/reload":
		a.Policy.ResetSession()
		if cfg != nil {
			cfg.buildPolicy.ResetSession()
		}
		var notices []string
		if a.Pending != nil {
			name := a.Pending.Name
			a.Pending = nil
			if !a.SelectSkill(name) {
				notices = append(notices, "已清除失效技能 "+name)
			}
		}
		if cfg != nil && cfg.reloadMCP != nil {
			if warning := cfg.reloadMCP(); warning != "" {
				notices = append(notices, warning)
			}
		}
		notices = append(notices, fmt.Sprintf("已重新加载 %d 个技能和 %d 个命令模板，下一轮重新读取项目说明", len(a.Skills()), len(plugin.LoadCommandTemplates(a.Root, nil))))
		return strings.Join(notices, "\n"), true
	}
	return "", false
}
