package cli

import (
	"fmt"
	"strings"

	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
)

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
	switch {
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
