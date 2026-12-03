package agent

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
)

type Session struct {
	Edited                     bool
	LastCommand                string
	Cut                        int
	Summary                    string
	Pending                    *Skill
	Used                       []Skill
	Sources                    []string
	ID, Project, Started, Stop string
	History                    []Message
}

func (a *Agent) save() error {
	if a.Dir == "" {
		return nil
	}
	if a.ID == "" {
		a.ID = rand.Text()
	}
	a.Project = a.Root
	if e := os.MkdirAll(a.Dir, 0700); e != nil {
		return e
	}
	return replace(a.Dir, a.ID+".json", encode(a.Session), 0600)
}
func (a *Agent) resume(id string) string {
	if !regexp.MustCompile("^[A-Z2-7]{26}$").MatchString(id) {
		return "invalid session ID"
	}
	b, e := archive(a.Dir, id+".json")
	if e != nil {
		return e.Error()
	}
	var s Session
	if json.Unmarshal([]byte(b), &s) != nil || s.Project != a.Root || s.ID != id {
		return "invalid session or workspace"
	}
	if s.Cut < 0 || s.Cut > len(s.History) || (s.Cut > 0 && (s.Summary == "" || s.Cut == len(s.History) || s.History[s.Cut].Role != "user")) {
		return "invalid summary"
	}
	pending := []Call{}
	for _, m := range s.History {
		if len(pending) > 0 {
			if m.Role != "tool" || m.ID != pending[0].ID {
				return "invalid tool history"
			}
			pending = pending[1:]
		} else {
			if m.Role == "tool" {
				return "unexpected result"
			}
			pending = m.Calls
		}
	}
	notice := "resumed " + id
	for _, c := range pending {
		status := "not started"
		if c.ID == s.Started {
			status = "unknown outcome"
		}
		if s.Started == "" {
			status = "unknown outcome"
		}
		s.History = append(s.History, Message{Role: "tool", ID: c.ID, Text: status})
		notice += " " + c.ID + " " + status
	}
	s.Started = ""
	a.Session = s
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

func archive(d, p string) (string, error) {
	r, e := os.OpenRoot(d)
	if e != nil {
		return "", e
	}
	defer r.Close()
	b, e := r.ReadFile(p)
	return string(b), e
}
