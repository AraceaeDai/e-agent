package policy

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

// ErrYield signals that an approval decision cannot complete synchronously in the
// current worker and the run should checkpoint and yield its execution slot.
var ErrYield = errors.New("approval yielded")

// DenialError carries a user- or policy-supplied denial message back to the model.
type DenialError struct {
	Reason string
}

func (e *DenialError) Error() string {
	if strings.TrimSpace(e.Reason) == "" {
		return "denied"
	}
	return "denied: " + strings.TrimSpace(e.Reason)
}

// DenyWithReason constructs a DenialError whose reason is surfaced in the tool result.
func DenyWithReason(reason string) error {
	return &DenialError{Reason: reason}
}

// IsYield reports whether err requests yielding the current tool batch.
func IsYield(err error) bool {
	return errors.Is(err, ErrYield)
}

// Approve receives a description of a proposed operation.
type Approve = func(string) bool

// Check denies a risky operation when the caller provides no approval callback.
func Check(approve Approve, detail string) error {
	if approve == nil || !approve(detail) {
		return errors.New("denied")
	}
	return nil
}

// Request describes a tool invocation evaluated by Policy and Approver.
type Request struct {
	CallID  string
	Tool    string
	Source  string
	Args    map[string]any
	Preview string
	Detail  string
	Risk    bool
	Tainted bool
}

// EffectiveDetail returns Detail when set, or builds a human-readable fallback
// from Tool, Source, Args, and Preview.
func (r Request) EffectiveDetail() string {
	if r.Detail != "" {
		return r.Detail
	}
	var parts []string
	if r.Tool != "" {
		parts = append(parts, "tool="+r.Tool)
	}
	if r.Source != "" {
		parts = append(parts, "source="+r.Source)
	}
	if len(r.Args) > 0 {
		if b, err := json.Marshal(r.Args); err == nil {
			parts = append(parts, "args="+string(b))
		}
	}
	if r.Preview != "" {
		parts = append(parts, r.Preview)
	}
	return strings.Join(parts, " ")
}

// Decision is the outcome returned by an Approver.
// The zero value is Deny.
type Decision int

const (
	// Deny rejects the tool invocation.
	Deny Decision = iota
	// AllowOnce permits only the current tool invocation.
	AllowOnce
	// AllowSession permits the current invocation and remembers the tool for the session.
	AllowSession
)

// String returns a human-readable representation of the decision.
func (d Decision) String() string {
	switch d {
	case Deny:
		return "deny"
	case AllowOnce:
		return "allow_once"
	case AllowSession:
		return "allow_session"
	default:
		return "deny"
	}
}

// Approver decides whether to allow a structured approval request.
// Implementations should respect ctx cancellation and may return ErrYield or
// DenyWithReason to suspend the run or pass feedback to the model.
type Approver = func(context.Context, Request) (Decision, error)

// RuleEffect indicates whether a policy rule allows, denies, or defers to approval.
// The zero value is RuleAsk.
type RuleEffect int

const (
	// RuleAsk defers the decision to session allowlists and interactive approval.
	RuleAsk RuleEffect = iota
	// RuleAllow permits the invocation immediately without prompting.
	RuleAllow
	// RuleDeny rejects the invocation immediately without prompting, overriding session allowlists.
	RuleDeny
)

// String returns a human-readable representation of the rule effect.
func (e RuleEffect) String() string {
	switch e {
	case RuleAsk:
		return "ask"
	case RuleAllow:
		return "allow"
	case RuleDeny:
		return "deny"
	default:
		return "ask"
	}
}

// Rule inspects a Request and returns whether to allow, deny, or ask.
type Rule func(Request) RuleEffect

// Policy evaluates ordered approval rules and caches session-allowed tools and request scopes.
// Policy is safe for concurrent use.
type Policy struct {
	mu             sync.Mutex
	rules          []Rule
	enforceAll     bool
	sessionAllowed map[string]bool
	sessionScopes  map[string]bool
}

// NewPolicy constructs a Policy with optional ordered rules.
func NewPolicy(rules ...Rule) *Policy {
	p := &Policy{
		sessionAllowed: make(map[string]bool),
		sessionScopes:  make(map[string]bool),
	}
	p.AddRule(rules...)
	return p
}

// SetEnforceAll controls whether non-risky tools (Risk == false) must also pass
// full interactive/Approver checks when no RuleAllow matches. Explicit RuleDeny
// rules always apply to every tool regardless of EnforceAll.
func (p *Policy) SetEnforceAll(enforce bool) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.enforceAll = enforce
	p.mu.Unlock()
}

// EnforceAll reports whether full policy and Approver checks apply to all tools.
func (p *Policy) EnforceAll() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.enforceAll
}

// AddRule appends one or more rules to the policy.
func (p *Policy) AddRule(rules ...Rule) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, r := range rules {
		if r != nil {
			p.rules = append(p.rules, r)
		}
	}
}

