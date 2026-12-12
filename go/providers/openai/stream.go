package openai

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

var errStream = errors.New("incomplete or invalid model stream")

type fragment struct {
	Index    *int
	ID, Type string
	Function model.Function
}
type choice struct {
	Index  int
	Finish string `json:"finish_reason"`
	Delta  struct {
		Role      string
		Content   string
		Reasoning string     `json:"reasoning_content"`
		Calls     []fragment `json:"tool_calls"`
	}
}
type chunk struct {
	Choices []choice
	Error   json.RawMessage
	Usage   *usage
}

// Hold only the suffix that could become a credential in the next fragment.
type field struct {
	value   strings.Builder
	pending string
}

func (f *field) append(part, key string, final, redact bool) (string, error) {
	s := f.pending + part
	if strings.Contains(s, key) {
		if !redact {
			return "", errStream
		}
		s = strings.ReplaceAll(s, key, "[redacted]")
	}
	f.pending = ""
	if !final {
		for n := min(len(key)-1, len(s)); n > 0; n-- {
			if strings.HasSuffix(s, key[:n]) {
				f.pending = s[len(s)-n:]
				s = s[:len(s)-n]
				break
			}
		}
	}
	f.value.WriteString(s)
	return s, nil
}

type partialCall struct{ id, name, args field }
type assembly struct {
	key       string
	emit      func(model.Delta)
	text      field
	reasoning field
	calls     map[int]*partialCall
	finish    string
	usage     *model.Usage
}

func (a *assembly) send(d model.Delta) {
	if a.emit != nil && (d.Text != "" || d.Reasoning != "" || d.CallID != "" || d.Tool != "" || d.Arguments != "") {
		a.emit(d)
	}
}
func (a *assembly) tool(i int, f fragment, final bool) error {
	if i < 0 || f.Type != "" && f.Type != "function" {
		return errStream
	}
	c := a.calls[i]
	if c == nil {
		c = &partialCall{}
		a.calls[i] = c
	}
	id, err := c.id.append(f.ID, a.key, final, false)
	if err != nil {
		return err
	}
	name, err := c.name.append(f.Function.Name, a.key, final, false)
	if err != nil {
		return err
	}
	args, err := c.args.append(f.Function.Arguments, a.key, final, false)
	if err != nil {
		return err
	}
	a.send(model.Delta{Index: i, CallID: id, Tool: name, Arguments: args})
	return nil
}
func (a *assembly) consume(data string) error {
	var p chunk
	if json.Unmarshal([]byte(data), &p) != nil || len(p.Error) > 0 && string(p.Error) != "null" {
		return errStream
	}
	if p.Usage != nil {
		a.usage = p.Usage.counts()
	}
	if len(p.Choices) == 0 {
		return nil
	}
	if len(p.Choices) != 1 || p.Choices[0].Index != 0 || a.finish != "" {
		return errStream
	}
	c := p.Choices[0]
	if c.Delta.Role != "" && c.Delta.Role != "assistant" {
		return errStream
	}
	reasoning, _ := a.reasoning.append(c.Delta.Reasoning, a.key, false, true)
	a.send(model.Delta{Reasoning: reasoning})
	text, _ := a.text.append(c.Delta.Content, a.key, false, true)
	a.send(model.Delta{Text: text})
	for _, f := range c.Delta.Calls {
		if f.Index == nil {
			return errStream
		}
		if err := a.tool(*f.Index, f, false); err != nil {
			return err
		}
	}
	a.finish = c.Finish
	return nil
}
func (a *assembly) complete() (model.Message, error) {
	switch a.finish {
	case "length":
		return model.Message{}, fmt.Errorf("model output truncated (finish_reason=length): %w", errStream)
	case "content_filter":
		return model.Message{}, fmt.Errorf("model output blocked by content filter (finish_reason=content_filter): %w", errStream)
	}
	if (len(a.calls) == 0 && a.finish != "stop") || (len(a.calls) > 0 && a.finish != "tool_calls") {
		return model.Message{}, errStream
	}
	reasoningTail, _ := a.reasoning.append("", a.key, true, true)
	a.send(model.Delta{Reasoning: reasoningTail})
	tail, _ := a.text.append("", a.key, true, true)
	a.send(model.Delta{Text: tail})
	m := model.Message{
		Role:      "assistant",
		Text:      a.text.value.String(),
		Reasoning: a.reasoning.value.String(),
		Usage:     a.usage,
	}
	if len(a.calls) == 0 && strings.TrimSpace(m.Text) == "" {
		return model.Message{}, errStream
	}
	ids := map[string]bool{}
	for i := 0; i < len(a.calls); i++ {
		c := a.calls[i]
		if c == nil {
			return model.Message{}, errStream
		}
		if err := a.tool(i, fragment{}, true); err != nil {
			return model.Message{}, err
		}
		id, name, args := c.id.value.String(), c.name.value.String(), c.args.value.String()
		var obj map[string]json.RawMessage
		if id == "" || ids[id] || name == "" || json.Unmarshal([]byte(args), &obj) != nil || obj == nil {
			return model.Message{}, errStream
		}
		ids[id] = true
		m.Calls = append(m.Calls, model.Call{ID: id, Type: "function", Fn: model.Function{Name: name, Arguments: args}})
	}
	return m, nil
}

func readStream(ctx context.Context, r io.Reader, key string, emit func(model.Delta)) (model.Message, error) {
	a := assembly{key: key, emit: emit, calls: map[int]*partialCall{}}
	const maxEvent = 4 << 20
	scan := bufio.NewScanner(r)
	scan.Buffer(nil, maxEvent)
	var data strings.Builder
	for scan.Scan() {
		if err := ctx.Err(); err != nil {
			return model.Message{}, err
		}
		line := scan.Text()
		if line != "" {
			value, ok := strings.CutPrefix(line, "data:")
			if !ok {
				continue
			}
			if data.Len()+len(value) > maxEvent {
				return model.Message{}, errStream
			}
			data.WriteString(strings.TrimPrefix(value, " "))
			data.WriteByte('\n')
			continue
		}
		payload := strings.TrimSpace(data.String())
		data.Reset()
		if payload == "" {
			continue
		}
		if payload == "[DONE]" {
			m, err := a.complete()
			if ctx.Err() != nil {
				return model.Message{}, ctx.Err()
			}
			return m, err
		}
		if err := a.consume(payload); err != nil {
			return model.Message{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return model.Message{}, err
	}
	return model.Message{}, errStream
}
