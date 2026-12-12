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
		{"git", "ls-files"},
		{"git", "rev-parse", "HEAD"},
		{"ls", "-la"},
		{"pwd"},
		{"cat", "README.md"},
		{"head", "-n", "20", "main.go"},
		{"tail", "-n", "20", "main.go"},
		{"wc", "-l", "main.go"},
		{"which", "go"},
		{"find", ".", "-name", "*.go", "-maxdepth", "3"},
		{"rg", "foo"},
		{"rg", "-n", "pattern", "go/"},
		{"grep", "foo", "bar"},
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
		{"git", "ls-files", "--output=files.txt"},
		{"git", "rev-parse", "--output=rev.txt", "HEAD"},
		// Ripgrep preprocessor execution
		{"rg", "--pre=sh", "foo"},
		{"rg", "--pre", "sh", "foo"},
		{"rg", "--pre-glob=*", "foo"},
		{"rg", "--pre-glob", "*", "foo"},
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

func TestScopedSessionApproval(t *testing.T) {
	ctx := context.Background()

	cmdReq := func(argv ...string) Request {
		return Request{
			Tool: "run_command",
			Args: map[string]any{"argv": argv},
		}
	}

	// Verify SessionScope categorization directly.
	if got := SessionScope(Request{Tool: "edit_file"}); got != "edit_file" {
		t.Fatalf("SessionScope(edit_file) = %q, want edit_file", got)
	}
	if got := SessionScope(Request{Tool: "run_command"}); got != "run_command" {
		t.Fatalf("SessionScope(empty run_command) = %q, want run_command", got)
	}
	if got := SessionScope(cmdReq("go", "build", "./...")); got != "run_command:sub:go build" {
		t.Fatalf("SessionScope(go build) = %q, want run_command:sub:go build", got)
	}
	if got := SessionScope(cmdReq("go", "-h")); got != "run_command:bin:go" {
		t.Fatalf("SessionScope(go -h) = %q, want run_command:bin:go", got)
	}
	if got := SessionScope(cmdReq("curl", "https://example.com")); got != "run_command:bin:curl" {
		t.Fatalf("SessionScope(curl) = %q, want run_command:bin:curl", got)
	}
	if got := SessionScope(cmdReq(`C:\Windows\System32\cmd.exe`, "/c", "echo hi")); !strings.HasPrefix(got, "run_command:exact:") {
		t.Fatalf("SessionScope(cmd.exe) = %q, want run_command:exact:*", got)
	}
	if got := SessionScope(cmdReq("/bin/bash", "-c", "echo hi")); !strings.HasPrefix(got, "run_command:exact:") {
		t.Fatalf("SessionScope(/bin/bash) = %q, want run_command:exact:*", got)
	}

	pol := NewPolicy()
	prompts := 0
	allowSessionOnce := func(_ context.Context, _ Request) (Decision, error) {
		prompts++
		return AllowSession, nil
	}
	denyIfPrompted := func(_ context.Context, r Request) (Decision, error) {
		prompts++
		return Deny, nil
	}

	// 1. Approving `go build ./...` for session allows `go build ./cmd/...`,
	// does NOT mark blanket `run_command` allowed, and STILL prompts for `go generate` and `rm -rf`.
	if err := pol.Check(ctx, allowSessionOnce, nil, cmdReq("go", "build", "./...")); err != nil {
		t.Fatalf("go build first approval failed: %v", err)
	}
	if prompts != 1 {
		t.Fatalf("expected 1 prompt, got %d", prompts)
	}
	if pol.IsSessionAllowed("run_command") {
		t.Fatal("scoped run_command approval must not set blanket IsSessionAllowed(run_command)")
	}
	if !pol.IsRequestSessionAllowed(cmdReq("go", "build", "./cmd/eagent")) {
		t.Fatal("expected go build ./cmd/eagent to be session-allowed")
	}
	if err := pol.Check(ctx, denyIfPrompted, nil, cmdReq("go", "build", "./cmd/...")); err != nil {
		t.Fatalf("expected go build ./cmd/... to pass without prompting: %v", err)
	}
	if prompts != 1 {
		t.Fatalf("expected no additional prompt for go build ./cmd/..., got %d", prompts)
	}

	// Different go subcommand must still prompt.
	if err := pol.Check(ctx, denyIfPrompted, nil, cmdReq("go", "generate", "./...")); err == nil {
		t.Fatal("expected go generate to prompt and be denied")
	}
	if prompts != 2 {
		t.Fatalf("expected prompt for go generate, got %d", prompts)
	}

	// Unrelated dangerous command must still prompt.
	if err := pol.Check(ctx, denyIfPrompted, nil, cmdReq("rm", "-rf", "/tmp/foo")); err == nil {
		t.Fatal("expected rm -rf to prompt and be denied")
	}
	if prompts != 3 {
		t.Fatalf("expected prompt for rm -rf, got %d", prompts)
	}

	// 2. Shell interpreter exact scoping: `sh -c "echo a"` allows exact repeat, NOT `sh -c "rm -rf"`.
	if err := pol.Check(ctx, allowSessionOnce, nil, cmdReq("sh", "-c", "echo a")); err != nil {
		t.Fatalf("sh -c echo a approval failed: %v", err)
	}
	if prompts != 4 {
		t.Fatalf("expected prompt for first sh -c echo a, got %d", prompts)
	}
	if err := pol.Check(ctx, denyIfPrompted, nil, cmdReq("sh", "-c", "echo a")); err != nil {
		t.Fatalf("expected identical sh -c echo a to be session-allowed: %v", err)
	}
	if prompts != 4 {
		t.Fatalf("expected no prompt for identical sh -c echo a, got %d", prompts)
	}
	if err := pol.Check(ctx, denyIfPrompted, nil, cmdReq("sh", "-c", "rm -rf")); err == nil {
		t.Fatal("expected different sh -c payload to prompt and be denied")
	}
	if prompts != 5 {
		t.Fatalf("expected prompt for sh -c rm -rf, got %d", prompts)
	}

	// 3. ResetSession clears scoped approvals.
	pol.ResetSession()
	if pol.IsRequestSessionAllowed(cmdReq("go", "build", "./...")) {
		t.Fatal("expected ResetSession to clear scoped go build approval")
	}
	if pol.IsRequestSessionAllowed(cmdReq("sh", "-c", "echo a")) {
		t.Fatal("expected ResetSession to clear scoped sh approval")
	}
	if err := pol.Check(ctx, denyIfPrompted, nil, cmdReq("go", "build", "./...")); err == nil {
		t.Fatal("expected go build to prompt again after ResetSession")
	}

	// 4. Explicit AllowToolForSession("run_command") still allows all run_command invocations.
	pol.AllowToolForSession("run_command")
	if !pol.IsSessionAllowed("run_command") {
		t.Fatal("expected blanket IsSessionAllowed(run_command) to be true")
	}
	for _, req := range []Request{
		cmdReq("rm", "-rf", "/tmp/foo"),
		cmdReq("sh", "-c", "rm -rf /tmp/foo"),
		cmdReq("go", "generate", "./..."),
	} {
		if !pol.IsRequestSessionAllowed(req) {
			t.Fatalf("expected blanket tool allow to permit %v", req.Args)
		}
		if err := pol.Check(ctx, denyIfPrompted, nil, req); err != nil {
			t.Fatalf("expected blanket tool allow to skip prompt for %v: %v", req.Args, err)
		}
	}

	// ResetSession also clears blanket tool allow.
	pol.ResetSession()
	if pol.IsSessionAllowed("run_command") || pol.IsRequestSessionAllowed(cmdReq("go", "build", "./...")) {
		t.Fatal("expected ResetSession to clear both blanket and scoped session entries")
	}

	// Synthetic Request{Tool: "run_command"} with empty Args falls back to tool-level session allow.
	if err := pol.Check(ctx, allowSessionOnce, nil, Request{Tool: "run_command"}); err != nil {
		t.Fatalf("synthetic empty run_command failed: %v", err)
	}
	if !pol.IsSessionAllowed("run_command") {
		t.Fatal("expected empty-Args run_command AllowSession to fall back to tool-level allow")
	}
}

