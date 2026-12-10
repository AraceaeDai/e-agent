// Package execproc implements a minimal one-shot external process adapter for
// the platform backend.Backend contract.
//
// It intentionally does not import github.com/AraceaeDai/e-agent/go/sdk; it depends only on
// github.com/AraceaeDai/e-agent/go/platform/backend and the Go standard library.
package execproc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AraceaeDai/e-agent/go/platform/backend"
)

const (
	defaultName           = "execproc"
	defaultVersion        = "0.1.0"
	defaultMaxOutputBytes = 1 << 20 // 1 MiB per stream
	defaultCancelGrace    = 2 * time.Second
)

// ErrCancelUnconfirmed is returned by Handle.Cancel when the child process did
// not terminate within CancelGrace and the outcome must be treated as Unknown.
var ErrCancelUnconfirmed = errors.New("execproc: process termination not confirmed within cancel grace period")

// Config configures a one-shot external process backend.
type Config struct {
	Name    string
	Version string

	// Command is the executable and fixed arguments used when BuildCmd is nil.
	Command []string

	// BuildCmd optionally constructs the *exec.Cmd for a RunSpec.
	BuildCmd func(backend.RunSpec) (*exec.Cmd, error)

	// MaxOutputBytes caps captured stdout and stderr independently.
	// Defaults to 1 MiB.
	MaxOutputBytes int

	// CancelGrace bounds how long the adapter waits for the child process to
	// exit after cancellation before marking the outcome Unknown.
	// Defaults to 2 seconds.
	CancelGrace time.Duration

	// Timeout optionally limits total process execution time.
	// When exceeded, the process is terminated and the outcome is marked Unknown.
	Timeout time.Duration

	// AmbiguousExitCodes lists non-zero exit codes that represent an
	// indeterminate outcome (mapped to backend.Unknown instead of backend.Failed).
	AmbiguousExitCodes []int
}

// Adapter implements backend.Backend by running an external executable per run.
type Adapter struct {
	cfg Config
}

// New constructs a minimal external process backend adapter.
func New(cfg Config) *Adapter {
	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name = defaultName
	}
	if strings.TrimSpace(cfg.Version) == "" {
		cfg.Version = defaultVersion
	}
	if cfg.MaxOutputBytes <= 0 {
		cfg.MaxOutputBytes = defaultMaxOutputBytes
	}
	if cfg.CancelGrace <= 0 {
		cfg.CancelGrace = defaultCancelGrace
	}
	if len(cfg.Command) > 0 {
		cfg.Command = append([]string(nil), cfg.Command...)
	}
	if len(cfg.AmbiguousExitCodes) > 0 {
		cfg.AmbiguousExitCodes = append([]int(nil), cfg.AmbiguousExitCodes...)
	}
	return &Adapter{cfg: cfg}
}

func (a *Adapter) Name() string    { return a.cfg.Name }
func (a *Adapter) Version() string { return a.cfg.Version }

// Capabilities declares minimal one-shot process capabilities: only Cancel is
// supported; Streaming, Approval, Resume, Reconnect, and FileDiff are false.
func (a *Adapter) Capabilities() backend.Capabilities {
	return backend.Capabilities{
		Streaming: false,
		Cancel:    true,
		Approval:  false,
		Resume:    false,
		Reconnect: false,
		FileDiff:  false,
	}
}

