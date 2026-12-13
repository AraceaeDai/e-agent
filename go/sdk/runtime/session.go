package runtime

import (
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
)

func (a *Agent) save() error {
	if err := a.Session.Save(a.Dir, a.Root); err != nil {
		return err
	}
	if a.SaveHook != nil {
		snap, err := a.Session.MarshalSnapshot()
		if err != nil {
			return err
		}
		if err := a.SaveHook(snap); err != nil {
			return err
		}
	}
	return nil
}

// Snapshot serializes the agent's current session state into portable JSON bytes
// when idle.
func (a *Agent) Snapshot() ([]byte, error) {
	a.control.mu.Lock()
	defer a.control.mu.Unlock()
	if a.control.cancel != nil {
		return nil, ErrBusy
	}
	return a.Session.MarshalSnapshot()
}

// RestoreSnapshot loads portable session bytes when idle. Yielded snapshots keep
// unpaired trailing tool calls intact so Agent.Continue can execute them.
func (a *Agent) RestoreSnapshot(data []byte) ([]model.Message, error) {
	a.control.mu.Lock()
	defer a.control.mu.Unlock()
	if a.control.cancel != nil {
		return nil, ErrBusy
	}
	pending, err := a.Session.RestoreSnapshot(data)
	if err == nil && !a.Session.Yielded && a.Policy != nil {
		a.Policy.ResetSession()
	}
	return pending, err
}

// Resume restores the session from local Dir without replaying crash-interrupted tools.
func (a *Agent) Resume(id string) ([]model.Message, error) {
	a.control.mu.Lock()
	defer a.control.mu.Unlock()
	if a.control.cancel != nil {
		return nil, ErrBusy
	}
	pending, err := a.Session.Restore(a.Dir, a.Root, id)
	if err == nil && !a.Session.Yielded && a.Policy != nil {
		a.Policy.ResetSession()
	}
	return pending, err
}

func (a *Agent) NewSession() error {
	a.control.mu.Lock()
	defer a.control.mu.Unlock()
	if a.control.cancel != nil {
		return ErrBusy
	}
	var next session.Session
	if err := next.Save(a.Dir, a.Root); err != nil {
		return err
	}
	a.Session = next
	if a.SaveHook != nil {
		snap, err := a.Session.MarshalSnapshot()
		if err != nil {
			return err
		}
		if err := a.SaveHook(snap); err != nil {
			return err
		}
	}
	if a.Policy != nil {
		a.Policy.ResetSession()
	}
	return nil
}
