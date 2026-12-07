package agent

import (
	"context"
	"fmt"
	"io"
	"strings"
)

// Ask preserves the original text interface. Use Run for typed results.
func (a *Agent) Ask(ctx context.Context, s string) string {
	return displayResult(a.Run(ctx, s))
}

func displayResult(r Result, err error) string {
	if err != nil && r.Text == "" {
		return err.Error()
	}
	answer := formatReport(r.Text, r.LastCommand, r.Edited)
	if err != nil {
		return answer + "; " + err.Error()
	}
	return answer
}

func renderEvent(w io.Writer, e Event) {
	switch e.Kind {
	case BudgetEstimated:
		fmt.Fprintf(w, "estimated tokens %d + reserve %d / %d (UTF-8 bytes and runes)\n", e.Estimate, e.Reserve, e.Window)
	case CompactRequested:
		fmt.Fprintln(w, "compact:", e.Text)
	case ToolRequested:
		fmt.Fprintln(w, "tool", e.CallID, e.Tool)
	case ToolResult:
		fmt.Fprintln(w, e.CallID, e.Text)
	case Warning:
		fmt.Fprintln(w, e.Text)
	}
}

func (a *Agent) report(text string) string {
	return formatReport(text, a.LastCommand, a.Edited)
}

func formatReport(text, status string, edited bool) string {
	if status == "" && edited {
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
