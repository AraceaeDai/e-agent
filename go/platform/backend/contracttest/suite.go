// Package contracttest provides a reusable Stage 2 contract verification suite
// for any backend.Backend implementation (native SDK, external process, or
// remote service).
package contracttest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/AraceaeDai/e-agent/go/platform/backend"
)

// Scenario binds a configured backend instance with the RunSpec to execute.
type Scenario struct {
	Backend backend.Backend
	Spec    backend.RunSpec
}

// Suite defines the adapter-supplied scenarios exercised by Run.
type Suite struct {
	// Success executes a run expected to finish with Status == Completed and a
	// non-empty Summary. If Spec.Secrets is non-empty, Run also asserts that no
	// secret leaks into events or Result.
	Success func(t *testing.T) Scenario

	// Failure executes a run expected to finish with Status == Failed and a
	// non-empty Error.
	Failure func(t *testing.T) Scenario

	// Unknown executes a run whose outcome cannot be confirmed (Status == Unknown).
	Unknown func(t *testing.T) Scenario

	// Cancel executes a long-running task used to verify Handle.Cancel when
	// Capabilities().Cancel is true.
	Cancel func(t *testing.T) Scenario

	// WithoutApproval optionally supplies a backend with Approval == false so
	// rejection of RequireApproval can be tested even when Success's backend
	// supports approval.
	WithoutApproval func(t *testing.T) backend.Backend

	// WithoutResume optionally supplies a backend with Resume == false so
	// rejection of SessionRef can be tested even when Success's backend
	// supports resume.
	WithoutResume func(t *testing.T) backend.Backend
}

