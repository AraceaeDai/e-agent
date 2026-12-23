package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/AraceaeDai/e-agent/go/internal/interactive"
	"github.com/AraceaeDai/e-agent/go/internal/output"
	"github.com/AraceaeDai/e-agent/go/internal/review"
	"github.com/AraceaeDai/e-agent/go/sdk"
)

type approval struct {
	onceOnly bool
	req      sdk.ApprovalRequest
	reply    chan sdk.ApprovalDecision
	choice   sdk.ApprovalDecision
}

type finished struct {
	result  sdk.Result
	err     error
	compact bool
	shell   bool
}

type queuedEntry struct {
	kind, text string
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

func (m *model) closeLiveCells() {
	if m.live >= 0 && m.live < len(m.items) {
		m.items[m.live].done = true
	}
	m.live = -1
	if m.liveReasoning >= 0 && m.liveReasoning < len(m.items) {
		m.items[m.liveReasoning].done = true
	}
	m.liveReasoning = -1
}

// The worker owns the session until finished. Only concurrent control methods
// may be called from the UI while it runs.
func (m *model) start(input string) tea.Cmd {
	return m.startTurn(input, input, m.project.Enabled())
}

// Resolve only the original input. A project template may contain its own @paths.
func (m *model) startTurn(raw, input string, autoReview bool) tea.Cmd {
	shell := strings.HasPrefix(raw, "!")
	var parts []sdk.ContentPart
	var err error
	if !shell {
		parts, err = m.clips.Load(m.root, raw, nil)
	}
	if err != nil {
		m.notice = err.Error()
		m.editor.SetValue(raw)
		m.editor.CursorEnd()
		m.resize(m.width, m.height)
		return nil
	}
	m.clips = nil
	ctx, cancel := context.WithCancel(m.ctx)
	if autoReview && !shell {
		ctx = review.Enable(ctx)
	}
	m.cancel = cancel
	m.runningSessionID = m.agent.ID
	m.busy = true
	m.busySince = time.Now()
	m.tickFrame = 0
	m.notice = ""
	m.live = -1
	m.liveReasoning = -1
	m.offset = 0
	m.tokens = 0
	m.cached = 0
	m.reasoning = 0
	m.telemetryNotice = ""
	m.lastDoneDuration = 0
	m.gitDirtyAfterTool = false
	m.telemetry.StartRun(time.Now())
	m.pendingQueue = nil
	compact := input == "/compact"
	if shell {
		m.statusStage = "本地命令"
		m.add("终端", raw)
	} else if compact {
		m.statusStage = "压缩历史"
	} else {
		m.statusStage = "准备中"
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
			q := &approval{req: req, reply: make(chan sdk.ApprovalDecision, 1), onceOnly: m.project.Enabled()}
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
		f := finished{compact: compact, shell: shell}
		if shell {
			f.result, f.err = interactive.Shell(ctx, a, raw)
		} else if compact {
			f.err = a.Compact(ctx)
		} else {
			f.result, f.err = a.RunWithParts(ctx, input, parts...)
		}
		a.OnEvent, a.Approve, a.Approver = oldEvent, oldApprove, oldApprover
		send(f)
	}()
	if m.inline && !m.transcriptOverlay && !m.pendingInlineFlush {
		if f := m.flushInlineCmd(); f != nil {
			return tea.Batch(f, m.wait())
		}
	}
	return m.wait()
}

func (m *model) receive(e sdk.Event) {
	switch e.Kind {
	case sdk.ModelDelta:
		m.telemetry.OnDelta(e.Delta)
		if e.Delta.Reasoning != "" {
			if m.liveReasoning < 0 || m.items[m.liveReasoning].parentID != e.ParentCallID {
				if m.liveReasoning >= 0 && m.liveReasoning < len(m.items) {
					m.items[m.liveReasoning].done = true
				}
				m.liveReasoning = m.addLive(cellReasoning, "思考", e.ParentCallID)
			}
			m.items[m.liveReasoning].body += e.Delta.Reasoning
			m.statusStage = "思考中"
		}
		if e.Delta.Text != "" {
			if m.liveReasoning >= 0 && m.liveReasoning < len(m.items) {
				m.items[m.liveReasoning].done = true
				m.liveReasoning = -1
			}
			if m.live < 0 || m.items[m.live].parentID != e.ParentCallID {
				if m.live >= 0 && m.live < len(m.items) {
					m.items[m.live].done = true
				}
				m.live = m.addLive(cellMessage, "e-agent", e.ParentCallID)
			}
			m.items[m.live].body += e.Delta.Text
			m.statusStage = "生成回复"
		}
	case sdk.BudgetEstimated:
		m.estimate = e.Estimate
		m.window = e.Window
	case sdk.UsageReported:
		m.tokens += e.Usage.TotalTokens
		m.cached += e.Usage.CachedTokens
		m.reasoning += e.Usage.ReasoningTokens
		m.sessionUsage.Add(e.Usage)
		m.telemetry.OnUsage(e.Usage)
	case sdk.ToolRequested:
		m.closeLiveCells()
		m.telemetry.OnToolStart()
		m.items = append(m.items, item{
			kind:      cellTool,
			label:     "工具",
			body:      e.Tool,
			id:        e.CallID,
			parentID:  e.ParentCallID,
			args:      output.FormatToolArgs(e.Tool, e.Arguments),
			startedAt: time.Now(),
			done:      false,
		})
		m.statusStage = "执行 " + single(e.Tool)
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
		m.statusStage = "等待模型"
		m.telemetry.OnToolEnd()
		if !isReadOnlyTool(e.Tool) || e.Tool == "run_command" {
			m.gitDirtyAfterTool = true
		}
		for i := len(m.items) - 1; i >= 0; i-- {
			if m.items[i].id == e.CallID && e.CallID != "" {
				m.items[i].detail = e.Text
				if !m.items[i].startedAt.IsZero() {
					m.items[i].duration = time.Since(m.items[i].startedAt)
				}
				m.items[i].done = true
				return
			}
		}
		m.add("工具结果", e.Text)
	case sdk.InputAccepted:
		m.closeLiveCells()
		m.dequeuePending(e.InputKind, e.Text)
		m.add("你", e.Text)
	case sdk.Warning:
		m.add("提醒", e.Text)
	case sdk.CompactRequested:
		m.statusStage = "压缩历史"
		m.add("上下文", "正在压缩历史")
	}
}

func (m *model) dequeuePending(kind, text string) {
	if len(m.pendingQueue) == 0 {
		return
	}
	if kind != "" {
		for i, q := range m.pendingQueue {
			if q.kind == kind && q.text == text {
				m.pendingQueue = append(m.pendingQueue[:i], m.pendingQueue[i+1:]...)
				return
			}
		}
	}
	for i, q := range m.pendingQueue {
		if q.text == text {
			m.pendingQueue = append(m.pendingQueue[:i], m.pendingQueue[i+1:]...)
			return
		}
	}
}

func (m *model) finish(f finished) {
	if !f.shell && (f.result.Text != "" || (f.compact && f.err == nil)) {
		m.sessionUsage.HasReply = true
	}
	summary, hasSummary := m.telemetry.FinishRun()
	if hasSummary && !f.shell {
		m.lastDoneDuration = summary.TotalDuration
		if m.uiCfg.Telemetry.Enabled && !f.compact {
			m.telemetryNotice = formatTurnTelemetry(summary, m.uiCfg.Telemetry, resolveGlyphs(m.uiCfg.IconMode))
		}
	}
	m.busy = false
	m.ask = nil
	m.notice = ""
	m.offset = 0
	m.busySince = time.Time{}
	m.statusStage = ""
	m.pendingQueue = nil
	if m.liveReasoning >= 0 && m.liveReasoning < len(m.items) {
		m.items[m.liveReasoning].done = true
	}
	m.liveReasoning = -1
	if f.compact && f.err == nil {
		m.add("上下文", "已压缩历史")
	}
	r := f.result
	if f.shell {
		if r.Text != "" {
			m.add("命令结果", r.Text)
		}
		m.gitDirtyAfterTool = true
	} else if r.Text != "" {
		if m.live >= 0 {
			m.items[m.live].body = r.Text
			m.items[m.live].done = true
		} else {
			m.add("e-agent", r.Text)
		}
	} else if f.err != nil && m.live >= 0 {
		m.items[m.live].label = "未完成"
		m.items[m.live].done = true
	} else if m.live >= 0 {
		m.items[m.live].done = true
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
	parts, err := m.clips.Load(m.root, s, nil)
	if err != nil {
		m.notice = err.Error()
		return false
	}
	kind := "steer"
	if follow {
		kind = "follow_up"
		err = m.agent.FollowUpWithParts(s, parts...)
	} else {
		err = m.agent.SteerWithParts(s, parts...)
	}
	if err != nil {
		m.notice = err.Error()
		return false
	}
	m.pendingQueue = append(m.pendingQueue, queuedEntry{kind: kind, text: s})
	m.clips = nil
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

func (m *model) restoreUsage() {
	m.sessionUsage = sessionUsage{HasReply: len(m.agent.History) > 0}
	for _, u := range m.agent.UsageByModel {
		m.sessionUsage.Add(u)
	}
	// A per-model aggregate is not the latest request's cache hit rate.
	m.sessionUsage.HasLatestCache = false
}

func (m *model) restore() {
	m.items = nil
	m.offset = 0
	m.flushedCount = 0
	m.pendingQueue = nil
	m.live = -1
	m.liveReasoning = -1
	m.pane.clear()
	m.sessions = nil
	m.estimate = 0
	m.tokens = 0
	m.cached = 0
	m.reasoning = 0
	m.restoreUsage()
	m.lastDoneDuration = 0
	m.telemetryNotice = ""
	for _, v := range m.agent.History {
		switch v.Role {
		case "user":
			m.add("你", v.Text)
		case "assistant":
			if v.Reasoning != "" {
				m.items = append(m.items, item{
					kind:  cellReasoning,
					label: "思考",
					body:  v.Reasoning,
					done:  true,
				})
			}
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
	m.statusStage = ""
	m.gitDirtyAfterTool = false
	m.telemetry.Reset()
}
