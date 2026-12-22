package output

import (
	"fmt"
	"io"
	"strings"

	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

// Turn displays provisional text as it arrives. Only the completed response
// and recorded command status determine the final report.
type Turn struct {
	out       io.Writer
	text      strings.Builder
	open      bool
	modelOpen bool
}

func NewTurn(out io.Writer) *Turn { return &Turn{out: out} }

func (t *Turn) newline() {
	if t.open {
		fmt.Fprintln(t.out)
		t.open = false
		t.modelOpen = false
	}
}

func (t *Turn) Event(e event.Event) {
	if e.Kind == event.ModelDelta {
		if s := e.Delta.Text; s != "" {
			if t.open && !t.modelOpen {
				t.newline()
			}
			if !t.modelOpen {
				fmt.Fprint(t.out, "Model: ")
				t.open = true
				t.modelOpen = true
			}
			fmt.Fprint(t.out, s)
			t.text.WriteString(s)
		}
		return
	}
	if e.Kind == event.ToolOutput {
		if e.Text != "" {
			if t.modelOpen {
				t.newline()
			}
			fmt.Fprint(t.out, e.Text)
			t.open = !strings.HasSuffix(e.Text, "\n")
		}
		return
	}
	t.newline()
	switch e.Kind {
	case event.BudgetEstimated, event.ToolRequested, event.InputAccepted:
		t.text.Reset()
	case event.UsageReported:
		fmt.Fprintf(t.out, "tokens: input %d, output %d, total %d%s\n", e.Usage.InputTokens, e.Usage.OutputTokens, e.Usage.TotalTokens, formatUsageExtras(e.Usage))
	case event.RunFinished:
		if c := e.Usage.Cost; c.Priced > 0 && c.Priced+c.Unpriced > 1 {
			fmt.Fprintln(t.out, "本轮预估费用", CostLabel(c))
		}
	}
	Event(t.out, e)
}

func formatUsageExtras(u model.Usage) string {
	var parts []string
	if u.CachedTokens > 0 {
		parts = append(parts, fmt.Sprintf("cached %d", u.CachedTokens))
	}
	if u.ReasoningTokens > 0 {
		parts = append(parts, fmt.Sprintf("reasoning %d", u.ReasoningTokens))
	}
	if label := CostLabel(u.Cost); label != "" {
		parts = append(parts, "cost "+label)
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, ", ") + ")"
}

func (t *Turn) Finish(text, status string, edited bool, err error) {
	t.newline()
	if t.text.Len() == 0 || t.text.String() != text {
		fmt.Fprintln(t.out, Result(text, status, edited, err))
		return
	}
	if note, failed := evidence(status, edited); note != "" {
		if failed {
			note += " (model response unverified)"
		}
		fmt.Fprintln(t.out, note)
	}
	if err != nil {
		fmt.Fprintln(t.out, err)
	}
}
