package output

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/AraceaeDai/e-agent/go/sdk/event"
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
		if summary := FormatToolArgs(e.Tool, e.Arguments); summary != "" {
			fmt.Fprintf(w, "tool %s %s %s\n", e.CallID, e.Tool, summary)
		} else {
			fmt.Fprintln(w, "tool", e.CallID, e.Tool)
		}
	case event.ToolOutput:
		if e.Text != "" {
			fmt.Fprint(w, e.Text)
		}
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

// FormatToolArgs extracts a concise single-line argument summary for display.
func FormatToolArgs(toolName, rawArgs string) string {
	trimmed := strings.TrimSpace(rawArgs)
	if trimmed == "" {
		return ""
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(trimmed), &args); err != nil || len(args) == 0 {
		return ""
	}
	var summary string
	switch toolName {
	case "read_file", "edit_file", "multi_edit", "write_file":
		summary = stringArg(args, "path")
	case "read_output":
		summary = stringArg(args, "output_id")
	case "list_files":
		p := stringArg(args, "path")
		pat := stringArg(args, "pattern")
		switch {
		case p != "" && pat != "":
			summary = p + " " + pat
		case p != "":
			summary = p
		case pat != "":
			summary = pat
		}
	case "search":
		if q := stringArg(args, "query"); q != "" {
			summary = fmt.Sprintf("%q", q)
			if p := stringArg(args, "path"); p != "" {
				summary += " " + p
			}
		}
	case "run_command":
		if argv := stringSliceArg(args, "argv"); len(argv) > 0 {
			summary = strings.Join(argv, " ")
		}
	default:
		for _, k := range []string{"path", "query", "command", "url", "name"} {
			if v := stringArg(args, k); v != "" {
				summary = v
				break
			}
		}
	}
	summary = strings.Join(strings.Fields(summary), " ")
	const maxRunes = 120
	runes := []rune(summary)
	if len(runes) > maxRunes {
		summary = string(runes[:maxRunes-1]) + "…"
	}
	return summary
}

func stringArg(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok {
		return ""
	}
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func stringSliceArg(args map[string]any, key string) []string {
	v, ok := args[key]
	if !ok {
		return nil
	}
	xs, ok := v.([]any)
	if !ok || len(xs) == 0 {
		return nil
	}
	out := make([]string, 0, len(xs))
	for _, x := range xs {
		s, ok := x.(string)
		if !ok {
			return nil
		}
		out = append(out, s)
	}
	return out
}