// Run executes the full Stage 2 AgentBackend contract suite against s.
func Run(t *testing.T, s Suite) {
	t.Helper()

	if s.Success == nil || s.Failure == nil || s.Unknown == nil {
		t.Fatal("contracttest.Suite requires Success, Failure, and Unknown factories")
	}

	t.Run("MetadataAndInvalidSpec", func(t *testing.T) {
		sc := s.Success(t)
		b := sc.Backend
		if strings.TrimSpace(b.Name()) == "" {
			t.Fatal("Backend.Name() must be non-empty")
		}
		if strings.TrimSpace(b.Version()) == "" {
			t.Fatal("Backend.Version() must be non-empty")
		}

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		badRunID := sc.Spec
		badRunID.RunID = ""
		if _, err := b.Start(ctx, badRunID); !errors.Is(err, backend.ErrInvalidSpec) {
			t.Fatalf("Start with empty RunID: err = %v, want ErrInvalidSpec", err)
		}

		badInput := sc.Spec
		badInput.Input = "   "
		if _, err := b.Start(ctx, badInput); !errors.Is(err, backend.ErrInvalidSpec) {
			t.Fatalf("Start with blank Input: err = %v, want ErrInvalidSpec", err)
		}
	})

	t.Run("SuccessExecution", func(t *testing.T) {
		sc := s.Success(t)
		caps := sc.Backend.Capabilities()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		h, err := sc.Backend.Start(ctx, sc.Spec)
		if err != nil {
			t.Fatalf("Start failed: %v", err)
		}

		eventsDone := make(chan []backend.Event, 1)
		go func() {
			var collected []backend.Event
			for ev := range h.Events() {
				collected = append(collected, ev)
			}
			eventsDone <- collected
		}()

		res, err := h.Wait(ctx)
		if err != nil {
			t.Fatalf("Wait returned error: %v (result=%+v)", err, res)
		}
		if res.RunID != sc.Spec.RunID {
			t.Errorf("Result.RunID = %q, want %q", res.RunID, sc.Spec.RunID)
		}
		if res.Status != backend.Completed {
			t.Fatalf("Result.Status = %q, want %q (error=%q)", res.Status, backend.Completed, res.Error)
		}
		if strings.TrimSpace(res.Summary) == "" {
			t.Errorf("Result.Summary is empty on Completed run")
		}
		if res.Error != "" {
			t.Errorf("Result.Error = %q, want empty on Completed run", res.Error)
		}

		var events []backend.Event
		select {
		case events = <-eventsDone:
		case <-time.After(5 * time.Second):
			t.Fatal("Events() channel did not close after Wait returned")
		}

		if caps.Streaming {
			if len(events) == 0 {
				t.Fatal("Capabilities().Streaming is true, but zero events were emitted")
			}
			verifyEvents(t, sc.Spec, events)
		} else if len(events) != 0 {
			t.Errorf("Capabilities().Streaming is false, but received %d events", len(events))
		}

		for _, sec := range sc.Spec.Secrets {
			if sec == "" {
				continue
			}
			if strings.Contains(res.Summary, sec) || strings.Contains(res.Error, sec) {
				t.Errorf("Result leaked secret %q: %+v", sec, res)
			}
		}
	})

	t.Run("ExecutionFailure", func(t *testing.T) {
		sc := s.Failure(t)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		h, err := sc.Backend.Start(ctx, sc.Spec)
		if err != nil {
			t.Fatalf("Start failed: %v", err)
		}

		res, err := h.Wait(ctx)
		if err != nil {
			t.Fatalf("Wait returned error: %v (result=%+v)", err, res)
		}
		if res.RunID != sc.Spec.RunID {
			t.Errorf("Result.RunID = %q, want %q", res.RunID, sc.Spec.RunID)
		}
		if res.Status != backend.Failed {
			t.Fatalf("Result.Status = %q, want %q (error=%q)", res.Status, backend.Failed, res.Error)
		}
		if strings.TrimSpace(res.Error) == "" {
			t.Errorf("Result.Error must explain failure")
		}
		drainClosedEvents(t, h.Events())
	})

	t.Run("UnknownOutcome", func(t *testing.T) {
		sc := s.Unknown(t)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		h, err := sc.Backend.Start(ctx, sc.Spec)
		if err != nil {
			t.Fatalf("Start failed: %v", err)
		}

		res, err := h.Wait(ctx)
		if err != nil && res.Status != backend.Unknown {
			t.Fatalf("Wait returned error without Unknown status: err=%v result=%+v", err, res)
		}
		if res.RunID != sc.Spec.RunID {
			t.Errorf("Result.RunID = %q, want %q", res.RunID, sc.Spec.RunID)
		}
		if res.Status != backend.Unknown {
			t.Fatalf("Result.Status = %q, want %q (error=%q)", res.Status, backend.Unknown, res.Error)
		}
		if strings.TrimSpace(res.Error) == "" {
			t.Errorf("Result.Error should describe why outcome is unknown")
		}
		drainClosedEvents(t, h.Events())
	})

	t.Run("MissingCapabilities", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		// Test missing Approval capability.
		var noApproval backend.Backend
		if s.WithoutApproval != nil {
			noApproval = s.WithoutApproval(t)
		} else if sc := s.Success(t); !sc.Backend.Capabilities().Approval {
			noApproval = sc.Backend
		}
		if noApproval != nil {
			if noApproval.Capabilities().Approval {
				t.Fatal("WithoutApproval backend must declare Approval == false")
			}
			_, err := noApproval.Start(ctx, backend.RunSpec{
				RunID:           "run-no-approval",
				Input:           "perform risky change",
				RequireApproval: true,
			})
			if !errors.Is(err, backend.ErrUnsupportedCapability) {
				t.Fatalf("Start with RequireApproval when Approval==false: err = %v, want ErrUnsupportedCapability", err)
			}
		}

		// Test missing Resume capability.
		var noResume backend.Backend
		if s.WithoutResume != nil {
			noResume = s.WithoutResume(t)
		} else if sc := s.Success(t); !sc.Backend.Capabilities().Resume {
			noResume = sc.Backend
		}
		if noResume != nil {
			if noResume.Capabilities().Resume {
				t.Fatal("WithoutResume backend must declare Resume == false")
			}
			_, err := noResume.Start(ctx, backend.RunSpec{
				RunID:      "run-no-resume",
				Input:      "continue previous turn",
				SessionRef: "existing-session-ref",
			})
			if !errors.Is(err, backend.ErrUnsupportedCapability) {
				t.Fatalf("Start with SessionRef when Resume==false: err = %v, want ErrUnsupportedCapability", err)
			}
		}
	})

	t.Run("Cancellation", func(t *testing.T) {
		if s.Cancel == nil {
			sc := s.Success(t)
			if sc.Backend.Capabilities().Cancel {
				t.Fatal("Capabilities().Cancel is true, but Suite.Cancel scenario is nil")
			}
			t.Skip("backend does not support cancellation")
		}
		sc := s.Cancel(t)
		if !sc.Backend.Capabilities().Cancel {
			t.Skip("backend declares Cancel == false")
		}

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		h, err := sc.Backend.Start(ctx, sc.Spec)
		if err != nil {
			t.Fatalf("Start failed: %v", err)
		}

		if err := h.Cancel(ctx); err != nil {
			t.Fatalf("Cancel returned error: %v", err)
		}

		res, err := h.Wait(ctx)
		if err != nil {
			t.Fatalf("Wait after Cancel returned error: %v (result=%+v)", err, res)
		}
		if res.RunID != sc.Spec.RunID {
			t.Errorf("Result.RunID = %q, want %q", res.RunID, sc.Spec.RunID)
		}
		if res.Status != backend.Cancelled {
			t.Fatalf("Result.Status = %q, want %q (error=%q)", res.Status, backend.Cancelled, res.Error)
		}
		drainClosedEvents(t, h.Events())
	})
}

func verifyEvents(t *testing.T, spec backend.RunSpec, events []backend.Event) {
	t.Helper()
	prevSeq := 0
	for i, ev := range events {
		if ev.Version < backend.SchemaVersion {
			t.Errorf("event[%d].Version = %d, want >= %d", i, ev.Version, backend.SchemaVersion)
		}
		if ev.RunID != spec.RunID {
			t.Errorf("event[%d].RunID = %q, want %q", i, ev.RunID, spec.RunID)
		}
		if ev.Sequence <= prevSeq {
			t.Errorf("event[%d].Sequence = %d, want > %d (monotonic)", i, ev.Sequence, prevSeq)
		}
		if i == 0 && ev.Sequence != 1 {
			t.Errorf("first event Sequence = %d, want 1", ev.Sequence)
		}
		prevSeq = ev.Sequence
		if strings.TrimSpace(ev.Kind) == "" {
			t.Errorf("event[%d].Kind is empty", i)
		}
		if ev.Timestamp.IsZero() {
			t.Errorf("event[%d].Timestamp is zero", i)
		}
		for _, sec := range spec.Secrets {
			if sec == "" {
				continue
			}
			if strings.Contains(ev.Summary, sec) || strings.Contains(ev.Detail, sec) || strings.Contains(ev.NativeID, sec) {
				t.Errorf("event[%d] leaked secret %q: %+v", i, sec, ev)
			}
		}
	}
}

func drainClosedEvents(t *testing.T, ch <-chan backend.Event) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		for range ch {
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Events() channel did not close after Wait returned")
	}
}
