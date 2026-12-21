package review

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk/policy"
)

func TestReviewEligibility(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{"note.md", "AGENTS.md", ".env", "secret.txt", "run.sh"} {
		if err := os.WriteFile(filepath.Join(root, path), []byte("text"), 0600); err != nil {
			t.Fatal(err)
		}
		req := policy.Request{Tool: "edit_file", Source: root, Risk: true, Args: map[string]any{"path": path}}
		if _, ok := Request(root, "update note", req); ok != (path == "note.md") {
			t.Errorf("unexpected eligibility %s", path)
		}
	}
	for _, a := range [][]any{{"git", "status"}, {"git", "push"}, {"sh", "-c", "git status"}, {"git", "status", "--extra"}, {"go", "test", "./..."}, {"git status"}} {
		req := policy.Request{Tool: "run_command", Source: root, Risk: true, Args: map[string]any{"argv": a}}
		want := len(a) == 2 && a[0] == "git" && a[1] == "status"
		if _, ok := Request(root, "inspect status", req); ok != want {
			t.Errorf("unexpected eligibility %v", a)
		}
	}
	p := &Project{trusted: true}
	plan := p.Policy(policy.PlanModeRules()...)
	req := policy.Request{Tool: "run_command", Args: map[string]any{"argv": []any{"go", "test", "./..."}}}
	if plan.Evaluate(req) != policy.RuleAsk || plan.Evaluate(policy.Request{Tool: "multi_edit"}) != policy.RuleDeny {
		t.Fatal("plan policy bypassed")
	}
	p.trusted = false
	if plan.Evaluate(req) != policy.RuleAllow {
		t.Fatal("manual plan mode was not restored")
	}
}
