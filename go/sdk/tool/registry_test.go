package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
)

func unmarshalArgs(t *testing.T, raw string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	return v
}

func TestValidFlexibleSchemas(t *testing.T) {
	cases := []struct {
		name   string
		schema Args
		input  string
		want   bool
	}{
		{
			name:   "empty schema accepts object",
			schema: Args{},
			input:  `{"a":1,"b":"x"}`,
			want:   true,
		},
		{
			name:   "nil schema accepts any value",
			schema: nil,
			input:  `123`,
			want:   true,
		},
		{
			name: "open MCP object allows unknown fields",
			schema: Args{
				"type":       "object",
				"properties": Args{"query": Args{"type": "string"}},
				"required":   []any{"query"},
			},
			input: `{"query":"hello","extra":true}`,
			want:  true,
		},
		{
			name: "open MCP object still validates known fields",
			schema: Args{
				"type":       "object",
				"properties": Args{"query": Args{"type": "string"}},
			},
			input: `{"query":123}`,
			want:  false,
		},
		{
			name: "open MCP object without properties",
			schema: Args{
				"type": "object",
			},
			input: `{"anything":[1,2,3]}`,
			want:  true,
		},
		{
			name:   "builtin strict Schema rejects unknown fields",
			schema: Schema("path:string"),
			input:  `{"path":"a.go","extra":1}`,
			want:   false,
		},
		{
			name:   "builtin strict Schema accepts valid fields",
			schema: Schema("path:string limit?:integer"),
			input:  `{"path":"a.go","limit":10}`,
			want:   true,
		},
		{
			name: "array without items accepts heterogeneous elements",
			schema: Args{
				"type": "object",
				"properties": Args{
					"tags": Args{"type": "array"},
				},
			},
			input: `{"tags":["a",1,true,null]}`,
			want:  true,
		},
		{
			name: "array with items validates elements",
			schema: Args{
				"type": "object",
				"properties": Args{
					"tags": Args{"type": "array", "items": Args{"type": "string"}},
				},
			},
			input: `{"tags":["a",1]}`,
			want:  false,
		},
		{
			name: "enum valid",
			schema: Args{
				"type": "object",
				"properties": Args{
					"mode": Args{"type": "string", "enum": []any{"fast", "safe"}},
				},
			},
			input: `{"mode":"safe"}`,
			want:  true,
		},
		{
			name: "enum invalid",
			schema: Args{
				"type": "object",
				"properties": Args{
					"mode": Args{"type": "string", "enum": []any{"fast", "safe"}},
				},
			},
			input: `{"mode":"turbo"}`,
			want:  false,
		},
		{
			name: "union type string or null accepts null",
			schema: Args{
				"type": "object",
				"properties": Args{
					"cursor": Args{"type": []any{"string", "null"}},
				},
			},
			input: `{"cursor":null}`,
			want:  true,
		},
		{
			name: "union type string or null accepts string",
			schema: Args{
				"type": "object",
				"properties": Args{
					"cursor": Args{"type": []any{"string", "null"}},
				},
			},
			input: `{"cursor":"next-page"}`,
			want:  true,
		},
		{
			name: "union type string or null rejects number",
			schema: Args{
				"type": "object",
				"properties": Args{
					"cursor": Args{"type": []any{"string", "null"}},
				},
			},
			input: `{"cursor":42}`,
			want:  false,
		},
		{
			name: "null type",
			schema: Args{
				"type": "null",
			},
			input: `null`,
			want:  true,
		},
		{
			name: "anyOf accepts matching branch",
			schema: Args{
				"type": "object",
				"properties": Args{
					"id": Args{
						"anyOf": []any{
							Args{"type": "string"},
							Args{"type": "integer"},
						},
					},
				},
			},
			input: `{"id":42}`,
			want:  true,
		},
		{
			name: "anyOf rejects non-matching value",
			schema: Args{
				"type": "object",
				"properties": Args{
					"id": Args{
						"anyOf": []any{
							Args{"type": "string"},
							Args{"type": "integer"},
						},
					},
				},
			},
			input: `{"id":true}`,
			want:  false,
		},
		{
			name: "oneOf requires exactly one match",
			schema: Args{
				"oneOf": []any{
					Args{"type": "integer"},
					Args{"type": "number"},
				},
			},
			input: `4`,
			want:  false,
		},
		{
			name: "oneOf accepts unique match",
			schema: Args{
				"oneOf": []any{
					Args{"type": "string"},
					Args{"type": "boolean"},
				},
			},
			input: `"ok"`,
			want:  true,
		},
		{
			name: "additionalProperties schema validates extra values",
			schema: Args{
				"type":                 "object",
				"additionalProperties": Args{"type": "string"},
			},
			input: `{"a":"ok","b":1}`,
			want:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := unmarshalArgs(t, tc.input)
			if got := valid(tc.schema, v); got != tc.want {
				t.Fatalf("valid(%v, %s) = %v, want %v", tc.schema, tc.input, got, tc.want)
			}
		})
	}
}

