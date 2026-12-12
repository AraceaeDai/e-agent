package runtime

import (
	"time"

	"github.com/AraceaeDai/e-agent/go/sdk/event"
)

func (a *Agent) emit(e event.Event) {
	if e.Version == 0 {
		e.Version = event.SchemaVersion
	}
	if e.Timestamp.IsZero() {
		e.Timestamp = time.Now().UTC()
	}
	a.emitMu.Lock()
	defer a.emitMu.Unlock()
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
