package native

import (
	"encoding/json"
	"strings"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func (c Client) anthropic(q model.Request) object {
	var messages []object
	var system []string
	for _, m := range q.Messages {
		role := m.Role
		var parts []object
		switch role {
		case "system", "developer":
			system = append(system, m.Text)
			continue
		case "tool":
			role = "user"
			parts = append(parts, object{"type": "tool_result", "tool_use_id": m.ID, "content": m.Text})
		default:
			if m.Text != "" {
				parts = append(parts, object{"type": "text", "text": m.Text})
			}
			for _, p := range m.Parts {
				switch p.Type {
				case "", "text":
					parts = append(parts, object{"type": "text", "text": p.Text})
				case "image", "image_url":
					source := object{"type": "base64", "media_type": p.MediaType, "data": p.Data}
					if p.URL != "" {
						source = object{"type": "url", "url": p.URL}
					}
					parts = append(parts, object{"type": "image", "source": source})
				}
			}
			for _, call := range m.Calls {
				parts = append(parts, object{"type": "tool_use", "id": call.ID, "name": call.Fn.Name, "input": json.RawMessage(call.Fn.Arguments)})
			}
		}
		if len(parts) == 0 {
			continue
		}
		if len(messages) == 0 && role == "assistant" {
			messages = append(messages, object{"role": "user", "content": []object{{"type": "text", "text": "Previous conversation:"}}})
		}
		if n := len(messages); n > 0 && messages[n-1]["role"] == role {
			messages[n-1]["content"] = append(messages[n-1]["content"].([]object), parts...)
		} else {
			messages = append(messages, object{"role": role, "content": parts})
		}
	}
	b := object{"model": c.Model, "stream": true, "max_tokens": 8192, "system": strings.Join(system, "\n\n"), "messages": messages}
	if tools := functions(q, "input_schema"); len(tools) > 0 {
		b["tools"] = tools
	}
	return b
}

func (x *exchange) anthropicEvent(data []byte) error {
	var e struct {
		Type    string
		Index   int
		Message struct {
			Usage *struct {
				InputTokens  int `json:"input_tokens"`
				OutputTokens int `json:"output_tokens"`
				Read         int `json:"cache_read_input_tokens"`
				Write        int `json:"cache_creation_input_tokens"`
			}
		}
		Block struct {
			Type, ID, Name, Text string
			Input                json.RawMessage
		} `json:"content_block"`
		Delta struct {
			Type, Text, Thinking string
			JSON                 string `json:"partial_json"`
			Stop                 string `json:"stop_reason"`
		}
		Usage *struct {
			OutputTokens int `json:"output_tokens"`
		}
	}
	if json.Unmarshal(data, &e) != nil {
		return invalid
	}
	switch e.Type {
	case "message_start":
		u := e.Message.Usage
		if u == nil {
			return nil
		}
		x.msg.Usage = &model.Usage{InputTokens: u.InputTokens + u.Read + u.Write,
			CachedTokens: u.Read, OutputTokens: u.OutputTokens}
	case "content_block_start":
		if x.block != -1 {
			return invalid
		}
		if e.Block.Type == "tool_use" {
			x.block = e.Index
			args := string(e.Block.Input)
			if args == "{}" {
				args = ""
			}
			x.call(e.Block.ID, e.Block.Name, args)
		} else if e.Block.Type == "text" {
			x.text(e.Block.Text)
		}
	case "content_block_delta":
		switch e.Delta.Type {
		case "text_delta":
			x.text(e.Delta.Text)
		case "thinking_delta":
			x.thinking(e.Delta.Thinking)
		case "input_json_delta":
			if e.Index != x.block || x.block < 0 {
				return invalid
			}
			x.msg.Calls[len(x.msg.Calls)-1].Fn.Arguments += e.Delta.JSON
		}
	case "content_block_stop":
		if x.block >= 0 {
			if x.block != e.Index {
				return invalid
			}
			fn := &x.msg.Calls[len(x.msg.Calls)-1].Fn
			if fn.Arguments == "" {
				fn.Arguments = "{}"
			}
			x.block = -1
		}
	case "message_delta":
		if e.Delta.Stop == "model_context_window_exceeded" {
			return model.ErrWindow
		}
		if x.block >= 0 {
			return invalid
		}
		if e.Delta.Stop == "tool_use" && len(x.msg.Calls) > 0 || (e.Delta.Stop == "end_turn" || e.Delta.Stop == "stop_sequence") && len(x.msg.Calls) == 0 {
			x.finished = true
		} else {
			return invalid
		}
		if e.Usage == nil {
			return nil
		}
		if x.msg.Usage == nil {
			x.msg.Usage = &model.Usage{}
		}
		u := x.msg.Usage
		u.OutputTokens = e.Usage.OutputTokens
		u.TotalTokens = u.InputTokens + u.OutputTokens
	case "message_stop":
		if !x.finished || x.block >= 0 {
			return invalid
		}
		x.done = true
	case "error":
		return invalid
	}
	return nil
}
