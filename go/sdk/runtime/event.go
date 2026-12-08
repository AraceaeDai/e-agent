package runtime

import (
	"eagent/sdk/event"
)

func (a *Agent) emit(e event.Event) {
	e.RunID = a.runID
	e.SessionID = a.ID
	if a.runID != "" {
		a.sequence++
		e.Sequence = a.sequence
	}
	if a.OnEvent != nil {
		a.OnEvent(e)
	}
}
