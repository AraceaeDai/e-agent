package local

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/AraceaeDai/e-agent/go/sdk/workspace"
)

func mustWriteFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSearchIgnoredDirsGitignoreAndFilters(t *testing.T) {
	root := t.TempDir()
	mustWriteFile(t, root, ".gitignore", strings.Join([]string{
		"# comment line",
		"",
		"*.log",
		"!important.log",
		"generated/",
		"/rootonly.txt",
		"sub/*.tmp",
	}, "\n"))

	mustWriteFile(t, root, "main.go", "package main\n// needle_alpha\nfunc main() {}\n")
	mustWriteFile(t, root, "pkg/util.go", "package pkg\n// needle_beta 123\n")
	mustWriteFile(t, root, "pkg/readme.md", "docs needle_gamma\n")
	mustWriteFile(t, root, "debug.log", "needle_ignored_log\n")
	mustWriteFile(t, root, "important.log", "needle_kept_log\n")
	mustWriteFile(t, root, "generated/code.go", "needle_generated\n")
	mustWriteFile(t, root, "rootonly.txt", "needle_rootonly\n")
	mustWriteFile(t, root, "sub/rootonly.txt", "needle_sub_rootonly\n")
	mustWriteFile(t, root, "sub/a.tmp", "needle_sub_tmp\n")
	mustWriteFile(t, root, "other/sub/a.tmp", "needle_other_tmp\n")
	mustWriteFile(t, root, ".env", "SECRET=needle_env\n")
	mustWriteFile(t, root, ".env.local", "SECRET=needle_env_local\n")
	mustWriteFile(t, root, "binary.dat", "needle_bin\x00data\n")

	for _, dir := range []string{".git", ".hidden", "node_modules", "vendor", "dist", "target", "build", "__pycache__"} {
		mustWriteFile(t, root, dir+"/ignored.txt", "needle_"+dir+"\n")
	}

	d := Dir(root)
	ctx := context.Background()

	out, err := d.Search(ctx, "needle_")
	if err != nil {
		t.Fatal(err)
	}

	wantPresent := []string{
		"main.go:2:// needle_alpha",
		"pkg/util.go:2:// needle_beta 123",
		"pkg/readme.md:1:docs needle_gamma",
		"important.log:1:needle_kept_log",
		"sub/rootonly.txt:1:needle_sub_rootonly",
		"other/sub/a.tmp:1:needle_other_tmp",
	}
	for _, want := range wantPresent {
		if !strings.Contains(out, want) {
			t.Errorf("Search output missing %q;\ngot:\n%s", want, out)
		}
	}

	wantAbsent := []string{
		"needle_ignored_log",
		"needle_generated",
		"needle_rootonly",
		"needle_sub_tmp",
		"needle_env",
		"needle_bin",
		"needle_.git",
		"needle_.hidden",
		"needle_node_modules",
		"needle_vendor",
		"needle_dist",
		"needle_target",
		"needle_build",
		"needle___pycache__",
	}
	for _, absent := range wantAbsent {
		if strings.Contains(out, absent) {
			t.Errorf("Search output should not contain %q;\ngot:\n%s", absent, out)
		}
	}

	// Regex search
	regexOut, err := d.SearchOptions(ctx, workspace.SearchOptions{Query: `needle_beta\s+\d+`, Regex: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(regexOut, "pkg/util.go:2:") || strings.Contains(regexOut, "main.go") {
		t.Fatalf("unexpected regex search output:\n%s", regexOut)
	}

	// Invalid regex returns clear error
	if _, err := d.SearchOptions(ctx, workspace.SearchOptions{Query: "[unclosed", Regex: true}); err == nil {
		t.Fatal("expected error for invalid regex")
	}

	// Path filter: subdirectory
	subOut, err := d.SearchOptions(ctx, workspace.SearchOptions{Query: "needle_", Path: "pkg"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(subOut, "pkg/util.go") || !strings.Contains(subOut, "pkg/readme.md") || strings.Contains(subOut, "main.go") {
		t.Fatalf("unexpected subdirectory search output:\n%s", subOut)
	}

	// Path filter: glob pattern
	globOut, err := d.SearchOptions(ctx, workspace.SearchOptions{Query: "needle_", Path: "*.go"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(globOut, "main.go") || !strings.Contains(globOut, "pkg/util.go") || strings.Contains(globOut, "pkg/readme.md") {
		t.Fatalf("unexpected glob search output:\n%s", globOut)
	}

	// Path filter: single file
	fileOut, err := d.SearchOptions(ctx, workspace.SearchOptions{Query: "needle_", Path: "pkg/util.go"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fileOut, "pkg/util.go:2:") || strings.Contains(fileOut, "main.go") {
		t.Fatalf("unexpected single-file search output:\n%s", fileOut)
	}

	// Path escape must be rejected
	if _, err := d.SearchOptions(ctx, workspace.SearchOptions{Query: "needle_", Path: "../outside"}); err == nil {
		t.Fatal("expected error for escaping path filter")
	}
}

func TestSearchAndListSkipPermissionDenied(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("chmod 0000 permission test requires non-root Unix")
	}
	root := t.TempDir()
	mustWriteFile(t, root, "ok.txt", "findme\n")
	locked := filepath.Join(root, "locked")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWriteFile(t, root, "locked/secret.txt", "findme\n")
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	d := Dir(root)
	out, err := d.Search(context.Background(), "findme")
	if err != nil {
		t.Fatalf("Search should skip unreadable dir, got err: %v", err)
	}
	if !strings.Contains(out, "ok.txt:1:findme") {
		t.Fatalf("expected ok.txt match, got:\n%s", out)
	}

	listOut, err := d.List(context.Background(), "", "", 0)
	if err != nil {
		t.Fatalf("List should skip unreadable dir, got err: %v", err)
	}
	if !strings.Contains(listOut, "ok.txt") {
		t.Fatalf("expected ok.txt in list, got:\n%s", listOut)
	}
}

func TestEditUnifiedDiffAndConflicts(t *testing.T) {
	root := t.TempDir()
	orig := "line1\nline2\nline3\nline4\nline5\nline6\nline7\n"
	mustWriteFile(t, root, "pkg/app.go", orig)

	d := Dir(root)
	ver := workspace.Version(orig)

	// Preview does not modify file and produces standard unified diff with context.
	preview, err := d.Edit("pkg/app.go", ver, "line4", "LINE_FOUR", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"--- a/pkg/app.go\n",
		"+++ b/pkg/app.go\n",
		"@@ -1,7 +1,7 @@\n",
		" line2\n",
		" line3\n",
		"-line4\n",
		"+LINE_FOUR\n",
		" line5\n",
		" line6\n",
	} {
		if !strings.Contains(preview, want) {
			t.Errorf("preview missing %q;\ngot:\n%s", want, preview)
		}
	}
	afterPreview, err := d.Read("pkg/app.go")
	if err != nil || afterPreview != orig {
		t.Fatalf("preview modified file: %q, %v", afterPreview, err)
	}

	// Write applies change.
	applied, err := d.Edit("pkg/app.go", ver, "line4", "LINE_FOUR", true)
	if err != nil {
		t.Fatal(err)
	}
	if applied != preview {
		t.Fatalf("applied diff differed from preview:\npreview:\n%s\napplied:\n%s", preview, applied)
	}
	updated, err := d.Read("pkg/app.go")
	if err != nil || !strings.Contains(updated, "LINE_FOUR") {
		t.Fatalf("unexpected updated contents: %q, %v", updated, err)
	}

	// Stale version conflict.
	if _, err := d.Edit("pkg/app.go", ver, "line5", "LINE_FIVE", false); err == nil {
		t.Fatal("expected version conflict error")
	}

	// Duplicate match conflict.
	dup := "dup\ndup\n"
	mustWriteFile(t, root, "dup.txt", dup)
	if _, err := d.Edit("dup.txt", workspace.Version(dup), "dup", "one", false); err == nil {
		t.Fatal("expected duplicate match conflict error")
	}
}

func TestWriteNewOverwriteAndSafety(t *testing.T) {
	root := t.TempDir()
	d := Dir(root)

	// Preview creating a new nested file should NOT create parent directories.
	preview, err := d.Write("a/b/new.go", "package b\n\nfunc Hello() {}\n", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"--- /dev/null\n",
		"+++ b/a/b/new.go\n",
		"@@ -0,0 +1,3 @@\n",
		"+package b\n",
		"+func Hello() {}\n",
	} {
		if !strings.Contains(preview, want) {
			t.Errorf("new-file preview missing %q;\ngot:\n%s", want, preview)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "a")); !os.IsNotExist(err) {
		t.Fatalf("Write preview should not create parent dirs, stat err = %v", err)
	}

	// Actual write creates parent dirs and writes file.
	if _, err := d.Write("a/b/new.go", "package b\n\nfunc Hello() {}\n", true); err != nil {
		t.Fatal(err)
	}
	got, err := d.Read("a/b/new.go")
	if err != nil || got != "package b\n\nfunc Hello() {}\n" {
		t.Fatalf("Read after Write = (%q, %v)", got, err)
	}

	// Overwrite existing file shows unified diff and replaces content.
	owPreview, err := d.Write("a/b/new.go", "package b\n\nfunc World() {}\n", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--- a/a/b/new.go\n", "+++ b/a/b/new.go\n", "-func Hello() {}\n", "+func World() {}\n"} {
		if !strings.Contains(owPreview, want) {
			t.Errorf("overwrite preview missing %q;\ngot:\n%s", want, owPreview)
		}
	}
	if _, err := d.Write("a/b/new.go", "package b\n\nfunc World() {}\n", true); err != nil {
		t.Fatal(err)
	}
	got, err = d.Read("a/b/new.go")
	if err != nil || got != "package b\n\nfunc World() {}\n" {
		t.Fatalf("Read after overwrite = (%q, %v)", got, err)
	}

	// Reject .env* and path escapes.
	for _, bad := range []string{".env", ".env.local", "sub/.env.production", "../escape.txt", filepath.Join(root, "abs.txt"), "", "a/b"} {
		if _, err := d.Write(bad, "x", false); err == nil {
			t.Errorf("Write(%q, false) expected error, got nil", bad)
		}
		if _, err := d.Write(bad, "x", true); err == nil {
			t.Errorf("Write(%q, true) expected error, got nil", bad)
		}
	}
}

func TestList(t *testing.T) {
	root := t.TempDir()
	mustWriteFile(t, root, ".gitignore", "*.log\nignored_dir/\n")
	mustWriteFile(t, root, "README.md", "hi\n")
	mustWriteFile(t, root, "main.go", "package main\n")
	mustWriteFile(t, root, "pkg/a.go", "package pkg\n")
	mustWriteFile(t, root, "pkg/sub/b.go", "package sub\n")
	mustWriteFile(t, root, "pkg/sub/c.txt", "text\n")
	mustWriteFile(t, root, "app.log", "log\n")
	mustWriteFile(t, root, "ignored_dir/x.go", "ignored\n")
	mustWriteFile(t, root, "node_modules/pkg/index.js", "ignored\n")
	mustWriteFile(t, root, ".git/config", "ignored\n")

	d := Dir(root)
	ctx := context.Background()

	// Full list skips ignored dirs and gitignored files.
	all, err := d.List(ctx, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"README.md\n", "main.go\n", "pkg/\n", "pkg/a.go\n", "pkg/sub/\n", "pkg/sub/b.go\n", "pkg/sub/c.txt\n"} {
		if !strings.Contains(all, want) {
			t.Errorf("List missing %q;\ngot:\n%s", want, all)
		}
	}
	entries := strings.Split(strings.TrimSpace(all), "\n")
	for _, absent := range []string{"app.log", "ignored_dir", "node_modules", ".git"} {
		for _, entry := range entries {
			if entry == absent || strings.HasPrefix(entry, absent+"/") {
				t.Errorf("List should skip %q (matched %q);\ngot:\n%s", absent, entry, all)
			}
		}
	}

	// maxDepth == 1 shows only direct children.
	depth1, err := d.List(ctx, "", "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(depth1, "main.go\n") || !strings.Contains(depth1, "pkg/\n") || strings.Contains(depth1, "pkg/a.go") {
		t.Fatalf("unexpected depth=1 list:\n%s", depth1)
	}

	// Subpath + pattern.
	subGo, err := d.List(ctx, "pkg", "*.go", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(subGo, "pkg/a.go\n") || !strings.Contains(subGo, "pkg/sub/b.go\n") || strings.Contains(subGo, "c.txt") || strings.Contains(subGo, "main.go") {
		t.Fatalf("unexpected subpath pattern list:\n%s", subGo)
	}

	// Double-star glob pattern.
	starStar, err := d.List(ctx, "", "**/sub/*.go", 0)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(starStar) != "pkg/sub/b.go" {
		t.Fatalf("unexpected ** pattern list: %q", starStar)
	}

	// Error cases.
	if _, err := d.List(ctx, "../outside", "", 0); err == nil {
		t.Fatal("expected error for escaping subpath")
	}
	if _, err := d.List(ctx, "main.go", "", 0); err == nil {
		t.Fatal("expected error when subpath is a file")
	}
	if _, err := d.List(ctx, "", "", -1); err == nil {
		t.Fatal("expected error for negative maxDepth")
	}
}

func TestRun(t *testing.T) {
	d := Dir(t.TempDir())
	ctx := context.Background()

	if _, err := d.Run(ctx, nil); err == nil {
		t.Fatal("expected error for empty command")
	}

	var okArgs, failArgs, slowArgs []string
	if runtime.GOOS == "windows" {
		okArgs = []string{"cmd", "/c", "echo hello-local"}
		failArgs = []string{"cmd", "/c", "echo boom 1>&2 & exit /b 3"}
		slowArgs = []string{"powershell", "-NoProfile", "-Command", "Start-Sleep -Seconds 5"}
	} else {
		okArgs = []string{"sh", "-c", "echo hello-local"}
		failArgs = []string{"sh", "-c", "echo boom >&2; exit 3"}
		slowArgs = []string{"sh", "-c", "sleep 5"}
	}

	out, err := d.Run(ctx, okArgs)
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Exit   int    `json:"exit"`
		Stdout string `json:"stdout"`
		Stderr string `json:"stderr"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("unmarshal %q: %v", out, err)
	}
	if res.Exit != 0 || !strings.Contains(res.Stdout, "hello-local") {
		t.Fatalf("unexpected ok result: %+v", res)
	}

	failOut, err := d.Run(ctx, failArgs)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(failOut), &res); err != nil {
		t.Fatalf("unmarshal %q: %v", failOut, err)
	}
	if res.Exit != 3 || !strings.Contains(res.Stderr, "boom") {
		t.Fatalf("unexpected fail result: %+v", res)
	}

	tctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := d.Run(tctx, slowArgs); err == nil {
		t.Fatal("expected timeout error for slow command")
	}
}

func TestEditNormalizedLineEndingsAndTrailingWhitespace(t *testing.T) {
	root := t.TempDir()
	d := Dir(root)

	// 1. CRLF file edited with LF old/next preserves CRLF.
	crlfOrig := "package main\r\n\r\nfunc greet() string {\r\n\treturn \"hi\"\r\n}\r\n"
	mustWriteFile(t, root, "crlf.go", crlfOrig)
	ver := workspace.Version(crlfOrig)

	preview, err := d.Edit("crlf.go", ver, "func greet() string {\n\treturn \"hi\"\n}", "func greet() string {\n\treturn \"hello\"\n}", false)
	if err != nil {
		t.Fatalf("CRLF preview edit failed: %v", err)
	}
	applied, err := d.Edit("crlf.go", ver, "func greet() string {\n\treturn \"hi\"\n}", "func greet() string {\n\treturn \"hello\"\n}", true)
	if err != nil {
		t.Fatalf("CRLF apply edit failed: %v", err)
	}
	if applied != preview {
		t.Fatalf("applied diff != preview:\npreview:\n%s\napplied:\n%s", preview, applied)
	}
	gotCRLF, err := d.Read("crlf.go")
	if err != nil {
		t.Fatal(err)
	}
	wantCRLF := "package main\r\n\r\nfunc greet() string {\r\n\treturn \"hello\"\r\n}\r\n"
	if gotCRLF != wantCRLF {
		t.Fatalf("CRLF file line endings not preserved:\ngot:  %q\nwant: %q", gotCRLF, wantCRLF)
	}

	// 2. LF file edited with CRLF old/next preserves LF.
	lfOrig := "alpha\nbeta\ngamma\n"
	mustWriteFile(t, root, "lf.txt", lfOrig)
	if _, err := d.Edit("lf.txt", workspace.Version(lfOrig), "alpha\r\nbeta", "ALPHA\r\nBETA", true); err != nil {
		t.Fatalf("LF edit with CRLF input failed: %v", err)
	}
	gotLF, err := d.Read("lf.txt")
	if err != nil || gotLF != "ALPHA\nBETA\ngamma\n" {
		t.Fatalf("unexpected LF edit result: %q, %v", gotLF, err)
	}

	// 3. Trailing horizontal whitespace fallback on LF file.
	wsOrig := "func calc() int {   \n\tx := 1\t \n\treturn x   \n}\n"
	mustWriteFile(t, root, "ws.go", wsOrig)
	wsVer := workspace.Version(wsOrig)
	wsPreview, err := d.Edit("ws.go", wsVer, "\tx := 1\n\treturn x", "\tx := 42\n\treturn x", false)
	if err != nil {
		t.Fatalf("trailing-whitespace preview failed: %v", err)
	}
	wsApplied, err := d.Edit("ws.go", wsVer, "\tx := 1\n\treturn x", "\tx := 42\n\treturn x", true)
	if err != nil {
		t.Fatalf("trailing-whitespace apply failed: %v", err)
	}
	if wsApplied != wsPreview {
		t.Fatalf("trailing-whitespace applied != preview")
	}
	gotWS, err := d.Read("ws.go")
	if err != nil || gotWS != "func calc() int {   \n\tx := 42\n\treturn x\n}\n" {
		t.Fatalf("unexpected trailing-whitespace result: %q, %v", gotWS, err)
	}

	// 4. Trailing horizontal whitespace fallback preserves absence of final newline.
	noNL := "first   \nsecond   "
	mustWriteFile(t, root, "nonl.txt", noNL)
	if _, err := d.Edit("nonl.txt", workspace.Version(noNL), "first\nsecond", "FIRST\nSECOND", true); err != nil {
		t.Fatalf("no-final-newline edit failed: %v", err)
	}
	gotNoNL, err := d.Read("nonl.txt")
	if err != nil || gotNoNL != "first\nSECOND" && gotNoNL != "FIRST\nSECOND" {
		t.Fatalf("expected no final newline preserved, got %q (%v)", gotNoNL, err)
	}
	if gotNoNL != "FIRST\nSECOND" {
		t.Fatalf("expected %q, got %q", "FIRST\nSECOND", gotNoNL)
	}
}

func TestEditSpecificConflictMessages(t *testing.T) {
	root := t.TempDir()
	d := Dir(root)

	content := "one\ntwo\ntwo\nhdr   \nthree   \nhdr\t\nthree\t\n"
	mustWriteFile(t, root, "conflict.txt", content)
	curVer := workspace.Version(content)

	// Stale version reports current hash and reread.
	_, err := d.Edit("conflict.txt", "stalehash", "one", "ONE", false)
	if err == nil || !strings.Contains(err.Error(), "version conflict (current "+curVer+")") || !strings.Contains(err.Error(), "reread") {
		t.Fatalf("expected version conflict with current hash %s, got: %v", curVer, err)
	}

	// Empty old text.
	_, err = d.Edit("conflict.txt", curVer, "", "ONE", false)
	if err == nil || err.Error() != "empty old text, reread" {
		t.Fatalf("expected empty old text error, got: %v", err)
	}

	// Multiple exact matches.
	_, err = d.Edit("conflict.txt", curVer, "two", "TWO", false)
	if err == nil || err.Error() != "multiple matches (2) conflict, reread" {
		t.Fatalf("expected multiple matches (2) error, got: %v", err)
	}

	// Multiple normalized CRLF matches.
	crlfDup := "a\r\nb\r\na\r\nb\r\n"
	mustWriteFile(t, root, "crlf_dup.txt", crlfDup)
	_, err = d.Edit("crlf_dup.txt", workspace.Version(crlfDup), "a\nb", "A\nB", false)
	if err == nil || err.Error() != "multiple matches (2) conflict, reread" {
		t.Fatalf("expected normalized multiple matches (2) error, got: %v", err)
	}

	// Multiple fuzzy trailing-whitespace matches.
	_, err = d.Edit("conflict.txt", curVer, "hdr\nthree\n", "HDR\nTHREE\n", false)
	if err == nil || err.Error() != "multiple fuzzy matches conflict, reread" {
		t.Fatalf("expected multiple fuzzy matches error, got: %v", err)
	}

	// No match at all.
	_, err = d.Edit("conflict.txt", curVer, "nonexistent", "NEW", false)
	if err == nil || err.Error() != "no match conflict, reread" {
		t.Fatalf("expected no match error, got: %v", err)
	}
}

func TestRunWithOptionsWorkdirAndTimeout(t *testing.T) {
	root := t.TempDir()
	mustWriteFile(t, root, "sub/nested/hello.txt", "nested-ok\n")
	mustWriteFile(t, root, "plain.txt", "file\n")
	d := Dir(root)
	ctx := context.Background()

	var readCmd, slowCmd []string
	if runtime.GOOS == "windows" {
		readCmd = []string{"cmd", "/c", "type hello.txt"}
		slowCmd = []string{"powershell", "-NoProfile", "-Command", "Start-Sleep -Seconds 5"}
	} else {
		readCmd = []string{"cat", "hello.txt"}
		slowCmd = []string{"sh", "-c", "sleep 5"}
	}

	var streamed strings.Builder
	out, err := d.RunWithOptions(ctx, readCmd, workspace.CommandOptions{Workdir: "sub/nested"}, func(_ string, text string) {
		streamed.WriteString(text)
	})
	if err != nil {
		t.Fatalf("RunWithOptions in subdir failed: %v", err)
	}
	var res struct {
		Exit   int    `json:"exit"`
		Stdout string `json:"stdout"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("unmarshal %q: %v", out, err)
	}
	if res.Exit != 0 || !strings.Contains(res.Stdout, "nested-ok") || !strings.Contains(streamed.String(), "nested-ok") {
		t.Fatalf("unexpected subdir output: res=%+v streamed=%q", res, streamed.String())
	}

	// Escaping, missing, and non-directory workdirs must fail.
	for _, bad := range []string{"../outside", "../../etc", "missing_dir", "plain.txt"} {
		if _, err := d.RunWithOptions(ctx, readCmd, workspace.CommandOptions{Workdir: bad}, nil); err == nil {
			t.Errorf("expected error for workdir %q, got nil", bad)
		}
	}

	// Symlink escaping workspace root must be rejected by os.OpenRoot.
	if runtime.GOOS != "windows" {
		outside := t.TempDir()
		linkPath := filepath.Join(root, "escape_link")
		if err := os.Symlink(outside, linkPath); err == nil {
			if _, err := d.RunWithOptions(ctx, readCmd, workspace.CommandOptions{Workdir: "escape_link"}, nil); err == nil {
				t.Fatal("expected error for symlink escaping workspace root")
			}
		}
	}

	// Custom timeout option terminates slow commands.
	if _, err := d.RunWithOptions(ctx, slowCmd, workspace.CommandOptions{Timeout: 100 * time.Millisecond}, nil); err == nil {
		t.Fatal("expected timeout error from RunWithOptions")
	}
}
