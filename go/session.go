package agent

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"regexp"
)

type Session struct {
	LastExit                   *int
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

// Resume restores a snapshot and returns synthetic results for interrupted calls.
// It never replays tools. An invalid snapshot leaves the active session intact.
func (a *Agent) Resume(id string) ([]Message, error) {
	if a.runID != "" {
		return nil, errors.New("cannot resume during a run")
	}
	if !regexp.MustCompile("^[A-Z2-7]{26}$").MatchString(id) {
		return nil, errors.New("invalid session ID")
	}
	b, e := archive(a.Dir, id+".json")
	if e != nil {
		return nil, e
	}
	var s Session
	if json.Unmarshal([]byte(b), &s) != nil || s.Project != a.Root || s.ID != id {
		return nil, errors.New("invalid session or workspace")
	}
	if s.Cut < 0 || s.Cut > len(s.History) || (s.Cut > 0 && (s.Summary == "" || s.Cut == len(s.History) || s.History[s.Cut].Role != "user")) {
		return nil, errors.New("invalid summary")
	}
	pending := []Call{}
	for _, m := range s.History {
		if len(pending) > 0 {
			if m.Role != "tool" || m.ID != pending[0].ID {
				return nil, errors.New("invalid tool history")
			}
			pending = pending[1:]
		} else {
			if m.Role == "tool" {
				return nil, errors.New("unexpected result")
			}
			pending = m.Calls
		}
	}
	var recovered []Message
	for _, c := range pending {
		status := "not started"
		if c.ID == s.Started || s.Started == "" {
			status = "unknown outcome"
		}
		m := Message{Role: "tool", ID: c.ID, Text: status}
		s.History = append(s.History, m)
		recovered = append(recovered, m)
	}
	s.Started = ""
	a.Session = s
	return recovered, nil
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