// Start validates spec, builds and starts the child process, and returns a
// Handle to wait for or cancel the run.
func (a *Adapter) Start(ctx context.Context, spec backend.RunSpec) (backend.Handle, error) {
	if err := backend.ValidateStart(a.Capabilities(), spec); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	runCtx, cancelRun := context.WithCancel(context.Background())
	cmd, err := a.buildCmd(runCtx, spec)
	if err != nil {
		cancelRun()
		return nil, err
	}
	if cmd == nil {
		cancelRun()
		return nil, errors.New("execproc: command builder returned nil cmd")
	}

	if cmd.Dir == "" && strings.TrimSpace(spec.Workspace) != "" {
		cmd.Dir = spec.Workspace
	}
	if cmd.Stdin == nil {
		cmd.Stdin = strings.NewReader(spec.Input)
	}
	if cmd.Env == nil {
		cmd.Env = os.Environ()
	}
	cmd.Env = append(cmd.Env,
		"EAGENT_RUN_ID="+spec.RunID,
		"EAGENT_WORKSPACE="+spec.Workspace,
	)

	stdout := newLimitedBuffer(a.cfg.MaxOutputBytes)
	stderr := newLimitedBuffer(a.cfg.MaxOutputBytes)
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		cancelRun()
		return nil, fmt.Errorf("execproc: start process: %w", err)
	}

	closedEvents := make(chan backend.Event)
	close(closedEvents)

	h := &handle{
		runID:          spec.RunID,
		cmd:            cmd,
		cancelRun:      cancelRun,
		stdout:         stdout,
		stderr:         stderr,
		secrets:        append([]string(nil), spec.Secrets...),
		cancelGrace:    a.cfg.CancelGrace,
		timeout:        a.cfg.Timeout,
		ambiguousCodes: a.cfg.AmbiguousExitCodes,
		events:         closedEvents,
		cancelCh:       make(chan struct{}),
		done:           make(chan struct{}),
	}

	go h.supervise()
	return h, nil
}

func (a *Adapter) buildCmd(runCtx context.Context, spec backend.RunSpec) (*exec.Cmd, error) {
	if a.cfg.BuildCmd != nil {
		return a.cfg.BuildCmd(spec)
	}
	if len(a.cfg.Command) == 0 || strings.TrimSpace(a.cfg.Command[0]) == "" {
		return nil, fmt.Errorf("%w: execproc requires Command or BuildCmd", backend.ErrInvalidSpec)
	}
	return exec.CommandContext(runCtx, a.cfg.Command[0], a.cfg.Command[1:]...), nil
}

type handle struct {
	runID          string
	cmd            *exec.Cmd
	cancelRun      context.CancelFunc
	stdout         *limitedBuffer
	stderr         *limitedBuffer
	secrets        []string
	cancelGrace    time.Duration
	timeout        time.Duration
	ambiguousCodes []int
	events         <-chan backend.Event

	cancelOnce sync.Once
	cancelCh   chan struct{}
	done       chan struct{}

	mu                sync.Mutex
	result            backend.Result
	cancelUnconfirmed bool
}

func (h *handle) Events() <-chan backend.Event { return h.events }

func (h *handle) Wait(ctx context.Context) (backend.Result, error) {
	select {
	case <-h.done:
		h.mu.Lock()
		res := h.result
		h.mu.Unlock()
		return res, nil
	case <-ctx.Done():
		return backend.Result{
			RunID:  h.runID,
			Status: backend.Unknown,
			Error:  "wait aborted before process termination could be confirmed: " + ctx.Err().Error(),
		}, ctx.Err()
	}
}

