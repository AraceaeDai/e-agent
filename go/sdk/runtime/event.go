package runtime

import (
	"time"

	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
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

func (a *Agent) resetUsage() {
	a.usageMu.Lock()
	a.usage = model.Usage{}
	a.usageMu.Unlock()
}

func (a *Agent) addUsage(u model.Usage) {
	a.usageMu.Lock()
	a.usage.Add(u)
	if u.Model != "" {
		if a.UsageByModel == nil {
			a.UsageByModel = make(map[string]model.Usage)
		}
		total := a.UsageByModel[u.Model]
		total.Add(u)
		a.UsageByModel[u.Model] = total
	}
	a.usageMu.Unlock()
}

func (a *Agent) totalUsage() model.Usage {
	a.usageMu.Lock()
	defer a.usageMu.Unlock()
	return a.usage
}

func (a *Agent) setCallMeta(callID string, meta map[string]string) {
	if callID == "" || len(meta) == 0 {
		return
	}
	a.metaMu.Lock()
	if a.callMeta == nil {
		a.callMeta = make(map[string]map[string]string)
	}
	a.callMeta[callID] = meta
	a.metaMu.Unlock()
}

func (a *Agent) popCallMeta(callID string) map[string]string {
	if callID == "" {
		return nil
	}
	a.metaMu.Lock()
	defer a.metaMu.Unlock()
	if a.callMeta == nil {
		return nil
	}
	m := a.callMeta[callID]
	delete(a.callMeta, callID)
	return m
}
