package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/AraceaeDai/e-agent/go/internal/output"
	"github.com/AraceaeDai/e-agent/go/sdk"
)

type approval struct {
	req    sdk.ApprovalRequest
	reply  chan sdk.ApprovalDecision
	choice sdk.ApprovalDecision
}
type finished struct {
	result  sdk.Result
	err     error
	compact bool
}

func (m *model) wait() tea.Cmd {
	return func() tea.Msg {
		select {
		case msg := <-m.events:
			return msg
		case <-m.ctx.Done():
			return nil
		}
	}
}
func (m *model) close() {
	m.stop()
	m.work.Wait()
	if m.ownsPolicy {
		m.agent.Policy = nil
	}
}

// The worker owns the session until finished. Only concurrent control methods
// may be called from the UI while it runs.
func (m *model) start(input string) tea.Cmd {
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancel = cancel
	m.busy = true
	m.notice = ""
	m.live = -1
	m.offset = 0
	m.tokens = 0
	m.cached = 0
	m.reasoning = 0
	compact := input == "/compact"
	if !compact {
		m.add("你", input)
	}
	a := m.agent
	send := func(v tea.Msg) {
		select {
		case m.events <- v:
		case <-m.ctx.Done():
		}
	}
	m.work.Add(1)
	go func() {
		defer m.work.Done()
		defer cancel()
		oldEvent, oldApprove, oldApprover := a.OnEvent, a.Approve, a.Approver
		a.OnEvent = func(e sdk.Event) { send(e) }
		a.Approver = func(reqCtx context.Context, req sdk.ApprovalRequest) (sdk.ApprovalDecision, error) {
			if err := reqCtx.Err(); err != nil {
				return sdk.Deny, err
			}
			q := &approval{req: req, reply: make(chan sdk.ApprovalDecision, 1)}
			select {
			case m.events <- q:
			case <-reqCtx.Done():
				return sdk.Deny, reqCtx.Err()
			case <-ctx.Done():
				return sdk.Deny, ctx.Err()
			}
			select {
			case dec := <-q.reply:
				if err := reqCtx.Err(); err != nil {
					return sdk.Deny, err
				}
				if err := ctx.Err(); err != nil {
					return sdk.Deny, ctx.Err()
				}
				return dec, nil
			case <-reqCtx.Done():
				return sdk.Deny, reqCtx.Err()
			case <-ctx.Done():
				return sdk.Deny, ctx.Err()
			}
		}
		f := finished{compact: compact}
		if compact {
			f.err = a.Compact(ctx)
		} else {
			f.result, f.err = a.Run(ctx, input)
		}
		a.OnEvent, a.Approve, a.Approver = oldEvent, oldApprove, oldApprover
		send(f)
	}()
	return m.wait()
}

func (m *model) receive(e sdk.Event) {
	switch e.Kind {
	case sdk.ModelDelta:
		if e.Delta.Text != "" {
			if m.live < 0 {
				m.add("e-agent", "")
				m.live = len(m.items) - 1
			}
			m.items[m.live].body += e.Delta.Text
		}
	case sdk.BudgetEstimated:
		m.estimate = e.Estimate
		m.window = e.Window
	case sdk.UsageReported:
		m.tokens += e.Usage.TotalTokens
		m.cached += e.Usage.CachedTokens
		m.reasoning += e.Usage.ReasoningTokens
	case sdk.ToolRequested:
		m.live = -1
		m.add("工具", e.Tool)
		it := &m.items[len(m.items)-1]
		it.id = e.CallID
		it.args = output.FormatToolArgs(e.Tool, e.Arguments)
	case sdk.ToolOutput:
		if e.Text == "" {
			return
		}
		for i := len(m.items) - 1; i >= 0; i-- {
			if m.items[i].id == e.CallID && e.CallID != "" {
				m.items[i].detail = clipLiveOutput(m.items[i].detail + e.Text)
				return
			}
		}
	case sdk.ToolResult:
		for i := len(m.items) - 1; i >= 0; i-- {
			if m.items[i].id == e.CallID && e.CallID != "" {
				m.items[i].detail = e.Text
				m.items[i].done = true
				return
			}
		}
		m.add("工具结果", e.Text)
	case sdk.InputAccepted:
		m.live = -1
		m.add("你", e.Text)
	case sdk.Warning:
		m.add("提醒", e.Text)
	case sdk.CompactRequested:
		m.add("上下文", "正在压缩历史")
	}
}
func (m *model) finish(f finished) {
	m.busy = false
	m.ask = nil
	m.notice = ""
	m.offset = 0
	if f.compact && f.err == nil {
		m.add("上下文", "已压缩历史")
	}
	r := f.result
	if r.Text != "" {
		if m.live >= 0 {
			m.items[m.live].body = r.Text
		} else {
			m.add("e-agent", r.Text)
		}
	} else if f.err != nil && m.live >= 0 {
		m.items[m.live].label = "未完成"
	}
	if r.LastCommand != "" {
		note := r.LastCommand
		label := "最近命令"
		if r.LastExit != nil {
			raw, _, _ := strings.Cut(strings.TrimPrefix(note, "FAILED: "), " exit=")
			var command struct{ Argv []string }
			if json.Unmarshal([]byte(raw), &command) == nil && len(command.Argv) > 0 {
				args, _ := json.Marshal(command.Argv)
				note = fmt.Sprintf("%s   ·   退出码 %d", args, *r.LastExit)
			}
			if *r.LastExit != 0 {
				label = "提醒"
				note = "最近命令失败  " + note
			}
		}
		m.add(label, note)
	} else if r.Edited {
		m.add("提醒", "修改后尚无命令验证结果")
	}
	if f.err != nil {
		m.add("提醒", f.err.Error())
	}
	steer, follow := m.agent.DrainPending()
	for _, s := range append(steer, follow...) {
		m.add("未发送", s)
	}
	m.live = -1
}
func (m *model) queue(s string, follow bool) bool {
	var err error
	if follow {
		err = m.agent.FollowUp(s)
	} else {
		err = m.agent.Steer(s)
	}
	if err != nil {
		m.notice = err.Error()
		return false
	}
	m.editor.Reset()
	m.notice = "已排队"
	return true
}

const maxLiveOutputBytes = 4096

func clipLiveOutput(s string) string {
	if len(s) <= maxLiveOutputBytes {
		return s
	}
	start := len(s) - maxLiveOutputBytes
	for start < len(s) && (s[start]&0xC0) == 0x80 {
		start++
	}
	return "…" + s[start:]
}
func (m *model) restore() {
	m.items = nil
	m.offset = 0
	m.estimate = 0
	m.tokens = 0
	m.cached = 0
	m.reasoning = 0
	for _, v := range m.agent.History {
		switch v.Role {
		case "user":
			m.add("你", v.Text)
		case "assistant":
			if v.Text != "" {
				m.add("e-agent", v.Text)
			}
			for _, c := range v.Calls {
				m.receive(sdk.Event{Kind: sdk.ToolRequested, Tool: c.Fn.Name, CallID: c.ID, Arguments: c.Fn.Arguments})
			}
		case "tool":
			m.receive(sdk.Event{Kind: sdk.ToolResult, CallID: v.ID, Text: v.Text})
		}
	}
}
