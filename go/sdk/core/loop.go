// Package core runs model and tool turns using caller-supplied functions.
package core

import (
	"context"
	"errors"
	"sync"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

var ErrStepLimit = errors.New("stopped: model step limit")

// Loop calls its hooks synchronously. Treat message slices as read-only.
type Loop struct {
	// Limit bounds model requests, including those triggered by NextInput.
	Limit int
	// Complete is required. The caller supplies model settings and tool schemas.
	Complete func(context.Context, []model.Message) (model.Message, error)
	// Execute is required only for tool calls. The loop assigns result roles and IDs.
	Execute func(context.Context, model.Call) model.Message
	// CanParallel reports whether a call may execute concurrently with adjacent
	// parallelizable calls in the same batch.
	CanParallel func(model.Call) bool
	// BeforeTool may reject execution, for example if a checkpoint fails.
	BeforeTool func([]model.Message, model.Call) error
	// AfterTool sees each paired result, including skipped calls (started=false).
	AfterTool func(history []model.Message, call model.Call, started bool) error
	// NextInput may supply user messages between complete batches when budget
	// remains. An empty response ends the run if the model requested no tools.
	NextInput func(history []model.Message, final bool) ([]model.Message, error)
}

// Run returns the accumulated history even on failure. The initial input is
// committed with the first valid reply. Accepted tool calls always get results.
func (l Loop) Run(ctx context.Context, history []model.Message, input string) ([]model.Message, error) {
	if l.Complete == nil {
		return history, errors.New("missing model completion function")
	}
	seen := map[string]bool{}
	for _, m := range history {
		seen[m.ID] = true
		for _, c := range m.Calls {
			seen[c.ID] = true
		}
	}
	q := append(history[:len(history):len(history)], model.Message{Role: "user", Text: input})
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

// Once a call fails to start or checkpoint, finish pairing the batch without
// running any more tools. This keeps the history usable on the next request.
func (l Loop) batch(ctx context.Context, h []model.Message, calls []model.Call) ([]model.Message, error) {
	var stop error
	for i := 0; i < len(calls); {
		if stop == nil && l.Execute != nil && l.CanParallel != nil && l.CanParallel(calls[i]) {
			j := i + 1
			for j < len(calls) && l.CanParallel(calls[j]) {
				j++
			}
			if j-i >= 2 {
				approvedEnd := i
				for k := i; k < j; k++ {
					if err := ctx.Err(); err != nil {
						stop = err
						break
					}
					if l.BeforeTool != nil {
						if err := l.BeforeTool(h, calls[k]); err != nil {
							stop = err
							break
						}
					}
					if err := ctx.Err(); err != nil {
						stop = err
						break
					}
					approvedEnd = k + 1
				}
				if count := approvedEnd - i; count > 0 {
					results := make([]model.Message, count)
					var wg sync.WaitGroup
					wg.Add(count)
					for m := i; m < approvedEnd; m++ {
						idx := m - i
						call := calls[m]
						go func() {
							defer wg.Done()
							results[idx] = l.Execute(ctx, call)
						}()
					}
					wg.Wait()
					for m := i; m < approvedEnd; m++ {
						res := results[m-i]
						res.Role, res.ID, res.Calls = "tool", calls[m].ID, nil
						h = append(h, res)
						if l.AfterTool != nil {
							if err := l.AfterTool(h, calls[m], true); stop == nil && err != nil {
								stop = err
							}
						}
					}
					i = approvedEnd
					continue
				}
			}
		}

		c := calls[i]
		if stop == nil {
			stop = ctx.Err()
		}
		if stop == nil && l.Execute == nil {
			stop = errors.New("missing tool executor")
		}
		if stop == nil && l.BeforeTool != nil {
			stop = l.BeforeTool(h, c)
		}
		if stop == nil {
			stop = ctx.Err()
		}
		started := stop == nil
		var result model.Message
		if started {
			result = l.Execute(ctx, c)
		} else {
			result.Text = "not started: " + stop.Error()
		}
		result.Role, result.ID, result.Calls = "tool", c.ID, nil
		h = append(h, result)
		if l.AfterTool != nil {
			if err := l.AfterTool(h, c, started); stop == nil {
				stop = err
			}
		}
		i++
	}
	if stop != nil {
		return h, stop
	}
	return h, ctx.Err()
}
