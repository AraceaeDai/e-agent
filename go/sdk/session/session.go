package session

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/AraceaeDai/e-agent/go/extensions/skill"
	"github.com/AraceaeDai/e-agent/go/internal/fileio"
	"github.com/AraceaeDai/e-agent/go/internal/wirefmt"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

type Session struct {
	Name                       string   `json:",omitempty"`
	Branches                   []Branch `json:",omitempty"`
	LastExit                   *int
	Edited                     bool
	Yielded                    bool `json:",omitempty"`
	Tainted                    bool `json:",omitempty"`
	LastCommand                string
	Cut                        int
	Summary                    string
	Folded                     map[string]string      `json:",omitempty"`
	Metadata                   map[string]string      `json:",omitempty"`
	UsageByModel               map[string]model.Usage `json:",omitempty"`
	Pending                    *skill.Skill
	Used                       []skill.Skill
	Sources                    []string
	ID, Project, Started, Stop string
	CreatedAt                  time.Time `json:",omitempty"`
	UpdatedAt                  time.Time `json:",omitempty"`
	History                    []model.Message
}

// Summary holds lightweight session metadata without unmarshaling full messages.
type Summary struct {
	Name      string
	ID        string
	Project   string
	Stop      string
	CreatedAt time.Time
	UpdatedAt time.Time
	Messages  int
}

func (a *Session) prepareSave(root string) {
	if a.ID == "" {
		a.ID = rand.Text()
	}
	now := time.Now().UTC()
	if a.CreatedAt.IsZero() {
		a.CreatedAt = now
	}
	a.UpdatedAt = now
	if root != "" {
		a.Project = root
	}
}

// MarshalSnapshot serializes the session into portable JSON bytes without
// touching the local filesystem, suitable for database checkpoint storage.
func (a *Session) MarshalSnapshot() ([]byte, error) {
	if a == nil {
		return nil, errors.New("nil session")
	}
	cp := *a
	cp.prepareSave(cp.Project)
	a.ID = cp.ID
	a.CreatedAt = cp.CreatedAt
	a.UpdatedAt = cp.UpdatedAt
	return []byte(wirefmt.Encode(&cp)), nil
}

// RestoreSnapshot restores a session from portable snapshot bytes produced by
// MarshalSnapshot. When the snapshot was saved in a yielded state, unpaired
// trailing tool calls are preserved so Agent.Continue can execute them; for
// crash snapshots (Yielded == false), interrupted calls are marked not started
// or unknown outcome without replaying side effects.
func (a *Session) RestoreSnapshot(data []byte) ([]model.Message, error) {
	if a == nil {
		return nil, errors.New("nil session")
	}
	var s Session
	if err := json.Unmarshal(data, &s); err != nil || s.ID == "" {
		return nil, errors.New("invalid session snapshot")
	}
	return a.applyRestored(s)
}

func (s *Session) validCut() bool {
	if s.Cut == 0 {
		return true
	}
	if s.Cut < 0 || s.Cut > len(s.History) || strings.TrimSpace(s.Summary) == "" {
		return false
	}
	prev := s.History[s.Cut-1]
	if s.Cut == len(s.History) {
		return prev.Role == "assistant" && len(prev.Calls) == 0
	}
	next := s.History[s.Cut]
	return next.Role == "user" || (prev.Role == "tool" && next.Role == "assistant" && len(next.Calls) > 0)
}

func (a *Session) applyRestored(s Session) ([]model.Message, error) {
	if len(s.Branches) > 0 {
		if _, err := s.Tree(); err != nil {
			return nil, err
		}
	}
	if !s.validCut() {
		return nil, errors.New("invalid summary")
	}
	var pending []model.Call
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
	if s.Yielded {
		s.Started = ""
		*a = s
		return nil, nil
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

func (a *Session) Save(dir, root string) error {
	if dir == "" {
		return nil
	}
	a.prepareSave(root)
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
	return a.applyRestored(s)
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
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer r.Close()

	type item struct {
		s        Session
		sortTime time.Time
	}
	var items []item
	for _, x := range xs {
		if x.IsDir() || !strings.HasSuffix(x.Name(), ".json") {
			continue
		}
		b, err := r.ReadFile(x.Name())
		if err != nil {
			continue
		}
		var s Session
		if json.Unmarshal(b, &s) == nil && s.Project == root {
			items = append(items, item{s: s, sortTime: sortTimeFor(s.UpdatedAt, x)})
		}
	}
	slices.SortFunc(items, func(a, b item) int {
		return compareNewestFirst(a.sortTime, a.s.ID, b.sortTime, b.s.ID)
	})
	out := make([]Session, len(items))
	for i, it := range items {
		out[i] = it.s
	}
	return out, nil
}

// ListSummaries reads only session metadata (without decoding message trees)
// for the given workspace root, sorted newest-first.
func ListSummaries(dir, root string) ([]Summary, error) {
	xs, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer r.Close()

	type summaryDisk struct {
		Name      string
		ID        string            `json:"ID"`
		Project   string            `json:"Project"`
		Stop      string            `json:"Stop"`
		CreatedAt time.Time         `json:"CreatedAt"`
		UpdatedAt time.Time         `json:"UpdatedAt"`
		History   []json.RawMessage `json:"History"`
	}
	type item struct {
		summary  Summary
		sortTime time.Time
	}
	var items []item
	for _, x := range xs {
		if x.IsDir() || !strings.HasSuffix(x.Name(), ".json") {
			continue
		}
		b, err := r.ReadFile(x.Name())
		if err != nil {
			continue
		}
		var d summaryDisk
		if json.Unmarshal(b, &d) == nil && d.Project == root {
			items = append(items, item{
				summary: Summary{
					Name:      d.Name,
					ID:        d.ID,
					Project:   d.Project,
					Stop:      d.Stop,
					CreatedAt: d.CreatedAt,
					UpdatedAt: d.UpdatedAt,
					Messages:  len(d.History),
				},
				sortTime: sortTimeFor(d.UpdatedAt, x),
			})
		}
	}
	slices.SortFunc(items, func(a, b item) int {
		return compareNewestFirst(a.sortTime, a.summary.ID, b.sortTime, b.summary.ID)
	})
	out := make([]Summary, len(items))
	for i, it := range items {
		out[i] = it.summary
	}
	return out, nil
}

func sortTimeFor(updatedAt time.Time, entry os.DirEntry) time.Time {
	if !updatedAt.IsZero() {
		return updatedAt
	}
	if info, err := entry.Info(); err == nil {
		return info.ModTime().UTC()
	}
	return time.Time{}
}

func compareNewestFirst(tA time.Time, idA string, tB time.Time, idB string) int {
	if !tA.Equal(tB) {
		if tA.After(tB) {
			return -1
		}
		return 1
	}
	return strings.Compare(idB, idA)
}
