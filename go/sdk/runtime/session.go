package runtime

import (
	"errors"

	"eagent/sdk/model"
	"eagent/sdk/session"
)

func (a *Agent) save() error { return a.Session.Save(a.Dir, a.Root) }

// Resume restores the session without replaying interrupted tools.
func (a *Agent) Resume(id string) ([]model.Message, error) {
	if a.runID != "" {
		return nil, errors.New("cannot resume during a run")
	}
	return a.Session.Restore(a.Dir, a.Root, id)
}

func (a *Agent) NewSession() error {
	if a.runID != "" {
		return errors.New("cannot reset during a run")
	}
	var next session.Session
	if err := next.Save(a.Dir, a.Root); err != nil {
		return err
	}
	a.Session = next
	return nil
}
