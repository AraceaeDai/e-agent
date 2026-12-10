package policy

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

func TestLegacyCheck(t *testing.T) {
	if err := Check(nil, "detail"); err == nil {
		t.Fatal("expected nil approve to deny")
	}
	if err := Check(func(string) bool { return false }, "detail"); err == nil {
		t.Fatal("expected false approve to deny")
	}
	var got string
	if err := Check(func(d string) bool { got = d; return true }, "hello"); err != nil || got != "hello" {
		t.Fatalf("unexpected result: err=%v got=%q", err, got)
	}
}

func TestDecisionAndRuleEffectStrings(t *testing.T) {
	if Deny.String() != "deny" || AllowOnce.String() != "allow_once" || AllowSession.String() != "allow_session" {
		t.Fatalf("unexpected Decision strings: %q %q %q", Deny, AllowOnce, AllowSession)
	}
	if Decision(99).String() != "deny" {
		t.Fatalf("unknown decision should format as deny, got %q", Decision(99))
	}
	if RuleAsk.String() != "ask" || RuleAllow.String() != "allow" || RuleDeny.String() != "deny" {
		t.Fatalf("unexpected RuleEffect strings: %q %q %q", RuleAsk, RuleAllow, RuleDeny)
	}
	if RuleEffect(99).String() != "ask" {
		t.Fatalf("unknown effect should format as ask, got %q", RuleEffect(99))
	}
}

func TestRequestEffectiveDetail(t *testing.T) {
	explicit := Request{Tool: "run_command", Detail: "custom detail"}
	if got := explicit.EffectiveDetail(); got != "custom detail" {
		t.Fatalf("got %q, want custom detail", got)
	}
	fallback := Request{
		Tool:    "edit_file",
		Source:  "/repo",
		Args:    map[string]any{"path": "a.go"},
		Preview: "--- a/a.go",
	}
	got := fallback.EffectiveDetail()
	for _, want := range []string{"tool=edit_file", "source=/repo", `args={"path":"a.go"}`, "--- a/a.go"} {
		if !strings.Contains(got, want) {
			t.Fatalf("EffectiveDetail() = %q, missing %q", got, want)
		}
	}
}

func TestCheckRequestDefaultDenyAndLegacyFallback(t *testing.T) {
	ctx := context.Background()
	req := Request{Tool: "edit_file", Source: "/repo", Preview: "diff", Detail: "/repo edit_file diff"}

	if err := CheckRequest(ctx, nil, nil, nil, req); err == nil {
		t.Fatal("expected default deny when no policy/approver/legacy provided")
	}

	var saw string
	err := CheckRequest(ctx, nil, nil, func(detail string) bool {
		saw = detail
		return true
	}, req)
	if err != nil {
		t.Fatalf("unexpected legacy allow error: %v", err)
	}
	if saw != req.Detail {
		t.Fatalf("legacy saw %q, want %q", saw, req.Detail)
	}

	if err := CheckRequest(ctx, nil, nil, func(string) bool { return false }, req); err == nil {
		t.Fatal("expected legacy deny error")
	}
}

func TestCheckRequestApproverDecisions(t *testing.T) {
	ctx := context.Background()
	req := Request{Tool: "write_file", Source: "/repo", Preview: "hello"}

	// Deny
	pol := NewPolicy()
	if err := pol.Check(ctx, func(context.Context, Request) (Decision, error) {
		return Deny, nil
	}, nil, req); err == nil {
		t.Fatal("expected deny error")
	}
	if pol.IsSessionAllowed("write_file") {
		t.Fatal("denied tool must not be session-allowed")
	}

	// AllowOnce does not cache
	prompts := 0
	allowOnce := func(context.Context, Request) (Decision, error) {
		prompts++
		return AllowOnce, nil
	}
	if err := pol.Check(ctx, allowOnce, nil, req); err != nil {
		t.Fatalf("allowOnce first call failed: %v", err)
	}
	if err := pol.Check(ctx, allowOnce, nil, req); err != nil {
		t.Fatalf("allowOnce second call failed: %v", err)
	}
	if prompts != 2 {
		t.Fatalf("expected 2 prompts for AllowOnce, got %d", prompts)
	}

	// AllowSession caches tool and avoids second prompt
	prompts = 0
	allowSession := func(context.Context, Request) (Decision, error) {
		prompts++
		return AllowSession, nil
	}
	if err := pol.Check(ctx, allowSession, nil, req); err != nil {
		t.Fatalf("allowSession first call failed: %v", err)
	}
	if err := pol.Check(ctx, allowSession, nil, req); err != nil {
		t.Fatalf("allowSession second call failed: %v", err)
	}
	if prompts != 1 {
		t.Fatalf("expected 1 prompt for AllowSession, got %d", prompts)
	}
	if !pol.IsSessionAllowed("write_file") {
		t.Fatal("expected write_file to be session-allowed")
	}

	// Different tool still prompts
	other := Request{Tool: "edit_file", Source: "/repo"}
	if err := pol.Check(ctx, allowSession, nil, other); err != nil {
		t.Fatalf("other tool failed: %v", err)
	}
	if prompts != 2 {
		t.Fatalf("expected prompt for different tool, got %d", prompts)
	}

	// ResetSession clears cached tools
	pol.ResetSession()
	if pol.IsSessionAllowed("write_file") {
		t.Fatal("expected ResetSession to clear allowlist")
	}

	// Approver error propagates
	wantErr := errors.New("prompt failed")
	if err := pol.Check(ctx, func(context.Context, Request) (Decision, error) {
		return AllowOnce, wantErr
	}, nil, req); !errors.Is(err, wantErr) {
		t.Fatalf("got %v, want %v", err, wantErr)
	}
}