// SessionScope computes the session approval scope key for req.
// Non-command tools scope to req.Tool. For run_command, shell interpreters
// scope to the exact argv, multi-subcommand CLIs scope to "binary subcommand",
// and other executables scope to the binary token.
func SessionScope(req Request) string {
	if req.Tool != "run_command" {
		return req.Tool
	}
	argv, ok := extractCommandArgs(req.Args)
	if !ok || len(argv) == 0 {
		return "run_command"
	}
	base := baseCommandName(argv[0])
	if isShellInterpreter(base) {
		b, _ := json.Marshal(argv)
		return "run_command:exact:" + string(b)
	}
	if isMultiSubcommandCLI(base) && len(argv) >= 2 && !strings.HasPrefix(argv[1], "-") {
		return "run_command:sub:" + argv[0] + " " + argv[1]
	}
	return "run_command:bin:" + argv[0]
}

func baseCommandName(cmd string) string {
	if idx := strings.LastIndexAny(cmd, `/\`); idx >= 0 {
		cmd = cmd[idx+1:]
	}
	return strings.ToLower(cmd)
}

func isShellInterpreter(base string) bool {
	switch strings.TrimSuffix(base, ".exe") {
	case "sh", "bash", "zsh", "dash", "ksh", "cmd", "powershell", "pwsh":
		return true
	default:
		return false
	}
}

func isMultiSubcommandCLI(base string) bool {
	switch strings.TrimSuffix(base, ".exe") {
	case "go", "git", "docker", "kubectl", "npm", "pnpm", "yarn", "bun", "cargo", "pip", "pip3", "uv", "gh", "make":
		return true
	default:
		return false
	}
}

// AllowToolForSession records tool as allowed for the remainder of the session.
// Explicit RuleDeny rules still take precedence over session allowlists.
func (p *Policy) AllowToolForSession(tool string) {
	if p == nil || tool == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sessionAllowed == nil {
		p.sessionAllowed = make(map[string]bool)
	}
	p.sessionAllowed[tool] = true
}

// AllowRequestForSession records req's session scope as allowed for the remainder of the session.
// For non-run_command tools (or run_command without argv), this records tool-level approval.
func (p *Policy) AllowRequestForSession(req Request) {
	if p == nil || req.Tool == "" {
		return
	}
	scope := SessionScope(req)
	if scope == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if scope == req.Tool {
		if p.sessionAllowed == nil {
			p.sessionAllowed = make(map[string]bool)
		}
		p.sessionAllowed[req.Tool] = true
		return
	}
	if p.sessionScopes == nil {
		p.sessionScopes = make(map[string]bool)
	}
	p.sessionScopes[scope] = true
}

// IsSessionAllowed reports whether tool is currently allowed at the blanket tool level for the session.
func (p *Policy) IsSessionAllowed(tool string) bool {
	if p == nil || tool == "" {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sessionAllowed[tool]
}

// IsRequestSessionAllowed reports whether req is allowed for the session either via
// a blanket tool-level approval or a matching scoped session approval.
func (p *Policy) IsRequestSessionAllowed(req Request) bool {
	if p == nil || req.Tool == "" {
		return false
	}
	scope := SessionScope(req)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sessionAllowed[req.Tool] {
		return true
	}
	return p.sessionScopes[scope]
}

// ResetSession clears all session-level tool and scoped approvals while keeping configured rules.
func (p *Policy) ResetSession() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sessionAllowed = make(map[string]bool)
	p.sessionScopes = make(map[string]bool)
}

// Evaluate runs configured rules in order and returns the first non-Ask effect,
// or RuleAsk if no rule decides.
func (p *Policy) Evaluate(req Request) RuleEffect {
	if p == nil {
		return RuleAsk
	}
	p.mu.Lock()
	rules := append([]Rule(nil), p.rules...)
	p.mu.Unlock()
	for _, rule := range rules {
		switch rule(req) {
		case RuleDeny:
			return RuleDeny
		case RuleAllow:
			return RuleAllow
		}
	}
	return RuleAsk
}

// Check evaluates the policy, session allowlist, approver, and legacy callback for req.
func (p *Policy) Check(ctx context.Context, approver Approver, legacy Approve, req Request) error {
	return CheckRequest(ctx, p, approver, legacy, req)
}

// CheckRequest enforces context cancellation, policy rules, session allowlists,
// structured Approver, or legacy Approve callback. Defaults to deny when nothing permits req.
func CheckRequest(ctx context.Context, p *Policy, approver Approver, legacy Approve, req Request) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if p != nil {
		switch p.Evaluate(req) {
		case RuleDeny:
			return errors.New("denied")
		case RuleAllow:
			return nil
		}
		if p.IsRequestSessionAllowed(req) {
			return nil
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	if approver != nil {
		decision, err := approver(ctx, req)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		switch decision {
		case AllowOnce:
			return nil
		case AllowSession:
			if p != nil && req.Tool != "" {
				p.AllowRequestForSession(req)
			}
			return nil
		default:
			return errors.New("denied")
		}
	}

	if legacy != nil {
		if !legacy(req.EffectiveDetail()) {
			return errors.New("denied")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return nil
	}

	return errors.New("denied")
}
