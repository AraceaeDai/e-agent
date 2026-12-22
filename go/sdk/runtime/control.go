package runtime

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

var (
	ErrBusy       = errors.New("agent already running")
	ErrNotRunning = errors.New("agent is not accepting input")
	ErrPending    = errors.New("drain pending inputs before starting another run")
	ErrNotYielded = errors.New("agent has no yielded batch or state to continue")
)

const (
	steer    = "steer"
	followUp = "follow_up"
)

type controlState struct {
	mu               sync.Mutex
	cancel           context.CancelFunc
	accepting        bool
	pausing          bool
	steering, follow []model.Message
	// Only the run goroutine stages a prefix and acknowledges it after saving.
	staged int
	kind   string
}

func (c *controlState) begin(ctx context.Context) (context.Context, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		return nil, ErrBusy
	}
	if len(c.steering)+len(c.follow) != 0 {
		return nil, ErrPending
	}
	ctx, c.cancel = context.WithCancel(ctx)
	c.accepting = true
	c.pausing = false
	return ctx, nil
}

func (c *controlState) closeInput() {
	c.mu.Lock()
	c.accepting = false
	c.mu.Unlock()
}

func (c *controlState) end() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cancel()
	c.cancel = nil
	c.accepting = false
	c.pausing = false
}

// Cancel requests cancellation once. The run owns cleanup and its terminal event.
func (a *Agent) Cancel() bool {
	c := &a.control
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.accepting {
		return false
	}
	c.accepting = false
	c.pausing = false
	c.cancel()
	return true
}

// Pause requests a clean checkpoint yield at the next safe tool or turn boundary
// without canceling in-flight operations. The run finishes with Status == Yielded.
func (a *Agent) Pause() bool {
	c := &a.control
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.accepting {
		return false
	}
	c.pausing = true
	return true
}

func (c *controlState) consumePause() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.pausing {
		return false
	}
	c.pausing = false
	return true
}

// Steer adds an instruction at the next boundary after all tool results.
func (a *Agent) Steer(text string) error { return a.control.enqueue(steer, text) }

// FollowUp queues a separate prompt for when the current work finishes.
func (a *Agent) FollowUp(text string) error { return a.control.enqueue(followUp, text) }

// SteerWithParts queues a multimodal instruction at the next tool boundary.
func (a *Agent) SteerWithParts(text string, parts ...model.ContentPart) error {
	return a.control.enqueue(steer, text, parts...)
}

// FollowUpWithParts queues a multimodal prompt after the current work.
func (a *Agent) FollowUpWithParts(text string, parts ...model.ContentPart) error {
	return a.control.enqueue(followUp, text, parts...)
}

func (c *controlState) enqueue(kind, text string, parts ...model.ContentPart) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.accepting {
		return ErrNotRunning
	}
	if strings.TrimSpace(text) == "" && len(parts) == 0 {
		return errors.New("empty input")
	}
	msg := model.Message{Role: "user", Text: text, Parts: append([]model.ContentPart(nil), parts...)}
	if kind == steer {
		c.steering = append(c.steering, msg)
	} else {
		c.follow = append(c.follow, msg)
	}
	return nil
}

// DrainPending takes unconsumed text and releases associated parts after Run.
// During a run it returns two nil slices and leaves both queues intact.
func (a *Agent) DrainPending() (steering, followUp []string) {
	c := &a.control
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		return nil, nil
	}
	for _, m := range c.steering {
		steering = append(steering, m.Text)
	}
	for _, m := range c.follow {
		followUp = append(followUp, m.Text)
	}
	c.steering, c.follow = nil, nil
	return
}

func (a *Agent) takeInputs(final bool) []model.Message {
	c := &a.control
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.accepting {
		return nil
	}
	messages := c.steering
	c.kind = steer
	if len(messages) == 0 && final {
		if len(c.follow) == 0 {
			c.accepting = false
			return nil
		}
		c.kind = followUp
		messages = c.follow[:1]
	}
	c.staged = len(messages)
	return append([]model.Message(nil), messages...)
}

func (a *Agent) inputsAccepted() {
	c := &a.control
	c.mu.Lock()
	queue := &c.steering
	if c.kind == followUp {
		queue = &c.follow
	}
	accepted := (*queue)[:c.staged]
	*queue = (*queue)[c.staged:]
	if len(*queue) == 0 {
		*queue = nil
	}
	c.mu.Unlock()
	for _, msg := range accepted {
		a.emit(event.Event{Kind: event.InputAccepted, InputKind: c.kind, Text: msg.Text})
	}
}
