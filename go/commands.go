package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

func (a *Agent) resume(id string) string {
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

func (a *Agent) local(s string) string {
	switch {
	case s == "/skills":
		return a.catalog(nil)
	case strings.HasPrefix(s, "/skill "):
		var selected Skill
		a.catalog(func(v Skill) {
			if v.Name == strings.TrimSpace(s[7:]) {
				selected = v
			}
		})
		if selected.Name == "" {
			return "unknown skill"
		}
		a.Pending = &selected
		return "next task: " + selected.Name
	case s == "/new":
		old := a.Session
		a.Session = Session{}
		if e := a.save(); e != nil {
			a.Session = old
			return e.Error()
		}
		return a.ID
	case s == "/sessions":
		xs, e := os.ReadDir(a.Dir)
		if e != nil {
			return e.Error()
		}
		var b strings.Builder
		for _, x := range xs {
			if strings.HasSuffix(x.Name(), ".json") {
				v, _ := archive(a.Dir, x.Name())
				var ss Session
				if json.Unmarshal([]byte(v), &ss) == nil && ss.Project == a.Root {
					fmt.Fprintf(&b, "%s %d messages %.80q\n", ss.ID, len(ss.History), ss.Stop)
				}
			}
		}
		return b.String()
	case strings.HasPrefix(s, "/resume "):
		return a.resume(strings.TrimSpace(s[8:]))
	}
	for _, p := range a.plugins {
		if fn := p.Commands[s]; fn != nil {
			return fn()
		}
	}
	return "unknown command"
}
