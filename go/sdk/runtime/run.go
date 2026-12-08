package runtime

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"

	"eagent/sdk/event"
)

var ErrStepLimit = errors.New("stopped: model step limit")

// Result keeps the model reply separate from session evidence and execution errors.
type Result struct {
	RunID, SessionID string
	Status           event.Status
	Text             string
	Edited           bool
	LastCommand      string
	LastExit         *int
}

// Run executes one turn. Serialize calls on each Agent. A non-nil error can
// accompany a usable reply, for example when the final snapshot cannot be saved.
func (a *Agent) Run(ctx context.Context, input string) (Result, error) {
	if a.runID != "" {
		return Result{Status: event.Failed}, errors.New("agent already running")
	}
	a.runID = rand.Text()
	a.sequence = 0
	defer func() { a.runID = "" }()
	if a.ID == "" {
		a.ID = rand.Text()
	}
	a.emit(event.Event{Kind: event.RunStarted})
	text, err := a.loop(ctx, input)
	r := Result{
		RunID: a.runID, SessionID: a.ID, Text: text,
		Edited: a.Edited, LastCommand: a.LastCommand,
	}
	if a.LastExit != nil {
		exit := *a.LastExit
		r.LastExit = &exit
	}
	a.Stop = text
	if err != nil {
		a.Stop = err.Error()
	}
	if e := a.save(); e != nil {
		err = errors.Join(err, fmt.Errorf("save failed: %w", e))
		r.Status = event.Failed
	} else {
		switch {
		case err == nil:
			r.Status = event.Completed
		case ctx.Err() != nil && errors.Is(err, ctx.Err()):
			r.Status = event.Cancelled
		case errors.Is(err, ErrStepLimit):
			r.Status = event.LimitReached
		default:
			r.Status = event.Failed
		}
	}
	end := event.Event{Kind: event.RunFinished, Status: r.Status, Text: text}
	if err != nil {
		end.Error = err.Error()
	}
	a.emit(end)
	return r, err
}
