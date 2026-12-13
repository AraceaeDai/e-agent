package native

import (
	"context"
	"testing"
	"time"

	"github.com/AraceaeDai/e-agent/go/platform/backend"
	"github.com/AraceaeDai/e-agent/go/sdk"
)

func TestSnapshotYieldAndContinueAcrossAdapters(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	makeFactory := func(finalReply string) Factory {
		return func(spec backend.RunSpec) (*sdk.Agent, error) {
			a := sdk.NewStateless(nil, nil, nil)
			a.SystemPrompt = "Platform worker test"
			_ = a.Tools.Add("risky_action", sdk.Tool{
				Description: "Requires approval",
				Schema:      sdk.Schema(""),
				Risk:        true,
				Run:         func(context.Context, sdk.Args) (string, error) { return "executed_once", nil },
			})
			a.Model = func(_ context.Context, req sdk.Request) (sdk.Message, error) {
				for _, m := range req.Messages {
					if m.Role == "tool" && m.Text == "executed_once" {
						return sdk.Message{Role: "assistant", Text: finalReply}, nil
					}
				}
				return sdk.Message{
					Role:  "assistant",
					Calls: []sdk.Call{{ID: "call_1", Type: "function", Fn: sdk.Function{Name: "risky_action", Arguments: `{}`}}},
				}, nil
			}
			return a, nil
		}
	}

	// First worker yields after 30s approval timeout simulation and emits Snapshot bytes.
	adapter1 := New(Config{
		Factory:         makeFactory("unused"),
		EnableSnapshots: true,
		Approver: func(context.Context, sdk.ApprovalRequest) (sdk.ApprovalDecision, error) {
			return sdk.Deny, sdk.ErrApprovalYield
		},
	})
	h1, err := adapter1.Start(ctx, backend.RunSpec{
		RunID:           "run-yield-1",
		Input:           "perform risky task",
		RequireApproval: true,
	})
	if err != nil {
		t.Fatalf("adapter1.Start failed: %v", err)
	}
	res1, err := h1.Wait(ctx)
	if err != nil {
		t.Fatalf("h1.Wait failed: %v", err)
	}
	if res1.Status != backend.Yielded || len(res1.Snapshot) == 0 {
		t.Fatalf("expected Yielded status with non-empty Snapshot, got status=%q snapLen=%d", res1.Status, len(res1.Snapshot))
	}

	// Second worker restores Snapshot without local SessionDir and continues yielded batch.
	adapter2 := New(Config{
		Factory:         makeFactory("completed on worker 2"),
		EnableSnapshots: true,
		Approver: func(context.Context, sdk.ApprovalRequest) (sdk.ApprovalDecision, error) {
			return sdk.AllowOnce, nil
		},
	})
	h2, err := adapter2.Start(ctx, backend.RunSpec{
		RunID:           "run-yield-1",
		Snapshot:        res1.Snapshot,
		ContinueYielded: true,
		RequireApproval: true,
	})
	if err != nil {
		t.Fatalf("adapter2.Start failed: %v", err)
	}
	res2, err := h2.Wait(ctx)
	if err != nil {
		t.Fatalf("h2.Wait failed: %v", err)
	}
	if res2.Status != backend.Completed || res2.Summary != "completed on worker 2" {
		t.Fatalf("expected Completed on worker 2, got %+v", res2)
	}
}
