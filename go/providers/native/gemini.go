package native

import (
	"crypto/rand"
	"encoding/json"
	"strings"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func (c Client) gemini(q model.Request) object {
	var contents []object
	var system []object
	names := map[string]string{}
	for _, m := range q.Messages {
		role := m.Role
		var parts []object
		switch role {
		case "system", "developer":
			system = append(system, object{"text": m.Text})
			continue
		case "tool":
			role = "user"
			parts = append(parts, object{"functionResponse": object{"name": names[m.ID], "response": object{"output": m.Text}}})
		default:
			if role == "assistant" {
				role = "model"
			}
			if m.Text != "" {
				parts = append(parts, object{"text": m.Text})
			}
			for _, p := range m.Parts {
				switch p.Type {
				case "", "text":
					parts = append(parts, object{"text": p.Text})
				case "image", "image_url":
					if p.URL != "" {
						parts = append(parts, object{"fileData": object{"mimeType": p.MediaType, "fileUri": p.URL}})
					} else {
						parts = append(parts, object{"inlineData": object{"mimeType": p.MediaType, "data": p.Data}})
					}
				}
			}
			for i, call := range m.Calls {
				names[call.ID] = call.Fn.Name
				part := object{"functionCall": object{"name": call.Fn.Name, "args": json.RawMessage(call.Fn.Arguments)}}
				if i == 0 && strings.HasPrefix(m.ReasoningSignature, "gemini:") {
					part["thoughtSignature"] = strings.TrimPrefix(m.ReasoningSignature, "gemini:")
				}
				parts = append(parts, part)
			}
		}
		if len(parts) == 0 {
			continue
		}
		if n := len(contents); n > 0 && contents[n-1]["role"] == role {
			contents[n-1]["parts"] = append(contents[n-1]["parts"].([]object), parts...)
		} else {
			contents = append(contents, object{"role": role, "parts": parts})
		}
	}
	b := object{"contents": contents}
	if len(system) > 0 {
		b["systemInstruction"] = object{"parts": system}
	}
	if tools := functions(q, "parametersJsonSchema"); len(tools) > 0 {
		b["tools"] = []object{{"functionDeclarations": tools}}
	}
	return b
}

func (x *exchange) geminiEvent(data []byte) error {
	var e struct {
		Error      json.RawMessage
		Candidates []struct {
			FinishReason string
			Content      struct {
				Parts []struct {
					Text, ThoughtSignature string
					Thought                bool
					FunctionCall           *struct {
						Name string
						Args json.RawMessage
					}
				}
			}
		}
		UsageMetadata *struct{ PromptTokenCount, CandidatesTokenCount, TotalTokenCount, CachedContentTokenCount, ThoughtsTokenCount int }
	}
	if json.Unmarshal(data, &e) != nil || len(e.Error) > 0 {
		return invalid
	}
	if u := e.UsageMetadata; u != nil {
		x.msg.Usage = &model.Usage{InputTokens: u.PromptTokenCount, OutputTokens: u.CandidatesTokenCount + u.ThoughtsTokenCount, TotalTokens: u.TotalTokenCount, CachedTokens: u.CachedContentTokenCount, ReasoningTokens: u.ThoughtsTokenCount}
	}
	for _, candidate := range e.Candidates {
		for _, part := range candidate.Content.Parts {
			if part.Thought {
				x.thinking(part.Text)
			} else {
				x.text(part.Text)
			}
			if f := part.FunctionCall; f != nil {
				if len(x.msg.Calls) == 0 && part.ThoughtSignature != "" {
					x.msg.ReasoningSignature = "gemini:" + part.ThoughtSignature
				}
				args := string(f.Args)
				if args == "" {
					args = "{}"
				}
				x.call("call_"+rand.Text(), f.Name, args)
			}
		}
		switch candidate.FinishReason {
		case "STOP":
			x.done = true
		case "", "FINISH_REASON_UNSPECIFIED":
		default:
			return invalid
		}
	}
	return nil
}