func TestExecRejectsNullObjectArguments(t *testing.T) {
	r := Registry{}
	if err := r.Add("open", Tool{
		Schema: Args{},
		Run:    func(context.Context, Args) (string, error) { return "ok", nil },
	}); err != nil {
		t.Fatal(err)
	}
	m := r.Exec(context.Background(), call("1", "open", "null"), nil)
	if m.Text != "error: invalid arguments" {
		t.Fatalf("expected invalid arguments for null, got %q", m.Text)
	}
	m = r.Exec(context.Background(), call("2", "open", `{"k":"v"}`), nil)
	if m.Text != "ok" {
		t.Fatalf("expected ok for open object, got %q", m.Text)
	}
}

func TestExecWithPolicy(t *testing.T) {
	r := Registry{}
	runs := 0
	var gotPath string
	if err := r.Add("write_file", Tool{
		Source: "/repo",
		Schema: Schema("path:string"),
		Risk:   true,
		Preview: func(a Args) (string, error) {
			return "diff:" + a["path"].(string), nil
		},
		Run: func(_ context.Context, a Args) (string, error) {
			runs++
			gotPath = a["path"].(string)
			return "written", nil
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Default deny without policy/approver/legacy produces no side effects.
	denied := r.ExecWithPolicy(context.Background(), call("1", "write_file", `{"path":"a.txt"}`), nil, nil, nil)
	if denied.Text != "error: denied" || runs != 0 {
		t.Fatalf("expected denied with 0 runs, got %q runs=%d", denied.Text, runs)
	}

	// Cancelled context aborts before running.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cancelled := r.ExecWithPolicy(ctx, call("2", "write_file", `{"path":"a.txt"}`), policy.NewPolicy(policy.AllowToolRule("write_file")), nil, nil)
	if !strings.Contains(cancelled.Text, "context canceled") || runs != 0 {
		t.Fatalf("expected canceled with 0 runs, got %q runs=%d", cancelled.Text, runs)
	}

	// Structured approver receives cloned args and AllowSession avoids re-prompting.
	pol := policy.NewPolicy()
	prompts := 0
	approver := func(_ context.Context, req policy.Request) (policy.Decision, error) {
		prompts++
		if req.Tool != "write_file" || req.Source != "/repo" || req.Preview != "diff:a.txt" {
			t.Fatalf("unexpected request: %+v", req)
		}
		req.Args["path"] = "tampered.txt"
		return policy.AllowSession, nil
	}
	m1 := r.ExecWithPolicy(context.Background(), call("3", "write_file", `{"path":"a.txt"}`), pol, approver, nil)
	if m1.Text != "written" || gotPath != "a.txt" {
		t.Fatalf("first exec failed: msg=%q gotPath=%q", m1.Text, gotPath)
	}
	m2 := r.ExecWithPolicy(context.Background(), call("4", "write_file", `{"path":"b.txt"}`), pol, approver, nil)
	if m2.Text != "written" || gotPath != "b.txt" {
		t.Fatalf("second exec failed: msg=%q gotPath=%q", m2.Text, gotPath)
	}
	if prompts != 1 || runs != 2 {
		t.Fatalf("expected 1 prompt and 2 runs, got prompts=%d runs=%d", prompts, runs)
	}
}

func TestRegistry(t *testing.T) {
	r := Registry{}
	n := 0
	x := Tool{Schema: Schema("a:integer b:integer"), Risk: true, Run: func(_ context.Context, p Args) (string, error) {
		n++
		return fmt.Sprint(p["a"].(float64) + p["b"].(float64)), nil
	}}
	if r.Add("add", x) != nil || r.Add("add", x) == nil {
		t.Fatal()
	}
	for _, s := range []string{"{}", `{"a":2,"b":3}`} {
		r.Exec(context.Background(), call("1", "add", s), nil)
	}
	m := r.Exec(context.Background(), call("2", "add", `{"a":2,"b":3}`), yes)
	if n != 1 || m.Text != "5" || m.ID != "2" {
		t.Fatal(m, n)
	}
}

func yes(string) bool { return true }

func call(id, name, args string) model.Call {
	return model.Call{ID: id, Type: "function", Fn: model.Function{Name: name, Arguments: args}}
}
