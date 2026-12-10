package session

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"

	"eagent/extensions/skill"
	"eagent/internal/fileio"
	"eagent/internal/wirefmt"
	"eagent/sdk/model"
)

type Session struct {
	LastExit                   *int
	Edited                     bool
	LastCommand                string
	Cut                        int
	Summary                    string
	Folded                     map[string]string `json:",omitempty"`
	Pending                    *skill.Skill
	Used                       []skill.Skill
	Sources                    []string
	ID, Project, Started, Stop string
	History                    []model.Message
}

func (a *Session) Save(dir, root string) error {
	if dir == "" {
		return nil
	}
	if a.ID == "" {
		a.ID = rand.Text()
	}
	a.Project = root
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	return fileio.Replace(dir, a.ID+".json", wirefmt.Encode(a), 0600)
}

func (a *Session) Restore(dir, root, id string) ([]model.Message, error) {
	if !regexp.MustCompile("^[A-Z2-7]{26}$").MatchString(id) {
		return nil, errors.New("invalid session ID")
	}
	b, e := archive(dir, id+".json")
	if e != nil {
		return nil, e
	}
	var s Session
	if json.Unmarshal([]byte(b), &s) != nil || s.Project != root || s.ID != id {
		return nil, errors.New("invalid session or workspace")
	}
	if s.Cut < 0 || s.Cut > len(s.History) || (s.Cut > 0 && (s.Summary == "" || s.Cut == len(s.History) || s.History[s.Cut].Role != "user")) {
		return nil, errors.New("invalid summary")
	}
	pending := []model.Call{}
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
	var recovered []model.Message
	for _, c := range pending {
		status := "not started"
		if c.ID == s.Started || s.Started == "" {
			status = "unknown outcome"
		}
		m := model.Message{Role: "tool", ID: c.ID, Text: status}
		s.History = append(s.History, m)
		recovered = append(recovered, m)
	}
	s.Started = ""
	*a = s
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

func List(dir, root string) ([]Session, error) {
	xs, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []Session
	for _, x := range xs {
		if strings.HasSuffix(x.Name(), ".json") {
			v, _ := archive(dir, x.Name())
			var s Session
			if json.Unmarshal([]byte(v), &s) == nil && s.Project == root {
				out = append(out, s)
			}
		}
	}
	return out, nil
}
