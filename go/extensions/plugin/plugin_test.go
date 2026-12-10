package plugin

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
)

func noopTool(out string) tool.Tool {
	return tool.Tool{
		Source:      "plugin",
		Description: "test tool",
		Schema:      tool.Schema(""),
		Risk:        false,
		Run:         func(context.Context, tool.Args) (string, error) { return out, nil },
	}
}

func TestPlanBuiltinPlugin(t *testing.T) {
	p := Plan()
	fn, ok := p.Commands["/test-plan"]
	if !ok || fn == nil {
		t.Fatalf("Plan() missing /test-plan command: %+v", p.Commands)
	}
	want := "Reproduce the failure, check the diff, rerun the failing test and full suite."
	if got := fn(); got != want {
		t.Fatalf("/test-plan() = %q, want %q", got, want)
	}

	var set Set
	reg := tool.Registry{}
	if err := set.Enable(&reg, p); err != nil {
		t.Fatalf("Enable(Plan()) failed: %v", err)
	}
	if len(set) != 1 {
		t.Fatalf("len(set) = %d, want 1", len(set))
	}
	if err := set.Enable(&reg, Plan()); err == nil || !strings.Contains(err.Error(), "/test-plan") {
		t.Fatalf("expected duplicate /test-plan error, got %v", err)
	}
	if len(set) != 1 {
		t.Fatalf("len(set) after duplicate enable = %d, want 1", len(set))
	}
}

func TestEnableRejectsBuiltinCollisions(t *testing.T) {
	for _, token := range strings.Fields(Builtins) {
		if !strings.HasPrefix(token, "/") {
			continue
		}
		t.Run(token, func(t *testing.T) {
			var set Set
			reg := tool.Registry{}
			err := set.Enable(&reg, Plugin{
				Commands: map[string]func() string{
					token: func() string { return "override" },
				},
			})
			if err == nil {
				t.Fatalf("Enable(%s) succeeded, want builtin collision error", token)
			}
			if !strings.Contains(err.Error(), "invalid or duplicate command") {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(set) != 0 {
				t.Fatalf("set mutated on error: len=%d", len(set))
			}
		})
	}
}

func TestEnableRejectsInvalidCommands(t *testing.T) {
	cases := []struct {
		name string
		cmds map[string]func() string
	}{
		{
			name: "empty command name",
			cmds: map[string]func() string{"": func() string { return "x" }},
		},
		{
			name: "missing leading slash",
			cmds: map[string]func() string{"lint": func() string { return "x" }},
		},
		{
			name: "contains space",
			cmds: map[string]func() string{"/run now": func() string { return "x" }},
		},
		{
			name: "contains tab",
			cmds: map[string]func() string{"/run\tnow": func() string { return "x" }},
		},
		{
			name: "contains newline",
			cmds: map[string]func() string{"/run\nnow": func() string { return "x" }},
		},
		{
			name: "nil command handler",
			cmds: map[string]func() string{"/noop": nil},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var set Set
			reg := tool.Registry{}
			err := set.Enable(&reg, Plugin{
				Commands: tc.cmds,
				Tools:    tool.Registry{"safe": noopTool("ok")},
			})
			if err == nil {
				t.Fatalf("Enable(%s) succeeded, want error", tc.name)
			}
			if len(set) != 0 || len(reg) != 0 {
				t.Fatalf("state mutated on invalid command: len(set)=%d len(reg)=%d", len(set), len(reg))
			}
		})
	}
}

