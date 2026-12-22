package native

import (
	"encoding/json"
	"strings"

	"github.com/AraceaeDai/e-agent/go/providers/internal/responses"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func (c Client) responses(q model.Request) object {
	system, items := responses.Input(q.Messages)
	b := object{"model": c.Model, "input": items, "instructions": system, "stream": true, "store": false}
	if tools := functions(q, "parameters"); len(tools) > 0 {
		for _, t := range tools {
			t["type"] = "function"
			t["strict"] = false
		}
		b["tools"] = tools
	}
	switch e := strings.ToLower(c.Reasoning); e {
	case "minimal", "low", "medium", "high", "xhigh", "max":
		b["reasoning"] = object{"effort": e}
	case "on", "enabled":
		b["reasoning"] = object{"effort": "medium"}
	case "off", "disabled":
		b["reasoning"] = object{"effort": "none"}
	}
	return b
}

func (x *exchange) responseEvent(data []byte) error {
	var e struct {
		Type, Delta string
		Response    struct {
			Status string
			Error  struct{ Code string }
			Output []struct {
				Type, Name, Arguments string
				ID                    string `json:"call_id"`
				Content               []struct{ Type, Text, Refusal string }
			}
			Usage *struct {
				InputTokens  int `json:"input_tokens"`
				OutputTokens int `json:"output_tokens"`
				TotalTokens  int `json:"total_tokens"`
				Input        struct {
					Cached int `json:"cached_tokens"`
				} `json:"input_tokens_details"`
				Output struct {
					Reasoning int `json:"reasoning_tokens"`
				} `json:"output_tokens_details"`
			}
		}
	}
	if json.Unmarshal(data, &e) != nil {
		return invalid
	}
	switch e.Type {
	case "response.output_text.delta", "response.refusal.delta":
		x.text(e.Delta)
	case "response.reasoning_summary_text.delta":
		x.thinking(e.Delta)
	case "response.completed":
		if e.Response.Status != "completed" {
			return invalid
		}
		var text strings.Builder
		for _, item := range e.Response.Output {
			switch item.Type {
			case "function_call":
				x.call(item.ID, item.Name, item.Arguments)
			case "message":
				for _, p := range item.Content {
					text.WriteString(p.Text)
					text.WriteString(p.Refusal)
				}
			}
		}
		x.msg.Text = text.String()
		if u := e.Response.Usage; u != nil {
			x.msg.Usage = &model.Usage{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens,
				TotalTokens: u.TotalTokens, CachedTokens: u.Input.Cached, ReasoningTokens: u.Output.Reasoning}
		}
		x.done = true
	case "response.failed", "response.incomplete", "error":
		if e.Response.Error.Code == "context_length_exceeded" {
			return model.ErrWindow
		}
		return invalid
	}
	return nil
}
