package runtime

import (
	"context"
	"strings"
	"time"

	"github.com/AraceaeDai/e-agent/go/internal/review"
	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
)

// Called only for pending approvals, after policy checks. Loop protection
// deliberately uses the original human approver directly.
func (a *Agent) reviewApproval(ctx context.Context, req policy.Request) (policy.Decision, error) {
	var task string
	for i := len(a.History) - 1; i >= 0; i-- {
		if a.History[i].Role == "user" {
			task = a.History[i].Text
			break
		}
	}
	notify := func(text string) {
		a.emit(event.Event{Kind: event.Warning, CallID: req.CallID, Tool: req.Tool, Text: text + " · " + req.Tool})
	}
	reason := "需人工审批"
	if q, ok := review.Request(a.Root, task, req); ok && a.Tools[req.Tool].Builtin && !a.Policy.EnforceAll() {
		notify("AI 审批中")
		checkCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		m, err := a.request(checkCtx, q, func(model.Delta) {})
		timedOut := checkCtx.Err() != nil
		cancel()
		if ctx.Err() != nil {
			return policy.Deny, ctx.Err()
		}
		switch {
		case err != nil || timedOut:
			reason = "AI 审批失败，需人工审批"
		case m.Role == "assistant" && strings.TrimSpace(m.Text) == "ALLOW_ONCE" && len(m.Calls) == 0 && len(m.Parts) == 0:
			notify("AI 已批准一次")
			return policy.AllowOnce, nil
		default:
			reason = "AI 未放行，需人工审批"
		}
	}
	if ctx.Err() != nil {
		return policy.Deny, ctx.Err()
	}
	if a.Approver == nil {
		notify(reason + "，无人确认，已拒绝")
		return policy.Deny, nil
	}
	notify(reason)
	return a.Approver(ctx, req)
}
