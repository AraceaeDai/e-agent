package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

type Args = map[string]any
type Function struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}
type Call struct {
	ID   string   `json:"id"`
	Type string   `json:"type"`
	Fn   Function `json:"function"`
}
type Tool struct {
	Source, Description string
	Schema              Args
	Risk                bool
	Run                 func(context.Context, Args) (string, error)
	Preview             func(Args) (string, error)
}
type Registry map[string]Tool

func (r Registry) Add(n string, t Tool) error {
	if _, ok := r[n]; ok || n == "" || t.Run == nil {
		return errors.New("invalid or duplicate tool: " + n)
	}
	r[n] = t
	return nil
}
func schema(fields string) Args {
	p := Args{}
	var req []any
	for _, f := range strings.Fields(fields) {
		k, v, _ := strings.Cut(f, ":")
		name := strings.TrimSuffix(k, "?")
		p[name] = Args{"type": v}
		if k == name {
			req = append(req, name)
		}
	}
	s := Args{"type": "object", "properties": p, "additionalProperties": false}
	if len(req) > 0 {
		s["required"] = req
	}
	return s
}
func valid(s Args, v any) bool {
	switch s["type"] {
	case "object":
		p, ok := v.(Args)
		if !ok || p == nil {
			return false
		}
		props, _ := s["properties"].(Args)
		req, _ := s["required"].([]any)
		for _, k := range req {
			if _, ok := p[fmt.Sprint(k)]; !ok {
				return false
			}
		}
		for k, x := range p {
			sub, ok := props[k].(Args)
			if !ok || !valid(sub, x) {
				return false
			}
		}
		return true
	case "string":
		_, ok := v.(string)
		return ok
	case "integer", "number":
		f, ok := v.(float64)
		return ok && (s["type"] == "number" || math.Trunc(f) == f)
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "array":
		xs, ok := v.([]any)
		sub, _ := s["items"].(Args)
		for _, x := range xs {
			if !valid(sub, x) {
				return false
			}
		}
		return ok
	}
	return false
}
func (r Registry) Definitions() []Args {
	var keys []string
	for k := range r {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var ds []Args
	for _, k := range keys {
		t := r[k]
		ds = append(ds, Args{"type": "function", "function": Args{"name": k, "description": t.Description, "parameters": t.Schema}})
	}
	return ds
}
func (r Registry) Exec(ctx context.Context, c Call, approve func(string) bool) Message {
	m := Message{Role: "tool", ID: c.ID}
	bad := func(e any) Message { m.Text = fmt.Sprint("error: ", e); return m }
	t, ok := r[c.Fn.Name]
	if !ok {
		return bad("unknown tool")
	}
	var p Args
	if c.ID == "" || json.Unmarshal([]byte(c.Fn.Arguments), &p) != nil || !valid(t.Schema, p) {
		return bad("invalid arguments")
	}
	if t.Risk {
		detail := c.Fn.Arguments
		if t.Preview != nil {
			var e error
			detail, e = t.Preview(p)
			if e != nil {
				return bad(e)
			}
		}
		if approve == nil || !approve(t.Source+" "+c.Fn.Name+" "+detail) {
			return bad("denied")
		}
	}
	if ctx.Err() != nil {
		return bad(ctx.Err())
	}
	v, e := t.Run(ctx, p)
	if e != nil {
		return bad(e)
	}
	m.Text = v
	return m
}