func (h *handle) Cancel(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	h.cancelOnce.Do(func() {
		close(h.cancelCh)
	})
	select {
	case <-h.done:
		h.mu.Lock()
		unconfirmed := h.cancelUnconfirmed
		h.mu.Unlock()
		if unconfirmed {
			return ErrCancelUnconfirmed
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *handle) supervise() {
	defer h.cancelRun()
	defer close(h.done)

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- h.cmd.Wait()
	}()

	var timeoutCh <-chan time.Time
	var timer *time.Timer
	if h.timeout > 0 {
		timer = time.NewTimer(h.timeout)
		defer timer.Stop()
		timeoutCh = timer.C
	}

	select {
	case waitErr := <-waitCh:
		h.setResult(h.buildNaturalResult(waitErr), false)
		return

	case <-h.cancelCh:
		h.requestTermination()
		grace := time.NewTimer(h.cancelGrace)
		defer grace.Stop()

		select {
		case waitErr := <-waitCh:
			if errors.Is(waitErr, exec.ErrWaitDelay) {
				h.setResult(backend.RedactResult(backend.Result{
					RunID:   h.runID,
					Status:  backend.Unknown,
					Summary: strings.TrimSpace(h.stdout.String()),
					Error:   waitErr.Error(),
				}, h.secrets...), true)
				return
			}
			h.setResult(backend.RedactResult(backend.Result{
				RunID:   h.runID,
				Status:  backend.Cancelled,
				Summary: strings.TrimSpace(h.stdout.String()),
				Error:   "cancelled",
			}, h.secrets...), false)
		case <-grace.C:
			h.forceKill()
			h.setResult(backend.RedactResult(backend.Result{
				RunID:   h.runID,
				Status:  backend.Unknown,
				Summary: strings.TrimSpace(h.stdout.String()),
				Error:   ErrCancelUnconfirmed.Error(),
			}, h.secrets...), true)
		}
		return

	case <-timeoutCh:
		h.requestTermination()
		grace := time.NewTimer(h.cancelGrace)
		defer grace.Stop()

		select {
		case <-waitCh:
		case <-grace.C:
			h.forceKill()
		}
		h.setResult(backend.RedactResult(backend.Result{
			RunID:   h.runID,
			Status:  backend.Unknown,
			Summary: strings.TrimSpace(h.stdout.String()),
			Error:   "process timed out before completion; outcome unknown",
		}, h.secrets...), true)
	}
}

func (h *handle) requestTermination() {
	if h.cmd.Cancel != nil {
		_ = h.cmd.Cancel()
		return
	}
	h.cancelRun()
	h.forceKill()
}

func (h *handle) forceKill() {
	if h.cmd.Process != nil {
		_ = h.cmd.Process.Kill()
	}
}

func (h *handle) setResult(res backend.Result, cancelUnconfirmed bool) {
	h.mu.Lock()
	h.result = res
	h.cancelUnconfirmed = cancelUnconfirmed
	h.mu.Unlock()
}

func (h *handle) buildNaturalResult(waitErr error) backend.Result {
	out := strings.TrimSpace(h.stdout.String())
	errOut := strings.TrimSpace(h.stderr.String())

	if waitErr == nil {
		code := 0
		return backend.RedactResult(backend.Result{
			RunID:    h.runID,
			Status:   backend.Completed,
			Summary:  out,
			ExitCode: &code,
		}, h.secrets...)
	}

	if errors.Is(waitErr, exec.ErrWaitDelay) {
		return backend.RedactResult(backend.Result{
			RunID:   h.runID,
			Status:  backend.Unknown,
			Summary: out,
			Error:   waitErr.Error(),
		}, h.secrets...)
	}

	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		code := exitErr.ExitCode()
		if slices.Contains(h.ambiguousCodes, code) {
			msg := errOut
			if msg == "" {
				msg = fmt.Sprintf("process exited with ambiguous status code %d", code)
			}
			return backend.RedactResult(backend.Result{
				RunID:    h.runID,
				Status:   backend.Unknown,
				Summary:  out,
				Error:    msg,
				ExitCode: &code,
			}, h.secrets...)
		}
		msg := errOut
		if msg == "" {
			msg = waitErr.Error()
		}
		return backend.RedactResult(backend.Result{
			RunID:    h.runID,
			Status:   backend.Failed,
			Summary:  out,
			Error:    msg,
			ExitCode: &code,
		}, h.secrets...)
	}

	return backend.RedactResult(backend.Result{
		RunID:   h.runID,
		Status:  backend.Unknown,
		Summary: out,
		Error:   waitErr.Error(),
	}, h.secrets...)
}

// limitedBuffer captures at most max bytes safely across goroutines.
type limitedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	max       int
	truncated bool
}

func newLimitedBuffer(max int) *limitedBuffer {
	return &limitedBuffer{max: max}
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	remain := b.max - b.buf.Len()
	if remain > 0 {
		if len(p) <= remain {
			_, _ = b.buf.Write(p)
		} else {
			_, _ = b.buf.Write(p[:remain])
			b.truncated = true
		}
	} else if len(p) > 0 {
		b.truncated = true
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.truncated {
		return b.buf.String() + "\n[output truncated]"
	}
	return b.buf.String()
}
