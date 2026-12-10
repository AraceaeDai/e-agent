package native_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AraceaeDai/e-agent/go/platform/adapters/native"
	"github.com/AraceaeDai/e-agent/go/platform/backend"
	"github.com/AraceaeDai/e-agent/go/platform/backend/contracttest"
	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func newFixedAgent(ws string, m sdk.Model) *sdk.Agent {
	a := sdk.NewAt(ws)
	a.Model = m
	return a
}

func TestNativeAdapterContractSuite(t *testing.T) {
	const testSecret = "sk-native-secret-token-777"

	contracttest.Run(t, contracttest.Suite{
		Success: func(t *testing.T) contracttest.Scenario {
			ws := t.TempDir()
			sessionDir := t.TempDir()
			adapter := native.New(native.Config{
				SessionDir:      sessionDir,
				ApprovalHandler: func(string) bool { return true },
				Factory: func(spec backend.RunSpec) (*sdk.Agent, error) {
					a := newFixedAgent(spec.Workspace, nil)
					a.Stream = func(_ context.Context, _ model.Request, emit func(model.Delta)) (model.Message, error) {
						text := "completed with token " + testSecret
						emit(model.Delta{Text: text})
						return model.Message{Role: "assistant", Text: text}, nil
					}
					return a, nil
				},
			})
			return contracttest.Scenario{
				Backend: adapter,
				Spec: backend.RunSpec{
					RunID:           "native-run-ok",
					Input:           "summarize status",
					Workspace:       ws,
					RequireApproval: true,
					Secrets:         []string{testSecret},
				},
			}
		},
		Failure: func(t *testing.T) contracttest.Scenario {
			ws := t.TempDir()
			adapter := native.New(native.Config{
				Factory: func(spec backend.RunSpec) (*sdk.Agent, error) {
					return newFixedAgent(spec.Workspace, func(context.Context, model.Request) (model.Message, error) {
						return model.Message{}, errors.New("simulated model failure")
					}), nil
				},
			})
			return contracttest.Scenario{
				Backend: adapter,
				Spec: backend.RunSpec{
					RunID:     "native-run-fail",
					Input:     "trigger failure",
					Workspace: ws,
				},
			}
		},
		Unknown: func(t *testing.T) contracttest.Scenario {
			ws := t.TempDir()
			adapter := native.New(native.Config{
				Factory: func(spec backend.RunSpec) (*sdk.Agent, error) {
					return newFixedAgent(spec.Workspace, func(context.Context, model.Request) (model.Message, error) {
						return model.Message{}, fmt.Errorf("transport dropped after side effect: %w", native.ErrOutcomeUnknown)
					}), nil
				},
			})
			return contracttest.Scenario{
				Backend: adapter,
				Spec: backend.RunSpec{
					RunID:     "native-run-unknown",
					Input:     "trigger unknown outcome",
					Workspace: ws,
				},
			}
		},
		Cancel: func(t *testing.T) contracttest.Scenario {
			ws := t.TempDir()
			adapter := native.New(native.Config{
				Factory: func(spec backend.RunSpec) (*sdk.Agent, error) {
					return newFixedAgent(spec.Workspace, func(ctx context.Context, _ model.Request) (model.Message, error) {
						<-ctx.Done()
						return model.Message{}, ctx.Err()
					}), nil
				},
			})
			return contracttest.Scenario{
				Backend: adapter,
				Spec: backend.RunSpec{
					RunID:     "native-run-cancel",
					Input:     "wait for cancellation",
					Workspace: ws,
				},
			}
		},
		WithoutApproval: func(t *testing.T) backend.Backend {
			return native.New(native.Config{
				Factory: func(spec backend.RunSpec) (*sdk.Agent, error) {
					return newFixedAgent(spec.Workspace, func(context.Context, model.Request) (model.Message, error) {
						return model.Message{Role: "assistant", Text: "ok"}, nil
					}), nil
				},
			})
		},
		WithoutResume: func(t *testing.T) backend.Backend {
			return native.New(native.Config{
				Factory: func(spec backend.RunSpec) (*sdk.Agent, error) {
					return newFixedAgent(spec.Workspace, func(context.Context, model.Request) (model.Message, error) {
						return model.Message{Role: "assistant", Text: "ok"}, nil
					}), nil
				},
			})
		},
	})
}

