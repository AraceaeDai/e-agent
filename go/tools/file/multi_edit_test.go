package file_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/internal/wirefmt"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
	"github.com/AraceaeDai/e-agent/go/sdk/workspace"
	"github.com/AraceaeDai/e-agent/go/tools/file"
	"github.com/AraceaeDai/e-agent/go/workspace/local"
)

func TestMultiEditAtomic(t *testing.T) {
	root := local.Dir(t.TempDir())
	original := "one\r\nabcdef\r\ntwo\r\n"
	path := filepath.Join(string(root), "sample.txt")
	write := func(text string) {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(text string) {
		if got, err := root.Read("sample.txt"); err != nil || got != text {
			t.Fatalf("file %q, %v", got, err)
		}
	}
	write(original)
	r := tool.Registry{}
	file.Register(r, root)
	call := func(edits ...string) model.Call {
		replacements := []tool.Args{}
		for i := 0; i < len(edits); i += 2 {
			replacements = append(replacements, tool.Args{"old": edits[i], "new": edits[i+1]})
		}
		return model.Call{ID: "batch", Fn: model.Function{Name: "multi_edit", Arguments: wirefmt.Encode(tool.Args{
			"path": "sample.txt", "version": workspace.Version(original), "edits": replacements,
		})}}
	}
	ctx := context.Background()
	valid := call("two", "one", "one", "two")
	unexpected := func(string) bool { t.Fatal("unexpected approval"); return true }
	for _, c := range []model.Call{call(), call("", "x"), call("one", "1", "missing", "2"), call("abc", "1", "bcd", "2"), call("e", "X"), call("one", strings.Repeat("x", 17000))} {
		if msg := r.Exec(ctx, c, unexpected); !strings.HasPrefix(msg.Text, "error:") {
			t.Fatal(msg.Text)
		}
		check(original)
	}
	r.ExecWithPolicy(ctx, valid, policy.NewPolicy(policy.PlanModeRules()...), nil, unexpected)
	check(original)
	r.Exec(ctx, valid, func(string) bool { return false })
	check(original)
	cancelCtx, cancel := context.WithCancel(ctx)
	r.Exec(cancelCtx, valid, func(string) bool { cancel(); return true })
	check(original)
	r.Exec(ctx, valid, func(string) bool { write("changed"); return true })
	check("changed")
	write(original)
	count := 0
	msg := r.Exec(ctx, valid, func(detail string) bool {
		count++
		check(original)
		if !strings.Contains(detail, "-one") || !strings.Contains(detail, "+one") || !strings.Contains(detail, "two") {
			t.Fatal(detail)
		}
		return true
	})
	want := "two\r\nabcdef\r\none\r\n"
	if count != 1 || !strings.HasPrefix(msg.Text, "version "+workspace.Version(want)) {
		t.Fatal(count, msg.Text)
	}
	check(want)
}
