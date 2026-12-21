package tui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/AraceaeDai/e-agent/go/internal/review"
	"github.com/AraceaeDai/e-agent/go/sdk"
)

func TestTrustedApprovalFallback(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv("AppData", cfg)
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("HOME", cfg)
	a := sdk.NewAt(t.TempDir())
	project, err := review.Load(a.Root)
	if err != nil {
		t.Fatal(err)
	}
	if err = project.Set(true); err != nil {
		t.Fatal(err)
	}
	step, reviews := 0, 0
	a.Stream = func(_ context.Context, q sdk.Request, emit func(sdk.Delta)) (sdk.Message, error) {
		if len(q.Tools) == 0 {
			reviews++
			emit(sdk.Delta{Text: "private review"})
			return sdk.Message{Role: "assistant", Text: "ASK"}, nil
		}
		step++
		if step == 1 {
			return sdk.Message{Role: "assistant", Calls: []sdk.Call{{ID: "id", Fn: sdk.Function{Name: "run_command", Arguments: `{"argv":["git","status"]}`}}}}, nil
		}
		return sdk.Message{Role: "assistant", Text: "done"}, nil
	}
	m := newModelWithOptions(a, nil, Options{Project: project, Plan: true})
	defer m.close()
	if !strings.Contains(m.View().Content, "AI 审批") {
		t.Fatal(m.View().Content)
	}
	if a.Policy.Evaluate(sdk.ApprovalRequest{Tool: "multi_edit"}) != sdk.RuleDeny {
		t.Fatal("plan allowed multi_edit")
	}
	cmd := m.start("check status")
	asked := false
	for m.busy {
		_, cmd = m.Update(cmd())
		if m.ask != nil {
			asked = true
			m.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
			if m.ask == nil || strings.Contains(m.View().Content, "本会话允许") {
				t.Fatal("session approval available")
			}
			m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
		}
	}
	if !asked || reviews != 1 || strings.Contains(m.View().Content, "private review") || a.LastExit != nil {
		t.Fatal(asked, reviews, m.View().Content)
	}
}
