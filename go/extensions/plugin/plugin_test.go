package plugin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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

func writeCommandFile(t *testing.T, root, filename, content string) string {
	t.Helper()
	dir := filepath.Join(root, ".agents", "commands")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	full := filepath.Join(dir, filename)
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
	return full
}

func TestLoadCommandTemplatesAndExpand(t *testing.T) {
	t.Run("missing_directory_returns_nil_without_warnings", func(t *testing.T) {
		root := t.TempDir()
		var warnings []string
		got := LoadCommandTemplates(root, func(w string) { warnings = append(warnings, w) })
		if got != nil || len(warnings) != 0 {
			t.Fatalf("got (%v, %v), want (nil, no warnings)", got, warnings)
		}
		if gotEmptyRoot := LoadCommandTemplates("", func(w string) { warnings = append(warnings, w) }); gotEmptyRoot != nil || len(warnings) != 0 {
			t.Fatalf("empty root got (%v, %v)", gotEmptyRoot, warnings)
		}
	})

	t.Run("frontmatter_plain_markdown_sorting_and_expansion", func(t *testing.T) {
		root := t.TempDir()
		writeCommandFile(t, root, "zeta.md", "Run full lint check and report blockers.\n")
		writeCommandFile(t, root, "alpha.md", "---\r\ndescription: \"Review target changes\"\r\n---\r\nInspect $ARGUMENTS for regressions.\r\n---\r\nInclude tests.\r\n")
		writeCommandFile(t, root, "mid.md", "---\ntitle: custom\n---\nSummarize architecture.\n")
		// Non-.md files and subdirectories must be ignored without warnings.
		writeCommandFile(t, root, "notes.txt", "ignored")
		if err := os.MkdirAll(filepath.Join(root, ".agents", "commands", "subdir.md"), 0o755); err != nil {
			t.Fatal(err)
		}

		var warnings []string
		got := LoadCommandTemplates(root, func(w string) { warnings = append(warnings, w) })
		if len(warnings) != 0 {
			t.Fatalf("unexpected warnings: %v", warnings)
		}
		if len(got) != 3 {
			t.Fatalf("len(got) = %d, want 3: %+v", len(got), got)
		}

		// Sorted alphabetically: alpha.md, mid.md, zeta.md
		if got[0].Name != "/alpha" || got[0].Description != "Review target changes" {
			t.Fatalf("got[0] = %+v", got[0])
		}
		if got[0].Path != filepath.Join(".agents", "commands", "alpha.md") {
			t.Fatalf("got[0].Path = %q", got[0].Path)
		}
		if got[0].Body != "Inspect $ARGUMENTS for regressions.\n---\nInclude tests.\n" {
			t.Fatalf("got[0].Body = %q", got[0].Body)
		}

		// $ARGUMENTS expansion
		if exp := got[0].Expand("  go/sdk/core  "); exp != "Inspect go/sdk/core for regressions.\n---\nInclude tests." {
			t.Fatalf("alpha Expand with args = %q", exp)
		}
		if expEmpty := (CommandTemplate{Name: "/echo", Body: "Focus: $ARGUMENTS\n"}).Expand("   "); expEmpty != "Focus:" {
			t.Fatalf("Expand empty $ARGUMENTS = %q, want %q", expEmpty, "Focus:")
		}

		// Frontmatter without description falls back to default description
		if got[1].Name != "/mid" || got[1].Description != "项目命令模板" {
			t.Fatalf("got[1] = %+v", got[1])
		}

		// Plain markdown without frontmatter
		if got[2].Name != "/zeta" || got[2].Description != "项目命令模板" {
			t.Fatalf("got[2] = %+v", got[2])
		}
		if got[2].Body != "Run full lint check and report blockers.\n" {
			t.Fatalf("got[2].Body = %q", got[2].Body)
		}
		// Trailing args expansion when $ARGUMENTS is absent
		if expNoArgs := got[2].Expand("  "); expNoArgs != "Run full lint check and report blockers." {
			t.Fatalf("zeta Expand without args = %q", expNoArgs)
		}
		if expWithArgs := got[2].Expand("  pkg/mcp only  "); expWithArgs != "Run full lint check and report blockers.\n\npkg/mcp only" {
			t.Fatalf("zeta Expand with trailing args = %q", expWithArgs)
		}
	})

	t.Run("warns_and_skips_builtin_collisions_invalid_names_and_empty_bodies", func(t *testing.T) {
		root := t.TempDir()
		builtinsToCheck := []string{
			"help.md", "exit.md", "steer.md", "follow.md", "cancel.md",
			"new.md", "sessions.md", "resume.md", "compact.md",
			"skills.md", "skill.md", "plan.md", "build.md", "model.md",
		}
		for _, f := range builtinsToCheck {
			writeCommandFile(t, root, f, "Attempt to shadow builtin.\n")
		}
		writeCommandFile(t, root, ".md", "Empty name.\n")
		writeCommandFile(t, root, "bad name.md", "Whitespace in command name.\n")
		writeCommandFile(t, root, "empty.md", "   \n\t\n")
		writeCommandFile(t, root, "fm-empty.md", "---\ndescription: Empty body\n---\n   \n")
		writeCommandFile(t, root, "valid-review.md", "---\ndescription: Safe command\n---\nCheck $ARGUMENTS\n")

		var warnings []string
		got := LoadCommandTemplates(root, func(w string) { warnings = append(warnings, w) })
		if len(got) != 1 || got[0].Name != "/valid-review" {
			t.Fatalf("expected only /valid-review to load, got %+v", got)
		}
		wantWarnings := len(builtinsToCheck) + 4
		if len(warnings) != wantWarnings {
			t.Fatalf("len(warnings) = %d, want %d:\n%s", len(warnings), wantWarnings, strings.Join(warnings, "\n"))
		}

		// Nil warn callback must not panic.
		gotNilWarn := LoadCommandTemplates(root, nil)
		if len(gotNilWarn) != 1 || gotNilWarn[0].Name != "/valid-review" {
			t.Fatalf("nil warn run got %+v", gotNilWarn)
		}
	})
}