func TestEnableToolConflictsAndRiskEnforcement(t *testing.T) {
	var set Set
	reg := tool.Registry{}
	if err := reg.Add("builtin_tool", noopTool("builtin")); err != nil {
		t.Fatal(err)
	}

	origCmds := map[string]func() string{
		"/alpha": func() string { return "alpha-ok" },
	}
	origTools := tool.Registry{
		"alpha_tool": noopTool("from-alpha"),
	}
	if err := set.Enable(&reg, Plugin{Commands: origCmds, Tools: origTools}); err != nil {
		t.Fatalf("Enable alpha failed: %v", err)
	}

	// Plugin tools must always be marked Risk=true without mutating caller's input map.
	if !reg["alpha_tool"].Risk {
		t.Fatal("expected enabled plugin tool to have Risk=true")
	}
	if origTools["alpha_tool"].Risk {
		t.Fatal("Enable mutated caller's tool map Risk field")
	}

	// Mutating caller's command map after Enable must not affect stored commands.
	origCmds["/injected"] = func() string { return "injected" }
	if _, leaked := set[0].Commands["/injected"]; leaked {
		t.Fatal("Enable did not clone plugin Commands map")
	}

	// Risk=true must require approval when executed through Registry.Exec.
	call := model.Call{ID: "c1", Fn: model.Function{Name: "alpha_tool", Arguments: "{}"}}
	denied := reg.Exec(context.Background(), call, func(string) bool { return false })
	if denied.Text != "error: denied" {
		t.Fatalf("expected denied without approval, got %q", denied.Text)
	}
	approved := reg.Exec(context.Background(), call, func(string) bool { return true })
	if approved.Text != "from-alpha" {
		t.Fatalf("expected tool output when approved, got %q", approved.Text)
	}

	// Tool conflict with an existing registry tool must fail atomically without leaking sibling tools or commands.
	err := set.Enable(&reg, Plugin{
		Commands: map[string]func() string{"/beta": func() string { return "beta" }},
		Tools: tool.Registry{
			"beta_only":    noopTool("beta"),
			"builtin_tool": noopTool("conflict"),
		},
	})
	if err == nil {
		t.Fatal("expected error for duplicate tool name")
	}
	if len(set) != 1 {
		t.Fatalf("len(set) = %d, want 1 after failed tool registration", len(set))
	}
	if _, leaked := reg["beta_only"]; leaked {
		t.Fatal("failed Enable leaked sibling tool into registry")
	}

	// Invalid tool (nil Run) must also fail atomically.
	err = set.Enable(&reg, Plugin{
		Commands: map[string]func() string{"/gamma": func() string { return "gamma" }},
		Tools: tool.Registry{
			"gamma_good": noopTool("ok"),
			"gamma_bad":  {Description: "missing run"},
		},
	})
	if err == nil {
		t.Fatal("expected error for tool with nil Run")
	}
	if len(set) != 1 {
		t.Fatalf("len(set) = %d, want 1 after nil Run failure", len(set))
	}
	if _, leaked := reg["gamma_good"]; leaked {
		t.Fatal("failed Enable leaked gamma_good into registry")
	}

	// Duplicate command across distinct plugins must fail atomically.
	err = set.Enable(&reg, Plugin{
		Commands: map[string]func() string{"/alpha": func() string { return "dup" }},
		Tools:    tool.Registry{"delta_tool": noopTool("delta")},
	})
	if err == nil || !strings.Contains(err.Error(), "/alpha") {
		t.Fatalf("expected duplicate /alpha error, got %v", err)
	}
	if _, leaked := reg["delta_tool"]; leaked {
		t.Fatal("failed Enable leaked delta_tool into registry")
	}
}

func TestEnablePreservesCommandsAndHooks(t *testing.T) {
	var set Set
	reg := tool.Registry{}
	var order []string
	beforeErr := errors.New("blocked by policy")
	afterErr := errors.New("observer failed")

	p1 := Plugin{
		Commands: map[string]func() string{"/first": func() string { return "one" }},
		Tools:    tool.Registry{"tool1": noopTool("1")},
		Before: func(c model.Call) error {
			order = append(order, "before1:"+c.Fn.Name)
			return nil
		},
		After: func(m model.Message) error {
			order = append(order, "after1:"+m.Text)
			return nil
		},
	}
	p2 := Plugin{
		Commands: map[string]func() string{"/second": func() string { return "two" }},
		Tools:    tool.Registry{"tool2": noopTool("2")},
		Before: func(c model.Call) error {
			order = append(order, "before2:"+c.Fn.Name)
			if c.Fn.Name == "blocked" {
				return beforeErr
			}
			return nil
		},
		After: func(m model.Message) error {
			order = append(order, "after2:"+m.Text)
			return afterErr
		},
	}

	if err := set.Enable(&reg, p1); err != nil {
		t.Fatalf("Enable p1: %v", err)
	}
	if err := set.Enable(&reg, p2); err != nil {
		t.Fatalf("Enable p2: %v", err)
	}

	// Collect commands from enabled plugins.
	commands := map[string]func() string{}
	for _, p := range set {
		for name, fn := range p.Commands {
			commands[name] = fn
		}
	}
	if len(commands) != 2 || commands["/first"]() != "one" || commands["/second"]() != "two" {
		t.Fatalf("unexpected collected commands: %v", commands)
	}

	// Invoke Before hooks in registration order and verify error propagation.
	var gotBeforeErr error
	for _, p := range set {
		if p.Before != nil {
			if err := p.Before(model.Call{ID: "1", Fn: model.Function{Name: "blocked"}}); err != nil {
				gotBeforeErr = err
				break
			}
		}
	}
	if !errors.Is(gotBeforeErr, beforeErr) {
		t.Fatalf("Before error = %v, want %v", gotBeforeErr, beforeErr)
	}

	// Invoke After hooks in registration order and verify error propagation.
	var afterErrors []error
	for _, p := range set {
		if p.After != nil {
			if err := p.After(model.Message{Role: "tool", Text: "done"}); err != nil {
				afterErrors = append(afterErrors, err)
			}
		}
	}
	if len(afterErrors) != 1 || !errors.Is(afterErrors[0], afterErr) {
		t.Fatalf("After errors = %v, want [%v]", afterErrors, afterErr)
	}

	wantOrder := []string{"before1:blocked", "before2:blocked", "after1:done", "after2:done"}
	if strings.Join(order, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("hook order = %v, want %v", order, wantOrder)
	}
}