func TestPlanModeRules(t *testing.T) {
	ctx := context.Background()
	pol := NewPolicy(PlanModeRules()...)

	// Denies edit_file and write_file unconditionally (even if session-allowed).
	for _, tool := range []string{"edit_file", "write_file"} {
		pol.AllowToolForSession(tool)
		req := Request{Tool: tool, Args: map[string]any{"path": "main.go"}}
		if got := pol.Evaluate(req); got != RuleDeny {
			t.Fatalf("PlanModeRules Evaluate(%s) = %v, want RuleDeny", tool, got)
		}
		err := pol.Check(ctx, func(context.Context, Request) (Decision, error) {
			t.Fatalf("PlanModeRules must not prompt for denied tool %s", tool)
			return AllowOnce, nil
		}, nil, req)
		if err == nil {
			t.Fatalf("expected %s to be denied in plan mode", tool)
		}
	}
	pol.ResetSession()

	// Allows safe read-only commands without prompting.
	for _, argv := range [][]string{
		{"rg", "PlanModeRules"},
		{"grep", "Policy", "approval.go"},
		{"git", "ls-files"},
		{"git", "rev-parse", "HEAD"},
		{"go", "test", "./..."},
	} {
		req := Request{Tool: "run_command", Args: map[string]any{"argv": argv}}
		if got := pol.Evaluate(req); got != RuleAllow {
			t.Fatalf("PlanModeRules Evaluate(%v) = %v, want RuleAllow", argv, got)
		}
		err := pol.Check(ctx, func(context.Context, Request) (Decision, error) {
			t.Fatalf("PlanModeRules should not prompt for safe command %v", argv)
			return Deny, nil
		}, nil, req)
		if err != nil {
			t.Fatalf("expected safe command %v to be allowed: %v", argv, err)
		}
	}

	// Asks on mutating or unsafe commands.
	for _, argv := range [][]string{
		{"go", "build", "./..."},
		{"rm", "-rf", "/tmp/foo"},
		{"rg", "--pre=sh", "foo"},
	} {
		req := Request{Tool: "run_command", Args: map[string]any{"argv": argv}}
		if got := pol.Evaluate(req); got != RuleAsk {
			t.Fatalf("PlanModeRules Evaluate(%v) = %v, want RuleAsk", argv, got)
		}
		prompted := false
		err := pol.Check(ctx, func(context.Context, Request) (Decision, error) {
			prompted = true
			return Deny, nil
		}, nil, req)
		if err == nil || !prompted {
			t.Fatalf("expected mutating command %v to prompt (prompted=%v, err=%v)", argv, prompted, err)
		}
	}
}

