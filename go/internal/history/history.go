package history

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/AraceaeDai/e-agent/go/internal/wirefmt"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
)

const foldPreviewBytes = 200

func View(a *session.Session, q []model.Message) []model.Message {
	if a.Cut == 0 && len(a.Folded) == 0 {
		return q
	}
	tail := q
	var out []model.Message
	if a.Cut > 0 {
		if a.Cut < len(q) {
			tail = q[a.Cut:]
		} else {
			tail = nil
		}
		out = make([]model.Message, 0, 1+len(tail))
		out = append(out, model.Message{Role: "assistant", Text: "Earlier conversation summary: " + a.Summary})
		// A cut inside a long turn keeps its user instruction verbatim.
		if a.Cut < len(a.History) && a.History[a.Cut].Role == "assistant" {
			for i := a.Cut - 1; i >= 0; i-- {
				if a.History[i].Role == "user" {
					out = append(out, a.History[i])
					break
				}
			}
		}
	} else {
		out = make([]model.Message, 0, len(tail))
	}
	for _, m := range tail {
		if m.Role == "tool" && m.ID != "" {
			if folded, ok := a.Folded[m.ID]; ok {
				m.Text = folded
			}
		}
		out = append(out, m)
	}
	return out
}

func Compact(ctx context.Context, a *session.Session, complete model.Model, save func() error) error {
	return CompactWithNote(ctx, a, complete, nil, save)
}

func CompactWithNote(ctx context.Context, a *session.Session, complete model.Model, keepNote func(*session.Session) string, save func() error) error {
	return CompactBudget(ctx, a, complete, Options{Budget: 32768, KeepNote: keepNote, Save: save})
}

type Options struct {
	Budget       int
	PendingInput bool
	Automatic    bool
	KeepNote     func(*session.Session) string
	Save         func() error
}

func summaryCut(a *session.Session, opts Options) int {
	h := a.History
	for i := len(h) - 1; i > a.Cut; i-- {
		if h[i].Role == "user" {
			return i
		}
	}
	// The loop commits a new input only after its first valid response.
	if opts.PendingInput && len(h) > a.Cut && h[len(h)-1].Role == "assistant" && len(h[len(h)-1].Calls) == 0 {
		return len(h)
	}
	// Keep the newest batch intact. Never separate calls from their results.
	if opts.Automatic {
		for i := len(h) - 1; i > max(a.Cut, 0); i-- {
			if h[i].Role == "assistant" && len(h[i].Calls) > 0 && h[i-1].Role == "tool" {
				return i
			}
		}
	}
	return a.Cut
}

func CompactBudget(ctx context.Context, a *session.Session, complete model.Model, opts Options) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	save := opts.Save
	cut := summaryCut(a, opts)
	if cut <= a.Cut {
		return foldTools(a, save)
	}
	old := View(a, a.History[:cut])
	before := Estimate(model.Request{Messages: old})
	req, err := summaryRequest(old, opts.Budget)
	if err != nil {
		return err
	}
	m, err := complete(ctx, req)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	prev := *a
	a.Cut = cut
	var note string
	if opts.KeepNote != nil {
		note = strings.TrimSpace(opts.KeepNote(a))
	}
	a.Summary, err = formatSummary(m, a.History[:cut], note, min(1024, opts.Budget/5, before/3))
	if err != nil {
		*a = prev
		return err
	}
	if Estimate(model.Request{Messages: View(a, a.History[:cut])}) >= before {
		*a = prev
		return errors.New("no useful shorter summary")
	}
	if len(a.Folded) > 0 {
		kept := map[string]string{}
		for _, msg := range a.History[a.Cut:] {
			if msg.Role == "tool" && msg.ID != "" {
				if v, ok := a.Folded[msg.ID]; ok {
					kept[msg.ID] = v
				}
			}
		}
		if len(kept) == 0 {
			a.Folded = nil
		} else {
			a.Folded = kept
		}
	}
	if save != nil {
		if err = save(); err != nil {
			*a = prev
			return err
		}
	}
	return nil
}

func PruneOlderTools(a *session.Session, keepRecent int, save func() error) (bool, error) {
	return PruneTokens(a, keepRecent, 0, save)
}

// PruneTokens folds oldest results until the estimated deficit is covered.
// A zero target folds all eligible results after a provider rejection.
func PruneTokens(a *session.Session, keepRecent, target int, save func() error) (bool, error) {
	if a == nil || a.Cut < 0 || a.Cut >= len(a.History) {
		return false, nil
	}
	if keepRecent < 0 {
		keepRecent = 0
	}
	toolIdxs := activeToolIndices(a)
	if len(toolIdxs) <= keepRecent {
		return false, nil
	}
	candidates := toolIdxs[:len(toolIdxs)-keepRecent]
	next, changed := foldIndices(a, candidates, target)
	if changed == 0 {
		return false, nil
	}
	prev := *a
	a.Folded = next

	if save != nil {
		if err := save(); err != nil {
			*a = prev
			return false, err
		}
	}
	return true, nil
}

func foldTools(a *session.Session, save func() error) error {
	for _, keep := range []int{1, 0} {
		changed, err := PruneOlderTools(a, keep, save)
		if changed || err != nil {
			return err
		}
	}
	return errors.New("no older complete turns or foldable tool outputs")
}

func activeToolIndices(a *session.Session) []int {
	var toolIdxs []int
	for i := a.Cut; i < len(a.History); i++ {
		m := a.History[i]
		if m.Role == "tool" && m.ID != "" {
			toolIdxs = append(toolIdxs, i)
		}
	}
	return toolIdxs
}

func foldIndices(a *session.Session, indices []int, target int) (map[string]string, int) {
	next := maps.Clone(a.Folded)
	if next == nil {
		next = map[string]string{}
	}
	changed, saved := 0, 0
	for _, i := range indices {
		m := a.History[i]
		if _, already := next[m.ID]; already {
			continue
		}
		folded, ok := foldToolText(m.Text)
		if !ok {
			continue
		}
		delta := weight(wirefmt.Encode(m.Text)) - weight(wirefmt.Encode(folded))
		if delta <= 0 {
			continue
		}
		next[m.ID] = folded
		changed++
		saved += delta
		if target > 0 && saved >= 8*target {
			break
		}
	}
	return next, changed
}

func foldToolText(text string) (string, bool) {
	if len(text) <= foldPreviewBytes {
		return "", false
	}
	folded := fmt.Sprintf("[folded tool output: %d bytes] %s", len(text), wirefmt.ClipLimit(text, foldPreviewBytes))
	if len(folded) >= len(text) {
		return "", false
	}
	return folded, true
}
