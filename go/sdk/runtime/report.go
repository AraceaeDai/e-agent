package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func (a *Agent) record(c model.Call, m model.Message) {
	switch c.Fn.Name {
	case "edit_file", "multi_edit", "write_file":
		if strings.HasPrefix(m.Text, "error:") || strings.HasPrefix(m.Text, "denied") ||
			m.Text == context.Canceled.Error() || m.Text == context.DeadlineExceeded.Error() {
			return
		}
		a.Edited = true
		a.LastCommand = ""
		a.LastExit = nil
	case "run_command":
		var v struct{ Exit *int }
		a.LastExit = nil
		a.LastCommand = "command outcome unverified"
		if json.Unmarshal([]byte(m.Text), &v) == nil && v.Exit != nil {
			a.LastExit = v.Exit
			a.LastCommand = fmt.Sprintf("%s exit=%d", c.Fn.Arguments, *v.Exit)
			if *v.Exit != 0 {
				a.LastCommand = "FAILED: " + a.LastCommand
			}
		}
	}
}