func TestCheckRequestContextCancellation(t *testing.T) {
	req := Request{Tool: "run_command"}

	// Cancelled before check: never invokes approver or legacy callback.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := false
	err := CheckRequest(ctx, NewPolicy(AllowToolRule("run_command")), func(context.Context, Request) (Decision, error) {
		called = true
		return AllowSession, nil
	}, func(string) bool {
		called = true
		return true
	}, req)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if called {
		t.Fatal("cancelled context must not invoke approver")
	}

	// Cancelled during approval: returns context.Canceled and never caches AllowSession.
	ctx2, cancel2 := context.WithCancel(context.Background())
	pol := NewPolicy()
	err = pol.Check(ctx2, func(c context.Context, _ Request) (Decision, error) {
		cancel2()
		<-c.Done()
		return AllowSession, nil
	}, nil, req)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if pol.IsSessionAllowed("run_command") {
		t.Fatal("cancelled approval must not record session allow")
	}
}

func TestPolicyRulePriorityAndOverrides(t *testing.T) {
	ctx := context.Background()

	// Deny overrides session allowlist and skips prompting.
	pol := NewPolicy(DenyToolRule("run_command"))
	pol.AllowToolForSession("run_command")
	prompted := false
	err := pol.Check(ctx, func(context.Context, Request) (Decision, error) {
		prompted = true
		return AllowOnce, nil
	}, nil, Request{Tool: "run_command"})
	if err == nil {
		t.Fatal("expected DenyToolRule to override session allow")
	}
	if prompted {
		t.Fatal("DenyToolRule must reject without prompting")
	}

	// Allow rule allows immediately without prompting.
	polAllow := NewPolicy(AllowToolRule("edit_file"))
	err = polAllow.Check(ctx, func(context.Context, Request) (Decision, error) {
		t.Fatal("AllowToolRule should not prompt")
		return Deny, nil
	}, nil, Request{Tool: "edit_file"})
	if err != nil {
		t.Fatalf("expected AllowToolRule to allow, got %v", err)
	}

	// Rule ordering: first non-Ask rule wins.
	polDenyFirst := NewPolicy(DenyToolRule("edit_file"), AllowToolRule("edit_file"))
	if got := polDenyFirst.Evaluate(Request{Tool: "edit_file"}); got != RuleDeny {
		t.Fatalf("got %v, want RuleDeny", got)
	}
	polAllowFirst := NewPolicy(AllowToolRule("edit_file"), DenyToolRule("edit_file"))
	if got := polAllowFirst.Evaluate(Request{Tool: "edit_file"}); got != RuleAllow {
		t.Fatalf("got %v, want RuleAllow", got)
	}
}

func TestPolicyConcurrency(t *testing.T) {
	pol := NewPolicy(ReadOnlyCommandsRule())
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pol.AllowToolForSession("edit_file")
			_ = pol.IsSessionAllowed("edit_file")
			_ = pol.Evaluate(Request{Tool: "run_command", Args: map[string]any{"argv": []any{"git", "status"}}})
		}()
	}
	wg.Wait()
}

