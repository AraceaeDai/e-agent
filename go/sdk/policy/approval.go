package policy

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

// Approve receives a description of a proposed operation.
type Approve = func(string) bool

// Check denies a risky operation when the caller provides no approval callback.
func Check(approve Approve, detail string) error {
	if approve == nil || !approve(detail) {
		return errors.New("denied")
	}
	return nil
}

// Request describes a risky tool invocation awaiting approval.
type Request struct {
	Tool    string
	Source  string
	Args    map[string]any
	Preview string
	Detail  string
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
// Implementations should respect ctx cancellation.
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

// Policy evaluates ordered approval rules and caches session-allowed tools.
// Policy is safe for concurrent use.
type Policy struct {
	mu             sync.Mutex
	rules          []Rule
	sessionAllowed map[string]bool
}

// NewPolicy constructs a Policy with optional ordered rules.
func NewPolicy(rules ...Rule) *Policy {
	p := &Policy{
		sessionAllowed: make(map[string]bool),
	}
	p.AddRule(rules...)
	return p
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

// IsSessionAllowed reports whether tool is currently allowed for the session.
func (p *Policy) IsSessionAllowed(tool string) bool {
	if p == nil || tool == "" {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sessionAllowed[tool]
}

// ResetSession clears all session-level tool approvals while keeping configured rules.
func (p *Policy) ResetSession() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sessionAllowed = make(map[string]bool)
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
		if p.IsSessionAllowed(req.Tool) {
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
				p.AllowToolForSession(req.Tool)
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
