// Package native adapts the local github.com/AraceaeDai/e-agent/go/sdk runtime to the platform
// backend.Backend contract.
package native

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/AraceaeDai/e-agent/go/platform/backend"
	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/event"
)

const (
	defaultName        = "e-agent-native"
	defaultVersion     = "0.2.0"
	defaultEventBuffer = 256
)

// ErrOutcomeUnknown may be returned (or wrapped) by a model, tool, or hook
// when an operation reached an indeterminate state whose outcome cannot be
// confirmed. The native adapter maps this error to backend.Unknown.
var ErrOutcomeUnknown = errors.New("native: execution outcome unknown")

// Factory creates an isolated *sdk.Agent for a single RunSpec.
type Factory func(spec backend.RunSpec) (*sdk.Agent, error)

// Config configures the native SDK adapter.
type Config struct {
	Name            string
	Version         string
	Factory         Factory
	SessionDir      string
	EnableSnapshots bool
	Approver        sdk.Approver
	ApprovalHandler func(detail string) bool
	EventBuffer     int
}

// Adapter implements backend.Backend on top of github.com/AraceaeDai/e-agent/go/sdk.
type Adapter struct {
	cfg Config
}

// New constructs a native SDK backend adapter.
func New(cfg Config) *Adapter {
	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name = defaultName
	}
	if strings.TrimSpace(cfg.Version) == "" {
		cfg.Version = defaultVersion
	}
	if cfg.EventBuffer <= 0 {
		cfg.EventBuffer = defaultEventBuffer
	}
	return &Adapter{cfg: cfg}
}

func (a *Adapter) Name() string    { return a.cfg.Name }
func (a *Adapter) Version() string { return a.cfg.Version }

// Capabilities declares the native SDK adapter's capabilities for its current
// configuration. Resume is enabled by either SessionDir or EnableSnapshots;
// Approval is enabled by either Approver or ApprovalHandler.
func (a *Adapter) Capabilities() backend.Capabilities {
	return backend.Capabilities{
		Streaming: true,
		Cancel:    true,
		Approval:  a.cfg.Approver != nil || a.cfg.ApprovalHandler != nil,
		Resume:    strings.TrimSpace(a.cfg.SessionDir) != "" || a.cfg.EnableSnapshots,
		Reconnect: false,
		FileDiff:  true,
	}
}

// Start validates spec against declared capabilities, constructs and configures
// an *sdk.Agent, and launches the run asynchronously.
func (a *Adapter) Start(ctx context.Context, spec backend.RunSpec) (backend.Handle, error) {
	caps := a.Capabilities()
	if err := backend.ValidateStart(caps, spec); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	agent, err := a.buildAgent(spec)
	if err != nil {
		return nil, err
	}
	if agent == nil {
		return nil, errors.New("native: agent factory returned nil agent")
	}

	if strings.TrimSpace(a.cfg.SessionDir) != "" {
		agent.Dir = a.cfg.SessionDir
	}
	if a.cfg.Approver != nil {
		agent.Approver = a.cfg.Approver
	}
	if a.cfg.ApprovalHandler != nil {
		agent.Approve = a.cfg.ApprovalHandler
	}
	if len(spec.Snapshot) > 0 {
		if _, err := agent.RestoreSnapshot(spec.Snapshot); err != nil {
			return nil, fmt.Errorf("native: restore snapshot: %w", err)
		}
	} else if strings.TrimSpace(spec.SessionRef) != "" {
		if _, err := agent.Resume(spec.SessionRef); err != nil {
			return nil, fmt.Errorf("native: resume session %q: %w", spec.SessionRef, err)
		}
	}

	secrets := append([]string(nil), spec.Secrets...)
	runCtx, cancelRun := context.WithCancel(context.Background())

	h := &handle{
		runID:     spec.RunID,
		agent:     agent,
		cancelRun: cancelRun,
		events:    make(chan backend.Event, a.cfg.EventBuffer),
		done:      make(chan struct{}),
	}

	prevOnEvent := agent.OnEvent
	var seqMu sync.Mutex
	seq := 0
	agent.OnEvent = func(raw sdk.Event) {
		if prevOnEvent != nil {
			prevOnEvent(raw)
		}
		redacted := event.Redact(raw, secrets...)
		seqMu.Lock()
		seq++
		evSeq := seq
		seqMu.Unlock()

		be := translateEvent(spec.RunID, evSeq, redacted, secrets)
		select {
		case h.events <- be:
		default:
			// Drop only if caller never drains a saturated buffer, preventing
			// Agent.Run from deadlocking on an unread channel.
		}
	}

	go func() {
		defer cancelRun()
		defer close(h.done)
		defer close(h.events)

		var sdkRes sdk.Result
		var runErr error
		if spec.ContinueYielded {
			sdkRes, runErr = agent.Continue(runCtx)
		} else {
			sdkRes, runErr = agent.Run(runCtx, spec.Input)
		}
		var snap []byte
		if a.cfg.EnableSnapshots || len(spec.Snapshot) > 0 {
			snap, _ = agent.Snapshot()
		}
		h.result = mapResult(spec.RunID, caps.Resume, sdkRes, runErr, snap, secrets)
	}()

	return h, nil
}

