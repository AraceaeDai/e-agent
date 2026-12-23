package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk"
)

func TestReloadTrustAndLocalCommands(t *testing.T) {
	setTestConfigDir(t)
	t.Setenv("EAGENT_MCP", "")
	t.Setenv("EAGENT_PLUGIN", "")
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".mcp.json"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	code := RunArgs([]string{"--plain", "--dir", root}, strings.NewReader("/reload\n/trust on\n/reload\n/trust off\n/reload\n/exit\n"), &out)
	if code != 0 || strings.Count(out.String(), "已跳过 .mcp.json") != 3 || strings.Count(out.String(), "EAGENT_MCP expects") != 1 {
		t.Fatal(out.String())
	}
	out.Reset()
	if RunArgs([]string{"-p", "!!example"}, strings.NewReader(""), &out) != 2 {
		t.Fatal(out.String())
	}
}

func TestLocalSessionCommands(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	a.Dir = t.TempDir()
	a.History = []sdk.Message{{Role: "user", Text: "question"}, {Role: "assistant", Text: "<script>alert(1)</script>"}, {Role: "user", Text: "again"}, {Role: "assistant", Text: "yes"}}
	if got := local(a, "/name 一个 名字"); !strings.Contains(got, "一个 名字") {
		t.Fatal(got)
	}
	id := a.ID
	if !strings.Contains(local(a, "/sessions"), "一个 名字") || !strings.Contains(local(a, "/tree"), "again") {
		t.Fatal("missing session / tree")
	}
	var copied string
	copyReply(a, func(v string) error { copied = v; return nil })
	if copied != "yes" {
		t.Fatal(copied)
	}
	if got := local(a, "/tree 3"); a.ID != id || len(a.History) != 2 {
		t.Fatal(got)
	}
	if got := local(a, "/export my chat.html"); !strings.Contains(got, "已导出") {
		t.Fatal(got)
	}
	html, err := os.ReadFile(filepath.Join(a.Root, "my chat.html"))
	if err != nil || !bytes.Contains(html, []byte("&lt;script&gt;")) || bytes.Contains(html, []byte("again")) {
		t.Fatal(string(html), err)
	}
	if strings.Contains(local(a, "/export my chat.html"), "已导出") || strings.Contains(local(a, "/export ../escape.jsonl"), "已导出") {
		t.Fatal("unsafe export")
	}
	if got := local(a, "/export chat.jsonl"); !strings.Contains(got, "已导出") {
		t.Fatal(got)
	}
	if got := local(a, "/clone"); a.ID == id || len(a.Branches) != 0 || len(a.History) != 2 {
		t.Fatal(got)
	}
	clone := a.ID
	if got := local(a, "/import chat.jsonl"); a.ID == clone || a.ID == id || len(a.History) != 2 || !a.Tainted {
		t.Fatal(got)
	}
	imported := a.ID
	if got := local(a, "/tree 4"); len(a.History) != 4 || a.ID != imported {
		t.Fatal(got)
	}
	if got := local(a, "/fork 3"); len(a.History) != 2 || a.ID == imported {
		t.Fatal(got)
	}
	if got := local(a, "/resume "+imported); len(a.History) != 4 {
		t.Fatal(got)
	}
	if got := local(a, "/resume "+id); len(a.History) != 2 {
		t.Fatal(got)
	}
	if got := local(a, "/import my chat.html"); a.ID != id || strings.HasPrefix(got, "resumed") {
		t.Fatal(got)
	}
}

func TestContinueWorkspace(t *testing.T) {
	setTestConfigDir(t)
	t.Setenv("EAGENT_MCP", "")
	t.Setenv("EAGENT_PLUGIN", "")
	t.Setenv("EAGENT_PROVIDER", "openai")
	root := t.TempDir()
	run := func(dir, input string, want int, flags ...string) string {
		var out bytes.Buffer
		code := RunArgs(append([]string{"--dir", dir, "--plain"}, flags...), strings.NewReader(input+"\n/exit\n"), &out)
		if code != want {
			t.Fatalf("code %d, %s", code, out.String())
		}
		return out.String()
	}
	run(root, "/name alpha\n/new\n/name beta", 0)
	if got := run(root, "/name", 0, "--continue"); !strings.Contains(got, "beta") {
		t.Fatal(got)
	}
	run(root, "", 2, "-c", "--resume", "id")
	run(t.TempDir(), "", 1, "-c")
}

func TestDirectShellApprovalAndPrivacy(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	a.Dir = t.TempDir()
	calls := 0
	tool := a.Tools["run_command"]
	tool.Run = func(ctx context.Context, p sdk.Args) (string, error) {
		calls++
		argv := p["argv"].([]any)
		cmd := argv[len(argv)-1].(string)
		return `{"exit":0,"stdout":"` + cmd + ` output"}`, nil
	}
	a.Tools["run_command"] = tool
	a.Model = func(_ context.Context, r sdk.Request) (sdk.Message, error) {
		if len(r.Messages) != 3 || !strings.Contains(r.Messages[1].Text, "shared output") || strings.Contains(r.Messages[1].Text, "private") {
			t.Errorf("wrong context %+v", r.Messages)
		}
		return sdk.Message{Role: "assistant", Text: "answer"}, nil
	}
	var out bytes.Buffer
	console(a, strings.NewReader("!declined\nn\n!cancelled\n/cancel\n!!private\ny\n!shared\ny\nnext\n/exit\n"), &out, false)
	if calls != 2 || !strings.Contains(out.String(), "private output") || !strings.Contains(out.String(), "answer") || !a.Tainted {
		t.Fatal(calls, out.String())
	}
	raw, err := os.ReadFile(filepath.Join(a.Dir, a.ID+".json"))
	if err != nil || bytes.Contains(raw, []byte("private")) || !bytes.Contains(raw, []byte("shared output")) {
		t.Fatal(err, string(raw))
	}
}
