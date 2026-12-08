package output

import (
	"fmt"
	"io"
	"strings"

	"eagent/sdk/event"
)

// Turn displays provisional text as it arrives. Only the completed response
// and recorded command status determine the final report.
type Turn struct {
	out  io.Writer
	text strings.Builder
	open bool
}

func NewTurn(out io.Writer) *Turn { return &Turn{out: out} }

func (t *Turn) newline() {
	if t.open {
		fmt.Fprintln(t.out)
		t.open = false
	}
}

func (t *Turn) Event(e event.Event) {
	if e.Kind == event.ModelDelta {
		if s := e.Delta.Text; s != "" {
			if !t.open {
				fmt.Fprint(t.out, "Model: ")
				t.open = true
			}
			fmt.Fprint(t.out, s)
			t.text.WriteString(s)
		}
		return
	}
	t.newline()
	switch e.Kind {
	case event.BudgetEstimated, event.ToolRequested, event.InputAccepted:
		t.text.Reset()
	case event.UsageReported:
		fmt.Fprintf(t.out, "tokens: input %d, output %d, total %d\n", e.Usage.InputTokens, e.Usage.OutputTokens, e.Usage.TotalTokens)
	}
	Event(t.out, e)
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