func (a *Adapter) buildAgent(spec backend.RunSpec) (*sdk.Agent, error) {
	if a.cfg.Factory != nil {
		return a.cfg.Factory(spec)
	}
	if strings.TrimSpace(spec.Workspace) != "" {
		return sdk.NewAt(spec.Workspace), nil
	}
	return sdk.New(), nil
}

type handle struct {
	runID     string
	agent     *sdk.Agent
	cancelRun context.CancelFunc
	events    chan backend.Event
	done      chan struct{}
	result    backend.Result
}

func (h *handle) Events() <-chan backend.Event { return h.events }

func (h *handle) Wait(ctx context.Context) (backend.Result, error) {
	select {
	case <-h.done:
		return h.result, nil
	case <-ctx.Done():
		return backend.Result{
			RunID:  h.runID,
			Status: backend.Unknown,
			Error:  "wait aborted before run termination could be confirmed: " + ctx.Err().Error(),
		}, ctx.Err()
	}
}

func (h *handle) Cancel(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	h.cancelRun()
	h.agent.Cancel()

	select {
	case <-h.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func translateEvent(runID string, seq int, e event.Event, secrets []string) backend.Event {
	version := e.Version
	if version == 0 {
		version = backend.SchemaVersion
	}
	ts := e.Timestamp
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	var nativeID string
	if e.RunID != "" && e.Sequence > 0 {
		nativeID = fmt.Sprintf("%s:%d", e.RunID, e.Sequence)
	}

	summary, detail := summarizeEvent(e)
	be := backend.Event{
		Version:      version,
		RunID:        runID,
		ParentCallID: e.ParentCallID,
		Sequence:     seq,
		Kind:         string(e.Kind),
		Timestamp:    ts,
		NativeID:     nativeID,
		Summary:      summary,
		Detail:       detail,
	}
	return backend.RedactEvent(be, secrets...)
}

func summarizeEvent(e event.Event) (summary, detail string) {
	switch e.Kind {
	case event.RunStarted:
		return "run started", ""
	case event.ModelDelta:
		if e.Delta.Text != "" {
			return e.Delta.Text, ""
		}
		if e.Delta.Reasoning != "" {
			return e.Delta.Reasoning, ""
		}
		if e.Delta.Tool != "" {
			return "tool delta " + e.Delta.Tool, e.Delta.Arguments
		}
		return "model delta", e.Delta.Arguments
	case event.ToolRequested:
		return "tool requested: " + e.Tool, e.CallID
	case event.ToolResult:
		return "tool result: " + e.Tool, e.Text
	case event.UsageReported:
		return fmt.Sprintf("usage: total=%d", e.Usage.TotalTokens), ""
	case event.InputAccepted:
		return "input accepted: " + e.InputKind, e.Text
	case event.BudgetEstimated:
		return fmt.Sprintf("budget estimate: %d/%d", e.Estimate, e.Window), ""
	case event.CompactRequested:
		return "compact requested", e.Text
	case event.Warning:
		return "warning", e.Text
	case event.RunYielded:
		return "run yielded", e.Text
	case event.RunFinished:
		if e.Error != "" {
			return "run finished: " + string(e.Status), e.Error
		}
		return "run finished: " + string(e.Status), e.Text
	default:
		return string(e.Kind), firstNonEmpty(e.Error, e.Text)
	}
}

func mapResult(runID string, persistSession bool, sdkRes sdk.Result, runErr error, snap []byte, secrets []string) backend.Result {
	res := backend.Result{
		RunID:    runID,
		Summary:  sdkRes.Text,
		Snapshot: snap,
	}
	if persistSession && sdkRes.SessionID != "" {
		res.SessionRef = sdkRes.SessionID
	}
	if sdkRes.LastExit != nil {
		code := *sdkRes.LastExit
		res.ExitCode = &code
	}

	switch {
	case errors.Is(runErr, ErrOutcomeUnknown):
		res.Status = backend.Unknown
		res.Error = runErr.Error()
	case sdkRes.Status == sdk.Yielded || errors.Is(runErr, sdk.ErrYield):
		res.Status = backend.Yielded
		if runErr != nil {
			res.Error = runErr.Error()
		}
	case sdkRes.Status == sdk.Completed && runErr == nil:
		res.Status = backend.Completed
	case sdkRes.Status == sdk.Cancelled:
		res.Status = backend.Cancelled
		if runErr != nil {
			res.Error = runErr.Error()
		}
	case sdkRes.Status == sdk.Failed || sdkRes.Status == sdk.LimitReached || runErr != nil:
		res.Status = backend.Failed
		if runErr != nil {
			res.Error = runErr.Error()
		} else {
			res.Error = string(sdkRes.Status)
		}
	default:
		res.Status = backend.Unknown
		res.Error = "unrecognized sdk run status"
	}

	return backend.RedactResult(res, secrets...)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
