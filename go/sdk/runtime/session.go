package runtime

import (
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
)

func (a *Agent) save() error { return a.Session.Save(a.Dir, a.Root) }

// Resume restores the session without replaying interrupted tools.
func (a *Agent) Resume(id string) ([]model.Message, error) {
	a.control.mu.Lock()
	defer a.control.mu.Unlock()
	if a.control.cancel != nil {
		return nil, ErrBusy
	}
	pending, err := a.Session.Restore(a.Dir, a.Root, id)
	if err == nil && a.Policy != nil {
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
	if a.Policy != nil {
		a.Policy.ResetSession()
	}
	return nil
}
