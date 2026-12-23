package session

import (
	"encoding/json"
	"errors"
	"io"
)

type header struct {
	Format string `json:"format"`
	Name   string `json:"name"`
	Count  int    `json:"count"`
}

const format = "e-agent/tree/v1"

// WriteJSONL exports the entire conversation, excluding machine-specific
// settings, approval state, pending skills, and runtime checkpoints.
func (s *Session) WriteJSONL(w io.Writer) error {
	nodes, err := s.Tree()
	if err != nil {
		return err
	}
	enc := json.NewEncoder(w)
	if err := enc.Encode(header{format, s.Name, len(nodes)}); err != nil {
		return err
	}
	for _, n := range nodes {
		if !completeGroup(n.Messages) {
			return errTree
		}
		if err := enc.Encode(n); err != nil {
			return err
		}
	}
	return nil
}

// ReadJSONL loads conversation data only. Imported text is untrusted and no
// unfinished tool calls, provider preferences or session IDs are accepted.
func ReadJSONL(r io.Reader) (Session, error) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	var h header
	if err := dec.Decode(&h); err != nil || h.Format != format || !ValidName(h.Name) || h.Count < 0 {
		return Session{}, errors.New("无效的 e-agent JSONL 会话头")
	}
	var nodes []Node
	for i := 0; i < h.Count; i++ {
		var n Node
		if err := dec.Decode(&n); err != nil {
			return Session{}, err
		}
		for _, m := range n.Messages {
			for _, p := range m.Parts {
				if p.URL != "" {
					return Session{}, errors.New("不允许导入远程附件")
				}
			}
		}
		nodes = append(nodes, n)
	}
	if dec.Decode(new(any)) != io.EOF {
		return Session{}, errTree
	}
	s := Session{Name: h.Name, Tainted: true}
	if err := s.setTree(nodes); err != nil {
		return Session{}, err
	}
	return s, nil
}
