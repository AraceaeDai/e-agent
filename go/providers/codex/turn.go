package codex

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/AraceaeDai/e-agent/go/providers/internal/responses"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func (c Client) run(r *rpc, q model.Request, emit func(model.Delta)) (model.Message, error) {
	var empty model.Message
	if err := r.initialize(); err != nil {
		return empty, err
	}
	messages := q.Messages
	prompt := model.Message{Text: "Continue the current task using the tool results above."}
	if n := len(messages); n > 0 && messages[n-1].Role == "user" {
		prompt = messages[n-1]
		messages = messages[:n-1]
	}
	system, history := responses.Input(messages)
	if system == "" {
		system = "You are a helpful assistant."
	}
	tools := []model.Args{}
	allowed := map[string]bool{}
	for _, t := range q.Tools {
		f, _ := t["function"].(model.Args)
		name, _ := f["name"].(string)
		if name == "" {
			return empty, errors.New("invalid tool definition")
		}
		allowed[name] = true
		tools = append(tools, model.Args{"type": "function", "name": name, "description": f["description"], "inputSchema": f["parameters"]})
	}
	thread, err := c.startThread(r, system, tools)
	if err != nil {
		return empty, err
	}
	id := thread.Thread.ID
	if len(history) > 0 {
		var ack struct{}
		if err := r.call("thread/inject_items", model.Args{"threadId": id, "items": history}, &ack); err != nil {
			return empty, err
		}
	}
	var input []model.Args
	if prompt.Text != "" || len(prompt.Parts) == 0 {
		input = append(input, model.Args{"type": "text", "text": prompt.Text})
	}
	for _, p := range prompt.Parts {
		switch p.Type {
		case "", "text":
			input = append(input, model.Args{"type": "text", "text": p.Text})
		case "image", "image_url":
			input = append(input, model.Args{"type": "image", "url": p.ImageURL()})
		}
	}
	turn := model.Args{"threadId": id, "input": input}
	switch effort := strings.ToLower(c.Reasoning); effort {
	case "minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent":
		turn["effort"] = effort
	case "enabled", "on":
		turn["effort"] = "medium"
	case "disabled", "off", "none":
		turn["effort"] = "none"
	}
	var started struct{ Turn struct{ ID string } }
	if err := r.call("turn/start", turn, &started); err != nil {
		return empty, err
	}
	m, err := r.readTurn(id, started.Turn.ID, allowed, emit)
	if m.Usage != nil && (c.Model == "" || c.Model == "auto") && validID(thread.Model) {
		m.Usage.Model = "chatgpt/" + thread.Model
	}
	return m, err
}

type notification struct {
	ThreadID, TurnID, CallID, Tool, Delta string
	Arguments                             json.RawMessage
	Item                                  struct{ Type, Text string }
	Turn                                  struct {
		ID, Status string
		Error      struct{ CodexErrorInfo json.RawMessage }
	}
	TokenUsage struct {
		Last struct{ InputTokens, OutputTokens, TotalTokens, CachedInputTokens, ReasoningOutputTokens int }
	}
}

func (r *rpc) readTurn(thread, turn string, allowed map[string]bool, emit func(model.Delta)) (model.Message, error) {
	var empty model.Message
	m := model.Message{Role: "assistant"}
	var text, partial strings.Builder
	invalid := errors.New("invalid Codex turn")
	if turn == "" {
		return empty, invalid
	}
	for {
		f, err := r.next()
		if err != nil {
			return empty, err
		}
		if len(f.ID) > 0 && f.Method != "item/tool/call" {
			return empty, errors.New("unexpected Codex server request")
		}
		switch f.Method {
		case "item/agentMessage/delta", "item/reasoning/summaryTextDelta", "item/completed", "thread/tokenUsage/updated", "item/tool/call", "turn/completed":
		default:
			continue
		}
		var p notification
		if json.Unmarshal(f.Params, &p) != nil {
			return empty, invalid
		}
		if p.ThreadID != thread || (p.TurnID != "" && p.TurnID != turn) {
			if len(f.ID) > 0 {
				return empty, invalid
			}
			continue
		}
		switch f.Method {
		case "item/agentMessage/delta":
			partial.WriteString(p.Delta)
			if emit != nil {
				emit(model.Delta{Text: p.Delta})
			}
		case "item/reasoning/summaryTextDelta":
			m.Reasoning += p.Delta
			if emit != nil {
				emit(model.Delta{Reasoning: p.Delta})
			}
		case "item/completed":
			if p.Item.Type == "agentMessage" {
				if text.Len() > 0 {
					text.WriteString("\n")
				}
				text.WriteString(p.Item.Text)
				partial.Reset()
			}
		case "thread/tokenUsage/updated":
			u := p.TokenUsage.Last
			m.Usage = &model.Usage{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, TotalTokens: u.TotalTokens, CachedTokens: u.CachedInputTokens, ReasoningTokens: u.ReasoningOutputTokens}
		case "item/tool/call":
			// Yield the first complete dynamic call to the normal e-agent loop. Never
			// answer execution requests here. Subsequent steps replay approved results.
			if !allowed[p.Tool] || p.CallID == "" || p.TurnID != turn || len(f.ID) == 0 || len(p.Arguments) == 0 || p.Arguments[0] != '{' {
				return empty, invalid
			}
			m.Text = text.String() + partial.String()
			m.Calls = []model.Call{{ID: p.CallID, Type: "function", Fn: model.Function{Name: p.Tool, Arguments: string(p.Arguments)}}}
			return m, nil
		case "turn/completed":
			if p.Turn.ID != turn {
				return empty, invalid
			}
			if p.Turn.Status != "completed" {
				switch string(p.Turn.Error.CodexErrorInfo) {
				case `"contextWindowExceeded"`:
					return empty, model.ErrWindow
				case `"usageLimitExceeded"`:
					return empty, errors.New("ChatGPT 使用额度已用尽")
				case `"unauthorized"`:
					return empty, errors.New("请重新运行 eagent login chatgpt")
				}
				return empty, errors.New("Codex 请求失败，请检查登录状态、模型权限、额度和网络")
			}
			m.Text = text.String() + partial.String()
			if m.Text == "" {
				return empty, invalid
			}
			return m, nil
		}
	}
}

type threadInfo struct {
	IsolatedDynamicTools                  bool
	ModelProvider, Model, ReasoningEffort string
	Thread                                struct {
		ID        string
		Ephemeral bool
	}
}

func (c Client) startThread(r *rpc, system string, tools []model.Args) (threadInfo, error) {
	start := model.Args{
		"modelProvider": "openai", "ephemeral": true, "isolatedDynamicTools": true, "environments": []string{},
		"baseInstructions": system, "developerInstructions": "Use only the supplied tools. The host handles all approvals and execution.",
		"dynamicTools": tools,
	}
	if c.Model != "" && c.Model != "auto" {
		start["model"] = c.Model
	}
	var thread threadInfo
	if err := r.call("thread/start", start, &thread); err != nil {
		return threadInfo{}, err
	}
	id := thread.Thread.ID
	if !thread.IsolatedDynamicTools || !thread.Thread.Ephemeral || id == "" || thread.ModelProvider != "openai" {
		return threadInfo{}, errors.New("Codex 未确认临时会话和工具隔离，已停止。请更新 Codex CLI")
	}
	return thread, nil
}
