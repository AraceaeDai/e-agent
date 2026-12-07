package agent

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
)

// Status describes execution, independent of whether a command or test passed.
type Status string

const (
	Completed    Status = "completed"
	Failed       Status = "failed"
	Cancelled    Status = "cancelled"
	LimitReached Status = "limit_reached"
)

var ErrStepLimit = errors.New("stopped: model step limit")

// Result keeps the model reply separate from session evidence and execution errors.
type Result struct {
	RunID, SessionID string
	Status           Status
	Text             string
	Edited           bool
	LastCommand      string
	LastExit         *int
}

// Run executes one turn. Serialize calls on each Agent. A non-nil error can
// accompany a usable reply, for example when the final snapshot cannot be saved.
func (a *Agent) Run(ctx context.Context, input string) (Result, error) {
	if a.runID != "" {
		return Result{Status: Failed}, errors.New("agent already running")
	}
	a.runID = rand.Text()
	a.sequence = 0
	defer func() { a.runID = "" }()
	if a.ID == "" {
		a.ID = rand.Text()
	}
	a.emit(Event{Kind: RunStarted})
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
		r.Status = Failed
	} else {
		switch {
		case err == nil:
			r.Status = Completed
		case ctx.Err() != nil && errors.Is(err, ctx.Err()):
			r.Status = Cancelled
		case errors.Is(err, ErrStepLimit):
			r.Status = LimitReached
		default:
			r.Status = Failed
		}
	}
	end := Event{Kind: RunFinished, Status: r.Status, Text: text}
	if err != nil {
		end.Error = err.Error()
	}
	a.emit(end)
	return r, err
}
