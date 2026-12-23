// Package interactive implements shared terminal operations for both front ends.
package interactive

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/AraceaeDai/e-agent/go/sdk/session"
)

type Row struct {
	ID    int
	Label string
}

func Rows(s *session.Session, fork bool) ([]Row, error) {
	nodes, err := s.Tree()
	if err != nil {
		return nil, err
	}
	var rows []Row
	// Walk siblings together even after appending to an older branch.
	children := make([][]int, len(nodes)+1)
	for i := len(nodes) - 1; i >= 0; i-- {
		p := nodes[i].Parent
		children[p] = append(children[p], i)
	}
	stack := children[0]
	depth := make([]int, len(nodes)+1)
	for len(stack) > 0 {
		i := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		stack = append(stack, children[i+1]...)
		n := nodes[i]
		depth[i+1] = depth[n.Parent]
		if len(children[n.Parent]) > 1 {
			depth[i+1]++
		}
		msg := n.Messages[0]
		marker := " "
		if n.Active {
			marker = "*"
		}
		label, body := "助手", msg.Text
		if msg.Role == "user" {
			label = "你"
			if len(msg.Parts) > 0 {
				body += " [附件]"
			}
		} else if fork {
			continue
		} else if len(msg.Calls) > 0 {
			label = "工具"
			body = msg.Calls[0].Fn.Name
		}
		body = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, body)
		rows = append(rows, Row{ID: i + 1, Label: fmt.Sprintf("%s %s↳ #%d · %s %.86s", marker, strings.Repeat("  ", min(6, depth[i+1])), n.Parent, label, body)})
	}
	return rows, nil
}
