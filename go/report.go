package agent

import (
	"encoding/json"
	"fmt"
	"strings"
)

func (a *Agent) record(c Call, m Message) {
	switch c.Fn.Name {
	case "edit_file":
		if !strings.HasPrefix(m.Text, "error:") {
			a.Edited = true
			a.LastCommand = ""
		}
	case "run_command":
		var v struct{ Exit *int }
		a.LastCommand = "command outcome unverified"
		if json.Unmarshal([]byte(m.Text), &v) == nil && v.Exit != nil {
			a.LastCommand = fmt.Sprintf("%s exit=%d", c.Fn.Arguments, *v.Exit)
			if *v.Exit != 0 {
				a.LastCommand = "FAILED: " + a.LastCommand
			}
		}
	}
}
func (a *Agent) report(text string) string {
	status := a.LastCommand
	if status == "" && a.Edited {
		status = "changes unverified: no completed command after edit"
	}
	if status == "" {
		return "Model: " + text
	}
	if strings.HasPrefix(status, "FAILED:") {
		return "Unresolved command failure: " + status + "\nUnverified model response: " + text
	}
	return "Model: " + text + "\nRecorded evidence: " + status
}
