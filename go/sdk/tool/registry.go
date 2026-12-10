package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strings"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
)

type Args = model.Args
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

func Schema(fields string) Args {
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
	if len(s) == 0 {
		return true
	}
	if anyOf, ok := s["anyOf"]; ok {
		subs, ok := schemaList(anyOf)
		if !ok || len(subs) == 0 {
			return false
		}
		matched := false
		for _, sub := range subs {
			if valid(sub, v) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if oneOf, ok := s["oneOf"]; ok {
		subs, ok := schemaList(oneOf)
		if !ok || len(subs) == 0 {
			return false
		}
		matched := 0
		for _, sub := range subs {
			if valid(sub, v) {
				matched++
			}
		}
		if matched != 1 {
			return false
		}
	}
	if enumRaw, ok := s["enum"]; ok {
		if !matchEnum(enumRaw, v) {
			return false
		}
	}
	if t, ok := s["type"]; ok {
		if !matchType(t, v) {
			return false
		}
	}
	if p, ok := asObject(v); ok {
		if !validObject(s, p) {
			return false
		}
	}
	if xs, ok := v.([]any); ok {
		if !validArray(s, xs) {
			return false
		}
	}
	return true
}

func schemaList(raw any) ([]Args, bool) {
	switch xs := raw.(type) {
	case []Args:
		return xs, true
	case []any:
		out := make([]Args, 0, len(xs))
		for _, x := range xs {
			sub, ok := x.(Args)
			if !ok {
				return nil, false
			}
			out = append(out, sub)
		}
		return out, true
	default:
		return nil, false
	}
}

func matchEnum(raw any, v any) bool {
	switch xs := raw.(type) {
	case []any:
		for _, x := range xs {
			if jsonEqual(x, v) {
				return true
			}
		}
	case []string:
		s, ok := v.(string)
		if !ok {
			return false
		}
		for _, x := range xs {
			if x == s {
				return true
			}
		}
	}
	return false
}

func jsonEqual(a, b any) bool {
	if fa, ok := toFloat(a); ok {
		if fb, ok := toFloat(b); ok {
			return fa == fb
		}
		return false
	}
	return reflect.DeepEqual(a, b)
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, !math.IsNaN(n) && !math.IsInf(n, 0)
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}

func asObject(v any) (Args, bool) {
	p, ok := v.(Args)
	return p, ok && p != nil
}

func matchType(t any, v any) bool {
	switch spec := t.(type) {
	case string:
		return matchSingleType(spec, v)
	case []any:
		for _, item := range spec {
			s, ok := item.(string)
			if ok && matchSingleType(s, v) {
				return true
			}
		}
		return false
	case []string:
		for _, s := range spec {
			if matchSingleType(s, v) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func matchSingleType(name string, v any) bool {
	switch name {
	case "object":
		_, ok := asObject(v)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "integer":
		f, ok := toFloat(v)
		return ok && math.Trunc(f) == f
	case "number":
		_, ok := toFloat(v)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "null":
		return v == nil
	default:
		return false
	}
}

func validObject(s Args, p Args) bool {
	switch req := s["required"].(type) {
	case []any:
		for _, k := range req {
			if _, ok := p[fmt.Sprint(k)]; !ok {
				return false
			}
		}
	case []string:
		for _, k := range req {
			if _, ok := p[k]; !ok {
				return false
			}
		}
	}
	props, _ := s["properties"].(Args)
	ap, hasAP := s["additionalProperties"]
	for k, x := range p {
		if rawProp, exists := props[k]; exists {
			switch sub := rawProp.(type) {
			case Args:
				if !valid(sub, x) {
					return false
				}
			case bool:
				if !sub {
					return false
				}
			default:
				return false
			}
			continue
		}
		if !hasAP {
			continue
		}
		switch extra := ap.(type) {
		case bool:
			if !extra {
				return false
			}
		case Args:
			if !valid(extra, x) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func validArray(s Args, xs []any) bool {
	items, hasItems := s["items"]
	if !hasItems {
		return true
	}
	switch sub := items.(type) {
	case Args:
		for _, x := range xs {
			if !valid(sub, x) {
				return false
			}
		}
		return true
	case bool:
		return sub || len(xs) == 0
	default:
		return false
	}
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

func (r Registry) Exec(ctx context.Context, c model.Call, approve policy.Approve) model.Message {
	return r.ExecWithPolicy(ctx, c, nil, nil, approve)
}

func (r Registry) ExecWithPolicy(ctx context.Context, c model.Call, pol *policy.Policy, approver policy.Approver, approve policy.Approve) model.Message {
	m := model.Message{Role: "tool", ID: c.ID}
	bad := func(e any) model.Message { m.Text = fmt.Sprint("error: ", e); return m }
	t, ok := r[c.Fn.Name]
	if !ok {
		return bad("unknown tool")
	}
	var p Args
	if c.ID == "" || json.Unmarshal([]byte(c.Fn.Arguments), &p) != nil || p == nil || !valid(t.Schema, p) {
		return bad("invalid arguments")
	}
	if ctx.Err() != nil {
		return bad(ctx.Err())
	}
	if t.Risk {
		preview := c.Fn.Arguments
		if t.Preview != nil {
			var e error
			preview, e = t.Preview(p)
			if e != nil {
				return bad(e)
			}
		}
		req := policy.Request{
			Tool:    c.Fn.Name,
			Source:  t.Source,
			Args:    cloneArgs(p),
			Preview: preview,
			Detail:  t.Source + " " + c.Fn.Name + " " + preview,
		}
		if err := policy.CheckRequest(ctx, pol, approver, approve, req); err != nil {
			return bad(err)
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

func cloneArgs(src Args) map[string]any {
	if src == nil {
		return nil
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = cloneValue(v)
	}
	return dst
}

func cloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		dst := make(map[string]any, len(x))
		for k, val := range x {
			dst[k] = cloneValue(val)
		}
		return dst
	case []any:
		dst := make([]any, len(x))
		for i, val := range x {
			dst[i] = cloneValue(val)
		}
		return dst
	default:
		return v
	}
}
