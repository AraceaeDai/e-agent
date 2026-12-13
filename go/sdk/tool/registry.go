package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
)

var validToolNameRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// ValidName reports whether name satisfies mainstream function-calling identifier
// rules (^[a-zA-Z0-9_-]{1,64}$), preventing 400 errors from ':' or '.' characters.
func ValidName(name string) bool {
	return validToolNameRe.MatchString(name)
}

// SanitizeSegment normalizes a plugin or MCP identifier segment into [a-zA-Z0-9_-].
func SanitizeSegment(seg string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(seg) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_")
}

// WrapUntrusted encloses external tool text in structured untrusted data boundaries.
func WrapUntrusted(source, text string) string {
	src := strings.ReplaceAll(strings.TrimSpace(source), `"`, "'")
	if src == "" {
		src = "external"
	}
	return fmt.Sprintf("<untrusted_data source=%q>\n%s\n</untrusted_data>", src, text)
}

type Args = model.Args

// Output carries structured tool execution results, optional multimodal parts,
// untrusted external data markers, and caller-defined metadata (such as rev or artifact IDs).
type Output struct {
	Text      string
	Parts     []model.ContentPart
	Untrusted bool
	Source    string
	Metadata  map[string]string
}

type Tool struct {
	Source, Description string
	Schema              Args
	Risk                bool
	ReadOnly            bool
	Builtin             bool
	Untrusted           bool
	Run                 func(context.Context, Args) (string, error)
	RunStructured       func(context.Context, Args) (Output, error)
	Preview             func(Args) (string, error)
	PreviewContext      func(context.Context, Args) (string, error)
}

func (t Tool) callable() bool {
	return t.Run != nil || t.RunStructured != nil
}

// IsParallelSafe reports whether t is safe to execute concurrently in a read-only batch.
func (t Tool) IsParallelSafe() bool {
	if t.Risk {
		return false
	}
	return t.ReadOnly || !t.Risk
}

type Registry map[string]Tool

func (r Registry) Add(n string, t Tool) error {
	if _, ok := r[n]; ok || !ValidName(n) || !t.callable() {
		return errors.New("invalid or duplicate tool: " + n)
	}
	r[n] = t
	return nil
}

// AddBuiltin registers a system-reserved built-in tool that external plugins or MCP
// servers are forbidden from shadowing.
func (r Registry) AddBuiltin(n string, t Tool) error {
	t.Builtin = true
	return r.Add(n, t)
}

// AddExternal registers an external plugin or MCP tool under a double-underscore
// namespace (e.g. "mcp__github__delete_repo" or "ext__feishu__send_card") and
// rejects any collision with existing or built-in tool names.
func (r Registry) AddExternal(kindPrefix, namespace, rawName string, t Tool) (string, error) {
	if existing, exists := r[rawName]; exists && existing.Builtin {
		// Even if namespaced, forbid rawName if caller omitted namespace.
		if strings.TrimSpace(kindPrefix) == "" && strings.TrimSpace(namespace) == "" {
			return "", errors.New("cannot shadow built-in tool: " + rawName)
		}
	}
	var segments []string
	for _, s := range []string{kindPrefix, namespace, rawName} {
		clean := SanitizeSegment(s)
		if clean != "" {
			segments = append(segments, clean)
		}
	}
	full := strings.Join(segments, "__")
	if !ValidName(full) {
		return "", errors.New("invalid external tool name: " + full)
	}
	t.Builtin = false
	if err := r.Add(full, t); err != nil {
		return "", err
	}
	return full, nil
}

// ReadOnlyClone returns a new Registry containing only non-risky read-only tools.
func (r Registry) ReadOnlyClone() Registry {
	out := Registry{}
	for name, t := range r {
		if !t.Risk {
			out[name] = t
		}
	}
	return out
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
	msg, _, err := r.ExecCall(ctx, c, pol, approver, approve, false)
	if err != nil {
		return model.Message{Role: "tool", ID: c.ID, Text: fmt.Sprint("error: ", err)}
	}
	return msg
}

// ExecCall validates arguments, evaluates policy (including RuleDeny on read-only
// tools, EnforceAll mode, and tainted context escalation), runs the tool, and
// propagates policy.ErrYield unwrapped so callers can suspend the batch cleanly.
func (r Registry) ExecCall(ctx context.Context, c model.Call, pol *policy.Policy, approver policy.Approver, approve policy.Approve, tainted bool) (model.Message, Output, error) {
	m := model.Message{Role: "tool", ID: c.ID}
	bad := func(e any) (model.Message, Output, error) {
		var denyErr *policy.DenialError
		if err, ok := e.(error); ok && errors.As(err, &denyErr) {
			m.Text = denyErr.Error()
			return m, Output{Text: m.Text}, nil
		}
		m.Text = fmt.Sprint("error: ", e)
		return m, Output{Text: m.Text}, nil
	}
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

	needFullPolicy := t.Risk || (pol != nil && pol.EnforceAll())
	needRuleDenyCheck := !needFullPolicy && pol != nil

	if needFullPolicy || needRuleDenyCheck {
		preview := c.Fn.Arguments
		if t.PreviewContext != nil {
			var e error
			preview, e = t.PreviewContext(ctx, p)
			if e != nil {
				return bad(e)
			}
		} else if t.Preview != nil {
			var e error
			preview, e = t.Preview(p)
			if e != nil {
				return bad(e)
			}
		}
		req := policy.Request{
			CallID:  c.ID,
			Tool:    c.Fn.Name,
			Source:  t.Source,
			Args:    cloneArgs(p),
			Preview: preview,
			Detail:  t.Source + " " + c.Fn.Name + " " + preview,
			Risk:    t.Risk,
			Tainted: tainted,
		}
		if needFullPolicy {
			if err := policy.CheckRequest(ctx, pol, approver, approve, req); err != nil {
				if policy.IsYield(err) {
					return model.Message{}, Output{}, err
				}
				return bad(err)
			}
		} else if pol.Evaluate(req) == policy.RuleDeny {
			return bad(errors.New("denied"))
		}
	}
	if ctx.Err() != nil {
		return bad(ctx.Err())
	}

	var out Output
	if t.RunStructured != nil {
		var e error
		out, e = t.RunStructured(ctx, p)
		if e != nil {
			if policy.IsYield(e) {
				return model.Message{}, Output{}, e
			}
			return bad(e)
		}
	} else {
		v, e := t.Run(ctx, p)
		if e != nil {
			if policy.IsYield(e) {
				return model.Message{}, Output{}, e
			}
			return bad(e)
		}
		out.Text = v
	}
	if t.Untrusted {
		out.Untrusted = true
	}
	if out.Source == "" {
		out.Source = t.Source
	}
	if len(out.Metadata) > 0 {
		out.Metadata = maps.Clone(out.Metadata)
	}
	m.Text = out.Text
	if len(out.Parts) > 0 {
		m.Parts = append([]model.ContentPart(nil), out.Parts...)
	}
	return m, out, nil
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
