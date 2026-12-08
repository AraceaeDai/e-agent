package event

// Status describes execution, independent of whether a command or test passed.
type Status string

const (
	Completed    Status = "completed"
	Failed       Status = "failed"
	Cancelled    Status = "cancelled"
	LimitReached Status = "limit_reached"
)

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
