package runtime

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"

	"github.com/AraceaeDai/e-agent/go/sdk/core"
	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
)

var ErrStepLimit = core.ErrStepLimit

// Result keeps the model reply separate from session evidence and execution errors.
type Result struct {
	Usage            model.Usage
	RunID, SessionID string
	Status           event.Status
	Text             string
	Edited           bool
	LastCommand      string
	LastExit         *int
}

// Run executes one turn and queued inputs. A non-nil error can
// accompany a usable reply, for example when the final snapshot cannot be saved.
func (a *Agent) Run(ctx context.Context, input string) (Result, error) {
	ctx, err := a.control.begin(ctx)
	if err != nil {
		return Result{Status: event.Failed}, err
	}
	defer a.control.end()
	a.usage = model.Usage{}
	runID := rand.Text()
	if a.ID == "" {
		a.ID = rand.Text()
	}
	a.emitMu.Lock()
	a.runID = runID
	a.sequence = 0
	a.emitMu.Unlock()
	defer func() {
		a.emitMu.Lock()
		a.runID = ""
		a.emitMu.Unlock()
	}()
	if a.MaxRepeatCalls > 0 {
		a.loopGuard = policy.NewLoopDetector(a.MaxRepeatCalls)
	} else {
		a.loopGuard = nil
	}
	defer func() { a.loopGuard = nil }()
	a.emit(event.Event{Kind: event.RunStarted})
	text, err := a.loop(ctx, input)
	a.control.closeInput()
	if err == nil {
		err = ctx.Err()
	}
	r := Result{
		Usage: a.usage,
		RunID: runID, SessionID: a.ID, Text: text,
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
	end := event.Event{Kind: event.RunFinished, Status: r.Status, Text: text, Usage: r.Usage}
	if err != nil {
		end.Error = err.Error()
	}
	a.emit(end)
	return r, err
}
