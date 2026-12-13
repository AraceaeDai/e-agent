// Package backend defines the platform-owned AgentBackend execution contract.
//
// Platform workers depend only on this contract; engine adapters (native SDK,
// external processes, or remote services) translate native requests, events,
// and outcomes into these types. This package intentionally imports only the
// Go standard library and never imports github.com/AraceaeDai/e-agent/go/sdk.
package backend

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// SchemaVersion is the current platform backend Event contract version.
const SchemaVersion = 1

// RedactedPlaceholder replaces matched secrets in normalized events and results.
const RedactedPlaceholder = "[redacted]"

var (
	// ErrUnsupportedCapability indicates that a RunSpec requested an operation
	// (such as pre-execution approval or session resume) that the backend's
	// declared Capabilities do not support.
	ErrUnsupportedCapability = errors.New("backend: unsupported capability")

	// ErrInvalidSpec indicates that a RunSpec is missing required fields or
	// contains invalid parameters.
	ErrInvalidSpec = errors.New("backend: invalid run spec")
)

// Capabilities declares optional features supported by a backend for its
// current version and configuration. Unset fields default to false.
type Capabilities struct {
	Streaming bool
	Cancel    bool
	Approval  bool
	Resume    bool
	Reconnect bool
	FileDiff  bool
}

// RunSpec describes a single platform run handed to an AgentBackend.
type RunSpec struct {
	RunID           string
	Input           string
	Workspace       string
	SessionRef      string
	Snapshot        []byte
	ContinueYielded bool
	Config          map[string]string
	RequireApproval bool
	Secrets         []string
}

// Status is the outcome reported by an AgentBackend.
type Status string

const (
	Completed Status = "completed"
	Failed    Status = "failed"
	Cancelled Status = "cancelled"
	Unknown   Status = "unknown"
	Yielded   Status = "yielded"
)

// IsTerminal reports whether s is one of the defined terminal run statuses.
// Yielded is a suspended checkpoint state rather than a terminal outcome.
func (s Status) IsTerminal() bool {
	switch s {
	case Completed, Failed, Cancelled, Unknown:
		return true
	default:
		return false
	}
}

// Event is a normalized progress or lifecycle record emitted during a run.
// Sequence starts at 1 and increases monotonically per run.
type Event struct {
	Version      int
	RunID        string
	ParentCallID string
	Sequence     int
	Kind         string
	Timestamp    time.Time
	NativeID     string
	Summary      string
	Detail       string
}

// Result is the final or yielded outcome collected from a run handle.
type Result struct {
	RunID      string
	Status     Status
	Summary    string
	Error      string
	SessionRef string
	Snapshot   []byte
	ExitCode   *int
}

// Handle controls and observes a single started run.
type Handle interface {
	// Wait blocks until the run reaches a terminal Result or ctx is done.
	// Run-level failures, cancellations, and unknown outcomes are reported in
	// Result.Status and Result.Error with a nil error; a non-nil error indicates
	// that waiting itself was aborted before termination could be confirmed, in
	// which case Result.Status is Unknown.
	Wait(ctx context.Context) (Result, error)

	// Events returns a read-only channel of normalized run events. The channel
	// is closed when the run finishes. Backends with Capabilities().Streaming == false
	// return a closed channel.
	Events() <-chan Event

	// Cancel requests cancellation of the run and waits until termination is
	// confirmed or ctx is done. Backends with Capabilities().Cancel == false
	// return ErrUnsupportedCapability.
	Cancel(ctx context.Context) error
}

// Backend is the platform-owned execution contract implemented by engine adapters.
type Backend interface {
	Name() string
	Version() string
	Capabilities() Capabilities
	Start(ctx context.Context, spec RunSpec) (Handle, error)
}

// ValidateStart enforces baseline RunSpec validity and capability preconditions
// before starting a backend run.
func ValidateStart(caps Capabilities, spec RunSpec) error {
	if strings.TrimSpace(spec.RunID) == "" {
		return fmt.Errorf("%w: run_id is required", ErrInvalidSpec)
	}
	if !spec.ContinueYielded && strings.TrimSpace(spec.Input) == "" {
		return fmt.Errorf("%w: input is required", ErrInvalidSpec)
	}
	if spec.RequireApproval && !caps.Approval {
		return fmt.Errorf("%w: approval required but backend cannot intercept operations before execution", ErrUnsupportedCapability)
	}
	if (strings.TrimSpace(spec.SessionRef) != "" || len(spec.Snapshot) > 0 || spec.ContinueYielded) && !caps.Resume {
		return fmt.Errorf("%w: session resume requested but backend does not support resume", ErrUnsupportedCapability)
	}
	return nil
}

// RedactText replaces all non-empty secrets in s with "[redacted]".
func RedactText(s string, secrets ...string) string {
	r := newSecretReplacer(secrets)
	if r == nil {
		return s
	}
	return r.Replace(s)
}

// RedactEvent returns a copy of e with secrets replaced across text fields and
// Version normalized to SchemaVersion when zero.
func RedactEvent(e Event, secrets ...string) Event {
	if e.Version == 0 {
		e.Version = SchemaVersion
	}
	r := newSecretReplacer(secrets)
	if r == nil {
		return e
	}
	e.Summary = r.Replace(e.Summary)
	e.Detail = r.Replace(e.Detail)
	e.NativeID = r.Replace(e.NativeID)
	return e
}

// RedactResult returns a copy of res with secrets replaced across Summary and Error.
func RedactResult(res Result, secrets ...string) Result {
	r := newSecretReplacer(secrets)
	if r == nil {
		return res
	}
	res.Summary = r.Replace(res.Summary)
	res.Error = r.Replace(res.Error)
	return res
}

func newSecretReplacer(secrets []string) *strings.Replacer {
	unique := make([]string, 0, len(secrets))
	seen := make(map[string]struct{}, len(secrets))
	for _, s := range secrets {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		unique = append(unique, s)
	}
	if len(unique) == 0 {
		return nil
	}
	slices.SortFunc(unique, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	pairs := make([]string, 0, len(unique)*2)
	for _, s := range unique {
		pairs = append(pairs, s, RedactedPlaceholder)
	}
	return strings.NewReplacer(pairs...)
}
