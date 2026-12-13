package event

import (
	"time"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

// SchemaVersion is the current Event contract version.
const SchemaVersion = 1

// Status describes execution, independent of whether a command or test passed.
type Status string

const (
	Completed    Status = "completed"
	Failed       Status = "failed"
	Cancelled    Status = "cancelled"
	LimitReached Status = "limit_reached"
	Yielded      Status = "yielded"
)

type EventKind string

const (
	RunStarted       EventKind = "run_started"
	ModelDelta       EventKind = "model_delta"
	UsageReported    EventKind = "usage_reported"
	InputAccepted    EventKind = "input_accepted"
	BudgetEstimated  EventKind = "budget_estimated"
	CompactRequested EventKind = "compact_requested"
	ToolRequested    EventKind = "tool_requested"
	ToolOutput       EventKind = "tool_output"
	ToolResult       EventKind = "tool_result"
	Warning          EventKind = "warning"
	RunYielded       EventKind = "run_yielded"
	RunFinished      EventKind = "run_finished"
)

// Event is a synchronous notification. Sequence starts at one per Run.
// Warnings outside a run have no RunID or sequence.
type Event struct {
	Version   int
	Timestamp time.Time
	Delta     model.Delta
	// Usage is per request for UsageReported and cumulative for RunFinished.
	Usage model.Usage
	// InputKind is "steer" or "follow_up" for InputAccepted.
	InputKind                            string
	Kind                                 EventKind
	RunID, SessionID                     string
	ParentCallID                         string
	Sequence                             int
	Status                               Status
	CallID, Tool, Arguments, Text, Error string
	Metadata                             map[string]string
	Estimate, Reserve, Window            int
}
