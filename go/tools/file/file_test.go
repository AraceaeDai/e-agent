package file_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/internal/wirefmt"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
	"github.com/AraceaeDai/e-agent/go/sdk/workspace"
	"github.com/AraceaeDai/e-agent/go/tools/file"
	"github.com/AraceaeDai/e-agent/go/workspace/local"
)

func makeCall(id, name string, args tool.Args) model.Call {
	return model.Call{ID: id, Type: "function", Fn: model.Function{Name: name, Arguments: wirefmt.Encode(args)}}
}

type minimalWorkspace struct {
	searchQuery string
}

func (m *minimalWorkspace) Source() string { return "minimal" }
func (m *minimalWorkspace) Search(_ context.Context, q string) (string, error) {
	m.searchQuery = q
	return "minimal.go:1:" + q + "\n", nil
}
func (*minimalWorkspace) Read(string) (string, error) { return "a\nb\n", nil }
func (*minimalWorkspace) Edit(string, string, string, string, bool) (string, error) {
	return "diff", nil
}
func (*minimalWorkspace) Run(context.Context, []string) (string, error) { return `{"exit":0}`, nil }

func TestRegisterMinimalWorkspaceBackwardCompatibility(t *testing.T) {
	ws := &minimalWorkspace{}
	reg := tool.Registry{}
	file.Register(reg, ws)

	for _, name := range []string{"search", "read_file", "edit_file"} {
		if _, ok := reg[name]; !ok {
			t.Fatalf("expected %q to be registered", name)
		}
	}
	for _, name := range []string{"write_file", "list_files"} {
		if _, ok := reg[name]; ok {
			t.Fatalf("did not expect %q to be registered for minimal workspace", name)
		}
	}

	ctx := context.Background()
	res := reg.Exec(ctx, makeCall("s1", "search", tool.Args{"query": "hello"}), nil)
	if !strings.Contains(res.Text, "minimal.go:1:hello") || ws.searchQuery != "hello" {
		t.Fatalf("unexpected fallback search result: %+v", res)
	}

	res = reg.Exec(ctx, makeCall("s2", "search", tool.Args{"query": "hello", "regex": true}), nil)
	if !strings.HasPrefix(res.Text, "error:") {
		t.Fatalf("expected error when using regex on minimal workspace, got %q", res.Text)
	}
}

