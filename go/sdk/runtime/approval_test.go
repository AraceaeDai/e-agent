package runtime

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
)

func TestStructuredApproverReceivesRequestAndAllowSessionSkipsSecondPrompt(t *testing.T) {
	reg := tool.Registry{}
	var ranPaths []string
	err := reg.Add("edit_file", tool.Tool{
		Source: "/repo",
		Schema: tool.Schema("path:string"),
		Risk:   true,
		Preview: func(args tool.Args) (string, error) {
			return "preview:" + args["path"].(string), nil
		},
		Run: func(_ context.Context, args tool.Args) (string, error) {
			ranPaths = append(ranPaths, args["path"].(string))
			return "edited:" + args["path"].(string), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	step := 0
	a := New(t.TempDir(), func(_ context.Context, q model.Request) (model.Message, error) {
		step++
		switch step {
		case 1:
			return model.Message{Role: "assistant", Calls: []model.Call{
				{ID: "c1", Fn: model.Function{Name: "edit_file", Arguments: `{"path":"a.go"}`}},
			}}, nil
		case 2:
			return model.Message{Role: "assistant", Calls: []model.Call{
				{ID: "c2", Fn: model.Function{Name: "edit_file", Arguments: `{"path":"b.go"}`}},
			}}, nil
		default:
			return model.Message{Role: "assistant", Text: "done"}, nil
		}
	}, reg)
	a.Dir = t.TempDir()
	a.Policy = policy.NewPolicy()

	var requests []policy.Request
	a.Approver = func(_ context.Context, req policy.Request) (policy.Decision, error) {
		requests = append(requests, req)
		// Mutating req.Args must not affect tool execution.
		req.Args["path"] = "mutated.go"
		return policy.AllowSession, nil
	}

	res, err := a.Run(context.Background(), "edit both files")
	if err != nil || res.Text != "done" {
		t.Fatalf("Run failed: res=%+v err=%v", res, err)
	}
	if len(requests) != 1 {
		t.Fatalf("expected 1 approval prompt due to AllowSession, got %d", len(requests))
	}
	req := requests[0]
	if req.Tool != "edit_file" || req.Source != "/repo" || req.Preview != "preview:a.go" {
		t.Fatalf("unexpected structured request: %+v", req)
	}
	if !strings.Contains(req.Detail, "edit_file") || !strings.Contains(req.Detail, "preview:a.go") {
		t.Fatalf("unexpected request detail: %q", req.Detail)
	}
	if len(ranPaths) != 2 || ranPaths[0] != "a.go" || ranPaths[1] != "b.go" {
		t.Fatalf("unexpected executed paths: %v", ranPaths)
	}

	// NewSession clears session allowlist so the next session prompts again.
	if err := a.NewSession(); err != nil {
		t.Fatal(err)
	}
	if a.Policy.IsSessionAllowed("edit_file") {
		t.Fatal("expected NewSession to reset session allowlist")
	}
}

func TestStructuredApproverContextCancellationAbortsCleanly(t *testing.T) {
	reg := tool.Registry{}
	ran := false
	err := reg.Add("danger", tool.Tool{
		Source: "/repo",
		Schema: tool.Schema(""),
		Risk:   true,
		Run: func(context.Context, tool.Args) (string, error) {
			ran = true
			return "ran", nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	a := New(t.TempDir(), func(context.Context, model.Request) (model.Message, error) {
		return model.Message{Role: "assistant", Calls: []model.Call{
			{ID: "c1", Fn: model.Function{Name: "danger", Arguments: `{}`}},
		}}, nil
	}, reg)
	a.Policy = policy.NewPolicy()
	a.Approver = func(reqCtx context.Context, _ policy.Request) (policy.Decision, error) {
		cancel()
		<-reqCtx.Done()
		return policy.AllowSession, reqCtx.Err()
	}

	res, runErr := a.Run(ctx, "do risky work")
	if !errors.Is(runErr, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", runErr)
	}
	if res.Status != event.Cancelled {
		t.Fatalf("expected Cancelled status, got %v", res.Status)
	}
	if ran {
		t.Fatal("cancelled tool call must not run")
	}
	if a.Policy.IsSessionAllowed("danger") {
		t.Fatal("cancelled approval must not be cached for session")
	}
}

func TestPolicyReadOnlyRuleAndDenyOverrideInRuntime(t *testing.T) {
	reg := tool.Registry{}
	var ran []string
	err := reg.Add("run_command", tool.Tool{
		Source: "/repo",
		Schema: tool.Args{
			"type": "object",
			"properties": tool.Args{
				"argv": tool.Args{"type": "array", "items": tool.Args{"type": "string"}},
			},
			"required": []any{"argv"},
		},
		Risk: true,
		Run: func(_ context.Context, args tool.Args) (string, error) {
			var parts []string
			for _, v := range args["argv"].([]any) {
				parts = append(parts, v.(string))
			}
			cmd := strings.Join(parts, " ")
			ran = append(ran, cmd)
			return "ok:" + cmd, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	step := 0
	a := New(t.TempDir(), func(_ context.Context, q model.Request) (model.Message, error) {
		step++
		switch step {
		case 1:
			return model.Message{Role: "assistant", Calls: []model.Call{
				{ID: "c1", Fn: model.Function{Name: "run_command", Arguments: `{"argv":["git","status"]}`}},
			}}, nil
		case 2:
			return model.Message{Role: "assistant", Calls: []model.Call{
				{ID: "c2", Fn: model.Function{Name: "run_command", Arguments: `{"argv":["rm","-rf","x"]}`}},
			}}, nil
		default:
			return model.Message{Role: "assistant", Text: q.Messages[len(q.Messages)-1].Text}, nil
		}
	}, reg)
	a.Policy = policy.NewPolicy(policy.ReadOnlyCommandsRule())
	prompts := 0
	a.Approver = func(_ context.Context, req policy.Request) (policy.Decision, error) {
		prompts++
		return policy.Deny, nil
	}

	res, err := a.Run(context.Background(), "check and clean")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(ran) != 1 || ran[0] != "git status" {
		t.Fatalf("expected only read-only git status to run, got %v", ran)
	}
	if prompts != 1 {
		t.Fatalf("expected 1 prompt for mutating rm command, got %d", prompts)
	}
	if !strings.Contains(res.Text, "error: denied") {
		t.Fatalf("expected denied message for rm command, got %q", res.Text)
	}
}
