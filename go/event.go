package agent

type EventKind string

const (
	RunStarted       EventKind = "run_started"
	BudgetEstimated  EventKind = "budget_estimated"
	CompactRequested EventKind = "compact_requested"
	ToolRequested    EventKind = "tool_requested"
	ToolResult       EventKind = "tool_result"
	Warning          EventKind = "warning"
	RunFinished      EventKind = "run_finished"
)

// Event is a synchronous notification. Sequence starts at one per Run.
// Warnings outside a run have no RunID or sequence.
type Event struct {
	Kind                      EventKind
	RunID, SessionID          string
	Sequence                  int
	Status                    Status
	CallID, Tool, Text, Error string
	Estimate, Reserve, Window int
}

func (a *Agent) emit(e Event) {
	e.RunID = a.runID
	e.SessionID = a.ID
	if a.runID != "" {
		a.sequence++
		e.Sequence = a.sequence
	}
	if a.OnEvent != nil {
		a.OnEvent(e)
	} else if a.Out != nil {
		renderEvent(a.Out, e)
	}
}
