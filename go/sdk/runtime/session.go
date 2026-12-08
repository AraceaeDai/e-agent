package runtime

import (
	"eagent/sdk/model"
	"eagent/sdk/session"
)

func (a *Agent) save() error { return a.Session.Save(a.Dir, a.Root) }

// Resume restores the session without replaying interrupted tools.
func (a *Agent) Resume(id string) ([]model.Message, error) {
	a.control.mu.Lock()
	defer a.control.mu.Unlock()
	if a.control.cancel != nil {
		return nil, ErrBusy
	}
	return a.Session.Restore(a.Dir, a.Root, id)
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
	return nil
}
