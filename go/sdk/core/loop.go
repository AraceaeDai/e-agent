// Package core runs model and tool turns using caller-supplied functions.
package core

import (
	"context"
	"errors"
	"sync"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

var (
	ErrStepLimit = errors.New("stopped: model step limit")
	// ErrYield suspends a run cleanly without fabricating "not started" tool
	// messages for remaining calls in the active batch, allowing a subsequent
	// Run with ResumePending=true to continue from the exact yielded call.
	ErrYield = errors.New("stopped: run yielded")
)

// PendingCalls inspects history and returns any unpaired trailing tool calls
// from the latest assistant turn. If all calls are paired, it returns nil.
func PendingCalls(history []model.Message) ([]model.Call, error) {
	var pending []model.Call
	for _, m := range history {
		if len(pending) > 0 {
			if m.Role != "tool" || m.ID != pending[0].ID {
				return nil, errors.New("invalid tool history")
			}
			pending = pending[1:]
		} else {
			if m.Role == "tool" {
				return nil, errors.New("unexpected tool result")
			}
			pending = m.Calls
		}
	}
	if len(pending) == 0 {
		return nil, nil
	}
	out := make([]model.Call, len(pending))
	copy(out, pending)
	return out, nil
}

// Loop calls its hooks synchronously. Treat message slices as read-only.
type Loop struct {
	// Limit bounds model requests, including those triggered by NextInput.
	Limit int
	// Complete is required. The caller supplies model settings and tool schemas.
	Complete func(context.Context, []model.Message) (model.Message, error)
	// Execute is required for tool calls unless ExecuteCall is provided.
	// The loop assigns result roles and IDs.
	Execute func(context.Context, model.Call) model.Message
	// ExecuteCall optionally executes a tool call and may return ErrYield (or an
	// error wrapping ErrYield) to suspend the batch before or during approval.
	ExecuteCall func(context.Context, model.Call) (model.Message, error)
	// ResumePending, when true, finishes any unpaired trailing tool calls in
	// history before requesting the next model completion, and skips appending an
	// empty user message when input == "".
	ResumePending bool
	// CanParallel reports whether a call may execute concurrently with adjacent
	// parallelizable calls in the same batch.
	CanParallel func(model.Call) bool
	// BeforeTool may reject execution, for example if a checkpoint fails, or
	// return ErrYield to pause before starting the tool.
	BeforeTool func([]model.Message, model.Call) error
	// AfterTool sees each paired result, including skipped calls (started=false),
	// and may return ErrYield to pause after recording the finished tool result.
	AfterTool func(history []model.Message, call model.Call, started bool) error
	// NextInput may supply user messages between complete batches when budget
	// remains. An empty response ends the run if the model requested no tools.
	NextInput func(history []model.Message, final bool) ([]model.Message, error)
}

func (l Loop) hasExecutor() bool {
	return l.ExecuteCall != nil || l.Execute != nil
}

func (l Loop) runTool(ctx context.Context, c model.Call) (model.Message, error) {
	if l.ExecuteCall != nil {
		return l.ExecuteCall(ctx, c)
	}
	return l.Execute(ctx, c), nil
}

// Run returns the accumulated history even on failure. The initial input is
// committed with the first valid reply. Accepted tool calls always get results
// unless execution suspends via ErrYield.
func (l Loop) Run(ctx context.Context, history []model.Message, input string) ([]model.Message, error) {
	return l.RunWithParts(ctx, history, input)
}

// RunWithParts adds ordered content blocks after the initial user text.
func (l Loop) RunWithParts(ctx context.Context, history []model.Message, input string, parts ...model.ContentPart) ([]model.Message, error) {
	user := model.Message{Role: "user", Text: input, Parts: append([]model.ContentPart(nil), parts...)}
	if l.Complete == nil {
		return history, errors.New("missing model completion function")
	}
	seen := map[string]bool{}
	for _, m := range history {
		if m.ID != "" {
			seen[m.ID] = true
		}
		for _, c := range m.Calls {
			if c.ID != "" {
				seen[c.ID] = true
			}
		}
	}

	var q []model.Message
	if l.ResumePending {
		pending, err := PendingCalls(history)
		if err != nil {
			return history, err
		}
		if len(pending) > 0 {
			history, err = l.batch(ctx, append([]model.Message(nil), history...), pending)
			if err != nil {
				return history, err
			}
		}
		q = append([]model.Message(nil), history...)
		if input != "" || len(parts) > 0 {
			q = append(q, user)
		} else if l.NextInput != nil {
			extra, err := l.NextInput(q, false)
			if err != nil {
				return q, err
			}
			history = append(q, extra...)
			q = history
		}
	} else {
		q = append(history[:len(history):len(history)], user)
	}

	for step := 0; step < l.Limit; step++ {
		if err := ctx.Err(); err != nil {
			return history, err
		}
		reply, err := l.Complete(ctx, q)
		if ctx.Err() != nil {
			return history, ctx.Err()
		}
		if err != nil {
			return history, err
		}
		for _, c := range reply.Calls {
			if c.ID == "" || seen[c.ID] {
				return history, errors.New("invalid or duplicate call ID")
			}
			seen[c.ID] = true
		}
		history, err = l.batch(ctx, append(q, reply), reply.Calls)
		if err != nil {
			return history, err
		}
		final := len(reply.Calls) == 0
		var extra []model.Message
		if step+1 < l.Limit && l.NextInput != nil {
			extra, err = l.NextInput(history, final)
			if err != nil {
				return history, err
			}
		}
		if final && len(extra) == 0 {
			return history, nil
		}
		history = append(history, extra...)
		q = history
	}
	return history, ErrStepLimit
}

// Once a call fails to start or checkpoint (with a non-yield error), finish
// pairing the batch without running any more tools. When ErrYield occurs,
// return the exact completed prefix so remaining calls can resume later.
func (l Loop) batch(ctx context.Context, h []model.Message, calls []model.Call) ([]model.Message, error) {
	var stop error
	for i := 0; i < len(calls); {
		if stop == nil && l.hasExecutor() && l.CanParallel != nil && l.CanParallel(calls[i]) {
			j := i + 1
			for j < len(calls) && l.CanParallel(calls[j]) {
				j++
			}
			if j-i >= 2 {
				approvedEnd := i
				var preErr error
				for k := i; k < j; k++ {
					if err := ctx.Err(); err != nil {
						preErr = err
						break
					}
					if l.BeforeTool != nil {
						if err := l.BeforeTool(h, calls[k]); err != nil {
							preErr = err
							break
						}
					}
					if err := ctx.Err(); err != nil {
						preErr = err
						break
					}
					approvedEnd = k + 1
				}
				if count := approvedEnd - i; count > 0 {
					type parallelRes struct {
						msg model.Message
						err error
					}
					results := make([]parallelRes, count)
					var wg sync.WaitGroup
					wg.Add(count)
					for m := i; m < approvedEnd; m++ {
						idx := m - i
						call := calls[m]
						go func() {
							defer wg.Done()
							msg, err := l.runTool(ctx, call)
							results[idx] = parallelRes{msg: msg, err: err}
						}()
					}
					wg.Wait()
					for m := i; m < approvedEnd; m++ {
						r := results[m-i]
						if r.err != nil && errors.Is(r.err, ErrYield) {
							// If an item at the boundary yielded, stop here without
							// recording uncommitted later items.
							return h, r.err
						}
						res := r.msg
						if r.err != nil && res.Text == "" {
							res.Text = "error: " + r.err.Error()
						}
						res.Role, res.ID, res.Calls = "tool", calls[m].ID, nil
						h = append(h, res)
						if l.AfterTool != nil {
							if err := l.AfterTool(h, calls[m], true); err != nil {
								if errors.Is(err, ErrYield) {
									return h, err
								}
								if stop == nil {
									stop = err
								}
							}
						}
					}
					i = approvedEnd
					if preErr != nil {
						if errors.Is(preErr, ErrYield) {
							return h, preErr
						}
						stop = preErr
					}
					continue
				}
				if preErr != nil {
					if errors.Is(preErr, ErrYield) {
						return h, preErr
					}
					stop = preErr
				}
			}
		}

		c := calls[i]
		if stop == nil {
			stop = ctx.Err()
		}
		if stop == nil && !l.hasExecutor() {
			stop = errors.New("missing tool executor")
		}
		if stop == nil && l.BeforeTool != nil {
			if err := l.BeforeTool(h, c); err != nil {
				if errors.Is(err, ErrYield) {
					return h, err
				}
				stop = err
			}
		}
		if stop == nil {
			stop = ctx.Err()
		}
		started := stop == nil
		var result model.Message
		if started {
			var execErr error
			result, execErr = l.runTool(ctx, c)
			if execErr != nil {
				if errors.Is(execErr, ErrYield) {
					return h, execErr
				}
				if result.Text == "" {
					result.Text = "error: " + execErr.Error()
				}
			}
		} else {
			result.Text = "not started: " + stop.Error()
		}
		result.Role, result.ID, result.Calls = "tool", c.ID, nil
		h = append(h, result)
		if l.AfterTool != nil {
			if err := l.AfterTool(h, c, started); err != nil {
				if errors.Is(err, ErrYield) {
					return h, err
				}
				if stop == nil {
					stop = err
				}
			}
		}
		i++
	}
	if stop != nil {
		return h, stop
	}
	return h, ctx.Err()
}