func TestLoopDetector(t *testing.T) {
	// Default threshold (<= 0 defaults to 3) with JSON key canonicalization.
	det := NewLoopDetector(0)

	c, trig := det.Record("read_file", `{"b": 1, "a": {"z": true, "y": "ok"}}`)
	if c != 1 || trig {
		t.Fatalf("call 1: got count=%d triggered=%v, want 1, false", c, trig)
	}
	c, trig = det.Record("read_file", `{"a":{"y":"ok","z":true},"b":1}`)
	if c != 2 || trig {
		t.Fatalf("call 2 (reordered keys): got count=%d triggered=%v, want 2, false", c, trig)
	}
	c, trig = det.Record("read_file", `  { "b": 1, "a": { "y": "ok", "z": true } }  `)
	if c != 3 || !trig {
		t.Fatalf("call 3 (reordered keys + whitespace): got count=%d triggered=%v, want 3, true", c, trig)
	}
	c, trig = det.Record("read_file", `{"a":{"y":"ok","z":true},"b":1}`)
	if c != 4 || !trig {
		t.Fatalf("call 4: got count=%d triggered=%v, want 4, true", c, trig)
	}

	// Changing args resets count to 1.
	c, trig = det.Record("read_file", `{"a":{"y":"different","z":true},"b":1}`)
	if c != 1 || trig {
		t.Fatalf("after arg change: got count=%d triggered=%v, want 1, false", c, trig)
	}

	// Changing tool name with identical args resets count to 1.
	c, trig = det.Record("other_tool", `{"a":{"y":"different","z":true},"b":1}`)
	if c != 1 || trig {
		t.Fatalf("after tool change: got count=%d triggered=%v, want 1, false", c, trig)
	}

	// Non-JSON raw args fall back to trimmed comparison.
	c, trig = det.Record("raw_tool", "  not-json  ")
	if c != 1 || trig {
		t.Fatalf("raw 1: got count=%d triggered=%v, want 1, false", c, trig)
	}
	c, trig = det.Record("raw_tool", "not-json")
	if c != 2 || trig {
		t.Fatalf("raw 2: got count=%d triggered=%v, want 2, false", c, trig)
	}

	// Reset clears tracked state.
	det.Reset()
	c, trig = det.Record("raw_tool", "not-json")
	if c != 1 || trig {
		t.Fatalf("after Reset: got count=%d triggered=%v, want 1, false", c, trig)
	}

	// Custom threshold and concurrency safety.
	custom := NewLoopDetector(2)
	if c, trig := custom.Record("t", `{}`); c != 1 || trig {
		t.Fatalf("custom 1: got %d, %v", c, trig)
	}
	if c, trig := custom.Record("t", `{}`); c != 2 || !trig {
		t.Fatalf("custom 2: got %d, %v", c, trig)
	}

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_, _ = det.Record("read_file", `{"x":1,"y":2}`)
				if j%7 == 0 && id == 0 {
					det.Reset()
				}
			}
		}(i)
	}
	wg.Wait()
}
