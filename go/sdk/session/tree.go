package session

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

// Branch records a one-based parent (zero is the root). Active messages live
// exclusively in History, so linear snapshots and the runtime stay unchanged.
type Branch struct {
	Parent   int
	Archived []model.Message `json:",omitempty"`
}

// Node groups a message with all its tool results. IDs are stable across switches.
type Node struct {
	Parent   int             `json:"parent"`
	Active   bool            `json:"active"`
	Messages []model.Message `json:"messages"`
}

var errTree = errors.New("invalid session tree")

func ValidName(name string) bool {
	return len([]rune(name)) <= 100 && strings.IndexFunc(name, unicode.IsControl) < 0
}

// Tree materializes the active path and any archived branches. A live session
// can have newer messages than its last navigation checkpoint.
func (s *Session) Tree() ([]Node, error) {
	var nodes []Node
	rest, parent := s.History, 0
	for i := 0; i < len(s.Branches) || len(rest) > 0; i++ {
		b := Branch{Parent: parent}
		if i < len(s.Branches) {
			b = s.Branches[i]
		}
		if b.Parent < 0 || b.Parent > i {
			return nil, errTree
		}
		n := Node{Parent: b.Parent, Messages: b.Archived, Active: b.Archived == nil}
		if n.Active {
			if b.Parent != parent || len(rest) == 0 {
				return nil, errTree
			}
			// The tail may be a crash checkpoint. applyRestored pairs it before navigation.
			count := min(len(rest), 1+len(rest[0].Calls))
			n.Messages, rest = rest[:count:count], rest[count:]
			parent = i + 1
		} else if !completeGroup(n.Messages) {
			return nil, errTree
		}
		nodes = append(nodes, n)
	}
	return nodes, nil
}

func completeGroup(ms []model.Message) bool {
	if len(ms) == 0 || len(ms) != 1+len(ms[0].Calls) {
		return false
	}
	switch ms[0].Role {
	case "user":
		return len(ms) == 1
	case "assistant":
		for i, c := range ms[0].Calls {
			m := ms[i+1]
			if c.ID == "" || m.Role != "tool" || m.ID != c.ID || len(m.Calls) != 0 {
				return false
			}
		}
		return true
	}
	return false
}

func (s *Session) setTree(nodes []Node) error {
	var history []model.Message
	var branches []Branch
	parent := 0
	for i, n := range nodes {
		if n.Parent < 0 || n.Parent > i || !completeGroup(n.Messages) {
			return errTree
		}
		b := Branch{Parent: n.Parent}
		if n.Active {
			if n.Parent != parent {
				return errTree
			}
			history = append(history, n.Messages...)
			parent = i + 1
		} else {
			b.Archived = n.Messages
		}
		branches = append(branches, b)
	}
	s.History, s.Branches = history, branches
	return nil
}

// Navigate returns a new state without modifying the source. Selecting a
// user entry goes to just before it, so the UI can offer the text for editing.
func (s Session) Navigate(id int, fork bool) (Session, error) {
	nodes, err := s.Tree()
	if err != nil {
		return Session{}, err
	}
	if id < 0 || id > len(nodes) || s.Yielded || s.Started != "" {
		return Session{}, errors.New("无效节点或会话尚未完成")
	}
	if id > 0 && nodes[id-1].Messages[0].Role == "user" {
		id = nodes[id-1].Parent
	}
	for i := range nodes {
		nodes[i].Active = false
	}
	for id > 0 {
		nodes[id-1].Active = true
		id = nodes[id-1].Parent
	}
	if err := s.setTree(nodes); err != nil {
		return Session{}, err
	}
	// No summaries, pending skills or command evidence from the abandoned path.
	s.Summary, s.Stop, s.LastCommand = "", "", ""
	s.Cut, s.Folded, s.Pending, s.Used, s.Sources = 0, nil, nil, nil, nil
	s.Edited, s.LastExit = false, nil
	if fork {
		s = s.ClonePath()
	}
	return s, nil
}

// ClonePath carries conversation context and model preferences into an
// independent session. Usage is charged only to the originating session.
func (s Session) ClonePath() Session {
	return Session{Name: s.Name, Metadata: maps.Clone(s.Metadata), Tainted: s.Tainted,
		History: slices.Clone(s.History), Summary: s.Summary, Cut: s.Cut, Stop: s.Stop, Folded: maps.Clone(s.Folded),
		Edited: s.Edited, LastCommand: s.LastCommand, LastExit: s.LastExit, Used: slices.Clone(s.Used), Sources: slices.Clone(s.Sources)}
}