func TestReadOnlyCommandsRule(t *testing.T) {
	rule := ReadOnlyCommandsRule()

	allowed := [][]string{
		{"go", "test", "./..."},
		{"go", "test", "-v", "-race", "-run", "TestFoo", "./sdk/..."},
		{"go", "vet", "./..."},
		{"go", "list", "-m", "all"},
		{"go", "list", "./..."},
		{"go", "version"},
		{"git", "status"},
		{"git", "status", "--short"},
		{"git", "diff"},
		{"git", "diff", "HEAD~1", "--", "go/"},
		{"git", "log", "-n", "10", "--oneline"},
		{"git", "show", "HEAD"},
		{"git", "branch", "--show-current"},
		{"git", "branch"},
		{"git", "branch", "-a"},
		{"ls", "-la"},
		{"pwd"},
		{"cat", "README.md"},
		{"head", "-n", "20", "main.go"},
		{"tail", "-n", "20", "main.go"},
		{"wc", "-l", "main.go"},
		{"which", "go"},
		{"find", ".", "-name", "*.go", "-maxdepth", "3"},
	}

	for _, argv := range allowed {
		anySlice := make([]any, len(argv))
		for i, s := range argv {
			anySlice[i] = s
		}
		for _, key := range []string{"argv", "args"} {
			req := Request{Tool: "run_command", Args: map[string]any{key: anySlice}}
			if got := rule(req); got != RuleAllow {
				t.Errorf("ReadOnlyCommandsRule(%s=%v) = %v, want RuleAllow", key, argv, got)
			}
		}
		reqTyped := Request{Tool: "run_command", Args: map[string]any{"argv": argv}}
		if got := rule(reqTyped); got != RuleAllow {
			t.Errorf("ReadOnlyCommandsRule([]string=%v) = %v, want RuleAllow", argv, got)
		}
	}

	ask := [][]string{
		// Shell interpreters
		{"sh", "-c", "ls"},
		{"bash", "-c", "git status"},
		{"zsh", "-c", "pwd"},
		{"powershell", "-Command", "Get-ChildItem"},
		{"pwsh", "-c", "ls"},
		{"cmd", "/c", "dir"},
		{"/bin/sh", "-c", "ls"},
		// Path-qualified binaries
		{"./go", "test", "./..."},
		{"/usr/bin/git", "status"},
		// Mutating utilities
		{"rm", "-rf", "/tmp/foo"},
		{"mv", "a", "b"},
		{"cp", "a", "b"},
		{"chmod", "+x", "script.sh"},
		{"curl", "https://example.com"},
		// Go mutating or dangerous flags
		{"go", "run", "."},
		{"go", "build", "./..."},
		{"go", "install", "./cmd/eagent"},
		{"go", "get", "example.com/pkg"},
		{"go", "mod", "tidy"},
		{"go", "generate", "./..."},
		{"go", "test", "-exec", "evil", "./..."},
		{"go", "test", "-exec=evil", "./..."},
		{"go", "test", "--exec=evil", "./..."},
		{"go", "test", "-toolexec", "evil", "./..."},
		{"go", "test", "-o", "out.test", "./..."},
		{"go", "test", "-c", "./..."},
		{"go", "test", "-coverprofile=cov.out", "./..."},
		{"go", "vet", "-vettool=evil", "./..."},
		{"go", "list", "-toolexec=evil", "./..."},
		// Git mutating or dangerous options
		{"git", "push"},
		{"git", "checkout", "main"},
		{"git", "reset", "--hard"},
		{"git", "commit", "-m", "msg"},
		{"git", "add", "."},
		{"git", "clean", "-fd"},
		{"git", "branch", "new-branch"},
		{"git", "branch", "-D", "old-branch"},
		{"git", "-c", "core.pager=evil", "status"},
		{"git", "diff", "--output=out.patch"},
		{"git", "diff", "--ext-diff"},
		{"git", "log", "--output=log.txt"},
		{"git", "show", "--output=show.txt", "HEAD"},
		// Find dangerous actions
		{"find", ".", "-exec", "rm", "{}", ";"},
		{"find", ".", "-execdir", "sh", "-c", "id", ";"},
		{"find", ".", "-ok", "rm", "{}", ";"},
		{"find", ".", "-delete"},
		{"find", ".", "-fprint", "out.txt"},
		// Blocking tail
		{"tail", "-f", "app.log"},
		{"tail", "--follow", "app.log"},
	}

	for _, argv := range ask {
		anySlice := make([]any, len(argv))
		for i, s := range argv {
			anySlice[i] = s
		}
		req := Request{Tool: "run_command", Args: map[string]any{"argv": anySlice}}
		if got := rule(req); got != RuleAsk {
			t.Errorf("ReadOnlyCommandsRule(%v) = %v, want RuleAsk", argv, got)
		}
	}

	// Non-run_command tool or malformed args must return RuleAsk.
	if got := rule(Request{Tool: "edit_file", Args: map[string]any{"argv": []any{"ls"}}}); got != RuleAsk {
		t.Fatalf("non-run_command got %v, want RuleAsk", got)
	}
	if got := rule(Request{Tool: "run_command", Args: map[string]any{}}); got != RuleAsk {
		t.Fatalf("empty args got %v, want RuleAsk", got)
	}
	if got := rule(Request{Tool: "run_command", Args: map[string]any{"argv": []any{"ls", 123}}}); got != RuleAsk {
		t.Fatalf("non-string argv element got %v, want RuleAsk", got)
	}
}