func TestNativeAdapterCapabilitiesReflectConfiguration(t *testing.T) {
	minimal := native.New(native.Config{})
	caps := minimal.Capabilities()
	if !caps.Streaming || !caps.Cancel || !caps.FileDiff {
		t.Fatalf("expected Streaming, Cancel, FileDiff true: %+v", caps)
	}
	if caps.Approval || caps.Resume || caps.Reconnect {
		t.Fatalf("expected Approval, Resume, Reconnect false by default: %+v", caps)
	}

	configured := native.New(native.Config{
		SessionDir:      t.TempDir(),
		ApprovalHandler: func(string) bool { return false },
	})
	caps = configured.Capabilities()
	if !caps.Approval || !caps.Resume || caps.Reconnect {
		t.Fatalf("unexpected configured capabilities: %+v", caps)
	}
}

func TestNativeAdapterResumeAcrossRuns(t *testing.T) {
	ws := t.TempDir()
	sessionDir := t.TempDir()

	var sawHistory atomic.Bool
	adapter := native.New(native.Config{
		SessionDir: sessionDir,
		Factory: func(spec backend.RunSpec) (*sdk.Agent, error) {
			return newFixedAgent(spec.Workspace, func(_ context.Context, req model.Request) (model.Message, error) {
				for _, m := range req.Messages {
					if m.Role == "assistant" && m.Text == "first-turn-reply" {
						sawHistory.Store(true)
					}
				}
				last := req.Messages[len(req.Messages)-1].Text
				if last == "turn one" {
					return model.Message{Role: "assistant", Text: "first-turn-reply"}, nil
				}
				return model.Message{Role: "assistant", Text: "second-turn-reply"}, nil
			}), nil
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	h1, err := adapter.Start(ctx, backend.RunSpec{
		RunID:     "run-1",
		Input:     "turn one",
		Workspace: ws,
	})
	if err != nil {
		t.Fatalf("Start run-1: %v", err)
	}
	res1, err := h1.Wait(ctx)
	if err != nil || res1.Status != backend.Completed {
		t.Fatalf("run-1 result = %+v, err = %v", res1, err)
	}
	if res1.SessionRef == "" {
		t.Fatalf("expected non-empty SessionRef when SessionDir is configured")
	}

	h2, err := adapter.Start(ctx, backend.RunSpec{
		RunID:      "run-2",
		Input:      "turn two",
		Workspace:  ws,
		SessionRef: res1.SessionRef,
	})
	if err != nil {
		t.Fatalf("Start run-2 with SessionRef: %v", err)
	}
	res2, err := h2.Wait(ctx)
	if err != nil || res2.Status != backend.Completed {
		t.Fatalf("run-2 result = %+v, err = %v", res2, err)
	}
	if res2.SessionRef != res1.SessionRef {
		t.Errorf("run-2 SessionRef = %q, want %q", res2.SessionRef, res1.SessionRef)
	}
	if !sawHistory.Load() {
		t.Fatal("second run did not observe prior session history")
	}
}

func TestNativeAdapterStreamingEventsAndRedaction(t *testing.T) {
	ws := t.TempDir()
	secret := "Bearer-top-secret-xyz"

	adapter := native.New(native.Config{
		Factory: func(spec backend.RunSpec) (*sdk.Agent, error) {
			a := newFixedAgent(spec.Workspace, nil)
			a.Stream = func(_ context.Context, _ model.Request, emit func(model.Delta)) (model.Message, error) {
				emit(model.Delta{Text: "hello " + secret})
				emit(model.Delta{Text: " world"})
				return model.Message{Role: "assistant", Text: "hello " + secret + " world"}, nil
			}
			return a, nil
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	h, err := adapter.Start(ctx, backend.RunSpec{
		RunID:     "run-stream",
		Input:     "greet",
		Workspace: ws,
		Secrets:   []string{secret},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	var events []backend.Event
	for ev := range h.Events() {
		events = append(events, ev)
	}
	res, err := h.Wait(ctx)
	if err != nil || res.Status != backend.Completed {
		t.Fatalf("Wait: res=%+v err=%v", res, err)
	}

	if strings.Contains(res.Summary, secret) || !strings.Contains(res.Summary, backend.RedactedPlaceholder) {
		t.Fatalf("Result.Summary not properly redacted: %q", res.Summary)
	}
	var sawDelta bool
	for _, ev := range events {
		if ev.Kind == string(sdk.ModelDelta) {
			sawDelta = true
		}
		if strings.Contains(ev.Summary, secret) || strings.Contains(ev.Detail, secret) {
			t.Fatalf("event leaked secret: %+v", ev)
		}
		if ev.Version != backend.SchemaVersion {
			t.Fatalf("event Version = %d, want %d", ev.Version, backend.SchemaVersion)
		}
		if ev.Timestamp.IsZero() {
			t.Fatalf("event Timestamp is zero: %+v", ev)
		}
	}
	if !sawDelta {
		t.Fatalf("expected at least one model_delta event, got %+v", events)
	}
}
