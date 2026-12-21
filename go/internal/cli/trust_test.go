package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/internal/fileio"
	"github.com/AraceaeDai/e-agent/go/internal/review"
	"github.com/AraceaeDai/e-agent/go/internal/wirefmt"
	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
)

func TestProjectTrustLifecycle(t *testing.T) {
	setTestConfigDir(t)
	root := t.TempDir()
	run := func(dir, input string) string {
		var out bytes.Buffer
		if code := RunArgs([]string{"--dir", dir, "--plain"}, strings.NewReader(input+"\n/exit\n"), &out); code != 0 {
			t.Fatal(out.String())
		}
		return out.String()
	}
	if got := run(root, "/trust\n/trust on"); !strings.Contains(got, "未信任") || !strings.Contains(got, "AI 逐次审批已开启") {
		t.Fatal(got)
	}
	if got := run(root, "/trust"); !strings.Contains(got, "已信任") {
		t.Fatal(got)
	}
	if err := os.WriteFile(filepath.Join(root, ".mcp.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := run(root, "/trust"); !strings.Contains(got, "已跳过 .mcp.json") {
		t.Fatal(got)
	}
	child := filepath.Join(root, "child")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	if got := run(child, "/trust"); !strings.Contains(got, "未信任") {
		t.Fatal(got)
	}
	run(root, "/trust off")
	if got := run(root, "/trust"); !strings.Contains(got, "未信任") {
		t.Fatal(got)
	}
}

func TestTrustedConsoleReviewsEachEdit(t *testing.T) {
	setTestConfigDir(t)
	root := t.TempDir()
	project, err := review.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "note.md"), []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	a := sdk.NewAt(root)
	step, reviews := 0, 0
	a.Model = func(_ context.Context, q sdk.Request) (sdk.Message, error) {
		if len(q.Tools) == 0 {
			reviews++
			if len(q.Messages) != 2 || !strings.Contains(q.Messages[1].Text, "update note") || !strings.Contains(q.Messages[1].Text, "note.md") {
				t.Error(q)
			}
			if reviews == 1 {
				return sdk.Message{Role: "assistant", Text: "ALLOW_ONCE", Usage: &sdk.Usage{TotalTokens: 17}}, nil
			}
			return sdk.Message{Role: "assistant", Text: "ASK"}, nil
		}
		step++
		if step > 2 {
			return sdk.Message{Role: "assistant", Text: "done"}, nil
		}
		old, next := "before", "middle"
		if step == 2 {
			old, next = "middle", "after"
		}
		args := wirefmt.Encode(sdk.Args{"path": "note.md", "version": fileio.Hash(old), "old": old, "new": next})
		return sdk.Message{Role: "assistant", Calls: []sdk.Call{{ID: old, Fn: sdk.Function{Name: "edit_file", Arguments: args}}}}, nil
	}
	var out bytes.Buffer
	consoleWithConfig(a, strings.NewReader("/trust on\nupdate note\nn\n/exit\n"), &out, false, &runtimeConfig{project: project})
	got, _ := fileio.Read(root, "note.md")
	if got != "middle" || reviews != 2 || strings.Count(out.String(), "Approve? [y/N]") != 1 || !strings.Contains(out.String(), "total 17") {
		t.Fatal(got, reviews, out.String())
	}
	for _, m := range a.History {
		if m.Text == "ALLOW_ONCE" {
			t.Fatal("review leaked into history")
		}
	}
}

func TestReviewFallbackAndCancellation(t *testing.T) {
	for _, tc := range []string{"manual", "error", "invalid", "unexpected call", "cancel", "policy", "tainted", "high risk", "headless"} {
		t.Run(tc, func(t *testing.T) {
			a := sdk.NewAt(t.TempDir())
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc != "manual" {
				ctx = review.Enable(ctx)
			}
			a.Policy = policy.NewPolicy()
			if tc == "policy" {
				a.Policy.AddRule(policy.DenyToolRule("run_command"))
			}
			a.Tainted = tc == "tainted"
			asked, reviewed, ran := 0, 0, 0
			cmd := a.Tools["run_command"]
			cmd.Run = func(context.Context, sdk.Args) (string, error) { ran++; return "unexpected", nil }
			a.Tools["run_command"] = cmd
			if tc != "headless" {
				a.Approver = func(context.Context, sdk.ApprovalRequest) (sdk.ApprovalDecision, error) {
					asked++
					return sdk.Deny, nil
				}
			}
			step := 0
			a.Model = func(_ context.Context, q sdk.Request) (sdk.Message, error) {
				if len(q.Tools) == 0 {
					reviewed++
					m := sdk.Message{Role: "assistant", Text: "ALLOW_ONCE"}
					switch tc {
					case "cancel":
						cancel()
					case "error":
						return m, errors.New("offline")
					case "unexpected call":
						m.Calls = []sdk.Call{{ID: "extra"}}
					case "invalid", "headless":
						m.Text += " maybe"
					}
					return m, nil
				}
				step++
				if step > 1 {
					return sdk.Message{Role: "assistant", Text: "done"}, nil
				}
				argv := []string{"git", "status"}
				if tc == "high risk" {
					argv = []string{"git", "push"}
				}
				return sdk.Message{Role: "assistant", Calls: []sdk.Call{{ID: "cmd", Fn: sdk.Function{Name: "run_command", Arguments: wirefmt.Encode(sdk.Args{"argv": argv})}}}}, nil
			}
			_, err := a.Run(ctx, "check status")
			if tc == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if tc != "cancel" && err != nil {
				t.Fatal(err)
			}
			wantAsk, wantReview := 1, 1
			switch tc {
			case "cancel", "headless":
				wantAsk = 0
			case "manual", "high risk", "tainted":
				wantReview = 0
			case "policy":
				wantAsk, wantReview = 0, 0
			}
			if asked != wantAsk || reviewed != wantReview || ran != 0 {
				t.Fatalf("asked=%d reviewed=%d ran=%d", asked, reviewed, ran)
			}
		})
	}
}
