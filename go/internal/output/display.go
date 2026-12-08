package output

import (
	"fmt"
	"io"
	"strings"

	"eagent/sdk/event"
)

func Result(text, lastCommand string, edited bool, err error) string {
	if err != nil && text == "" {
		return err.Error()
	}
	answer := formatReport(text, lastCommand, edited)
	if err != nil {
		return answer + "; " + err.Error()
	}
	return answer
}

func Event(w io.Writer, e event.Event) {
	switch e.Kind {
	case event.BudgetEstimated:
		fmt.Fprintf(w, "estimated tokens %d + reserve %d / %d (UTF-8 bytes and runes)\n", e.Estimate, e.Reserve, e.Window)
	case event.CompactRequested:
		fmt.Fprintln(w, "compact:", e.Text)
	case event.ToolRequested:
		fmt.Fprintln(w, "tool", e.CallID, e.Tool)
	case event.ToolResult:
		fmt.Fprintln(w, e.CallID, e.Text)
	case event.Warning:
		fmt.Fprintln(w, e.Text)
	}
}

func evidence(status string, edited bool) (string, bool) {
	if status == "" && edited {
		status = "changes unverified: no completed command after edit"
	}
	if status == "" {
		return "", false
	}
	if strings.HasPrefix(status, "FAILED:") {
		return "Unresolved command failure: " + status, true
	}
	return "Recorded evidence: " + status, false
}

func formatReport(text, status string, edited bool) string {
	note, failed := evidence(status, edited)
	if failed {
		return note + "\nUnverified model response: " + text
	}
	if note != "" {
		return "Model: " + text + "\n" + note
	}
	return "Model: " + text
}
