// Package responses translates the e-agent history to Responses input items.
package responses

import (
	"strings"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func Input(messages []model.Message) (string, []model.Args) {
	var system []string
	items := []model.Args{}
	for _, m := range messages {
		switch m.Role {
		case "system", "developer":
			system = append(system, m.Text)
		case "tool":
			items = append(items, model.Args{"type": "function_call_output", "call_id": m.ID, "output": m.Text})
		default:
			if m.Text != "" || len(m.Calls) == 0 {
				kind := "input_text"
				if m.Role == "assistant" {
					kind = "output_text"
				}
				items = append(items, model.Args{"type": "message", "role": m.Role, "content": []model.Args{{"type": kind, "text": m.Text}}})
			}
			for _, c := range m.Calls {
				items = append(items, model.Args{"type": "function_call", "name": c.Fn.Name, "call_id": c.ID, "arguments": c.Fn.Arguments})
			}
		}
	}
	return strings.Join(system, "\n\n"), items
}