func TestFileToolsWithLocalWorkspace(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pkg", "calc.go"), []byte("package pkg\n\nfunc Add(a, b int) int {\n\treturn a - b\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("# Demo\nhello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := tool.Registry{}
	file.Register(reg, local.Dir(root))
	ctx := context.Background()

	// All 5 tools should be registered for local.Dir.
	for _, name := range []string{"search", "read_file", "edit_file", "write_file", "list_files"} {
		if _, ok := reg[name]; !ok {
			t.Fatalf("expected tool %q to be registered", name)
		}
	}

	// search with regex and path filter.
	sr := reg.Exec(ctx, makeCall("1", "search", tool.Args{"query": `func\s+Add`, "path": "*.go", "regex": true}), nil)
	if !strings.Contains(sr.Text, "pkg/calc.go:3:func Add") {
		t.Fatalf("unexpected search result: %q", sr.Text)
	}

	// read_file with line range and invalid range.
	rr := reg.Exec(ctx, makeCall("2", "read_file", tool.Args{"path": "pkg/calc.go", "start_line": 3, "end_line": 4}), nil)
	if !strings.HasPrefix(rr.Text, "version ") || !strings.Contains(rr.Text, "3 func Add") || !strings.Contains(rr.Text, "4 \treturn a - b") || strings.Contains(rr.Text, "1 package pkg") {
		t.Fatalf("unexpected ranged read_file result:\n%s", rr.Text)
	}
	badRange := reg.Exec(ctx, makeCall("3", "read_file", tool.Args{"path": "pkg/calc.go", "start_line": 5, "end_line": 2}), nil)
	if !strings.Contains(badRange.Text, "invalid range") {
		t.Fatalf("expected invalid range error, got %q", badRange.Text)
	}

	// Extract version for edit_file.
	ver := strings.Fields(rr.Text)[1]

	// edit_file: denied approval must not modify file; preview includes unified diff.
	var sawPreview string
	denied := reg.Exec(ctx, makeCall("4", "edit_file", tool.Args{
		"path":    "pkg/calc.go",
		"version": ver,
		"old":     "a - b",
		"new":     "a + b",
	}), func(detail string) bool {
		sawPreview = detail
		return false
	})
	if denied.Text != "error: denied" {
		t.Fatalf("expected denied error, got %q", denied.Text)
	}
	if strings.HasPrefix(sawPreview, "version ") || !strings.Contains(sawPreview, "--- a/pkg/calc.go") || !strings.Contains(sawPreview, "+	return a + b") {
		t.Fatalf("expected pure unified diff in approval preview, got:\n%s", sawPreview)
	}
	b, _ := os.ReadFile(filepath.Join(root, "pkg", "calc.go"))
	if strings.Contains(string(b), "a + b") {
		t.Fatal("denied edit_file modified file")
	}

	// edit_file: approved applies change and returns new version header + diff.
	var approvedEditPreview string
	edited := reg.Exec(ctx, makeCall("5", "edit_file", tool.Args{
		"path":    "pkg/calc.go",
		"version": ver,
		"old":     "a - b",
		"new":     "a + b",
	}), func(detail string) bool {
		approvedEditPreview = detail
		return true
	})
	b, _ = os.ReadFile(filepath.Join(root, "pkg", "calc.go"))
	if !strings.Contains(string(b), "a + b") {
		t.Fatalf("file was not updated: %q", string(b))
	}
	wantEditVer := workspace.Version(string(b))
	if !strings.HasPrefix(edited.Text, "version "+wantEditVer+"\n") || !strings.Contains(edited.Text, "+	return a + b") {
		t.Fatalf("expected version %s header on edit_file output, got:\n%s", wantEditVer, edited.Text)
	}
	// Preview passed inside Detail ("<source> edit_file <preview>") must not start with "version ".
	if strings.Contains(approvedEditPreview, "edit_file version ") {
		t.Fatalf("expected pure diff preview in approval detail, got:\n%s", approvedEditPreview)
	}

	// Chained edit_file using version returned from previous edit_file without intermediate read_file.
	chained := reg.Exec(ctx, makeCall("5b", "edit_file", tool.Args{
		"path":    "pkg/calc.go",
		"version": wantEditVer,
		"old":     "func Add(",
		"new":     "func Sum(",
	}), func(string) bool { return true })
	if strings.HasPrefix(chained.Text, "error:") || !strings.HasPrefix(chained.Text, "version ") {
		t.Fatalf("chained edit_file failed:\n%s", chained.Text)
	}

	// write_file: denied approval must not create file or directories; preview is pure diff.
	var writePreview string
	wDenied := reg.Exec(ctx, makeCall("6", "write_file", tool.Args{
		"path":    "newdir/hello.txt",
		"content": "hello\nworld\n",
	}), func(detail string) bool {
		writePreview = detail
		return false
	})
	if wDenied.Text != "error: denied" {
		t.Fatalf("expected denied error, got %q", wDenied.Text)
	}
	if strings.Contains(writePreview, "write_file version ") || !strings.Contains(writePreview, "--- /dev/null") || !strings.Contains(writePreview, "+++ b/newdir/hello.txt") {
		t.Fatalf("expected pure new-file unified diff preview, got:\n%s", writePreview)
	}
	if _, err := os.Stat(filepath.Join(root, "newdir")); !os.IsNotExist(err) {
		t.Fatal("denied write_file created parent directory")
	}

	// write_file: approved creates file and returns new version header + diff.
	const writtenContent = "hello\nworld\n"
	wOK := reg.Exec(ctx, makeCall("7", "write_file", tool.Args{
		"path":    "newdir/hello.txt",
		"content": writtenContent,
	}), func(string) bool { return true })
	wantWriteVer := workspace.Version(writtenContent)
	if !strings.HasPrefix(wOK.Text, "version "+wantWriteVer+"\n") || !strings.Contains(wOK.Text, "+hello") {
		t.Fatalf("expected version %s header in write_file output, got:\n%s", wantWriteVer, wOK.Text)
	}
	got, err := os.ReadFile(filepath.Join(root, "newdir", "hello.txt"))
	if err != nil || string(got) != writtenContent {
		t.Fatalf("unexpected written file: %q, %v", string(got), err)
	}

	// Immediate edit_file using version returned by write_file succeeds.
	editAfterWrite := reg.Exec(ctx, makeCall("7b", "edit_file", tool.Args{
		"path":    "newdir/hello.txt",
		"version": wantWriteVer,
		"old":     "world",
		"new":     "e-agent",
	}), func(string) bool { return true })
	if strings.HasPrefix(editAfterWrite.Text, "error:") || !strings.HasPrefix(editAfterWrite.Text, "version ") {
		t.Fatalf("edit_file after write_file failed:\n%s", editAfterWrite.Text)
	}

	// list_files: default, filtered, max_depth, and invalid max_depth.
	lr := reg.Exec(ctx, makeCall("8", "list_files", tool.Args{"pattern": "*.go"}), nil)
	if strings.TrimSpace(lr.Text) != "pkg/calc.go" {
		t.Fatalf("unexpected list_files pattern output: %q", lr.Text)
	}
	lrDepth := reg.Exec(ctx, makeCall("9", "list_files", tool.Args{"max_depth": 1}), nil)
	if !strings.Contains(lrDepth.Text, "README.md") || !strings.Contains(lrDepth.Text, "pkg/") || strings.Contains(lrDepth.Text, "pkg/calc.go") {
		t.Fatalf("unexpected list_files max_depth=1 output:\n%s", lrDepth.Text)
	}
	lrBad := reg.Exec(ctx, makeCall("10", "list_files", tool.Args{"max_depth": -1}), nil)
	if !strings.HasPrefix(lrBad.Text, "error:") {
		t.Fatalf("expected error for negative max_depth, got %q", lrBad.Text)
	}
}

var _ workspace.Workspace = (*minimalWorkspace)(nil)
