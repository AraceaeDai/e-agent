package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AraceaeDai/e-agent/go/internal/fileio"
	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
)

func setTestConfigDir(t *testing.T) string {
	t.Helper()
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("AppData", cfg)
	t.Setenv("HOME", cfg)
	return cfg
}

func TestRunArgsVersionAndFlagErrors(t *testing.T) {
	var out bytes.Buffer
	code := RunArgs([]string{"--version"}, strings.NewReader(""), &out)
	if code != 0 || strings.TrimSpace(out.String()) != Version {
		t.Fatalf("version code=%d out=%q want %q", code, out.String(), Version)
	}

	out.Reset()
	code = RunArgs([]string{"--help"}, strings.NewReader(""), &out)
	if code != 0 || !strings.Contains(out.String(), "-prompt") {
		t.Fatalf("help code=%d out=%q", code, out.String())
	}

	out.Reset()
	code = RunArgs([]string{"--no-such-flag"}, strings.NewReader(""), &out)
	if code == 0 {
		t.Fatalf("expected non-zero exit code for unknown flag, got 0 (out=%q)", out.String())
	}
}

func TestRunArgsDirValidation(t *testing.T) {
	setTestConfigDir(t)
	var out bytes.Buffer

	code := RunArgs([]string{"--dir", filepath.Join(t.TempDir(), "missing")}, strings.NewReader(""), &out)
	if code == 0 {
		t.Fatal("expected non-zero exit for missing --dir")
	}

	filePath := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(filePath, []byte("hi"), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	code = RunArgs([]string{"--dir", filePath}, strings.NewReader(""), &out)
	if code == 0 || !strings.Contains(out.String(), "not a directory") {
		t.Fatalf("expected not a directory error, code=%d out=%q", code, out.String())
	}
}

func TestRunArgsSingleShotModelAndStream(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stream bool
		flag   string
	}{
		{"online_short_p", false, "-p"},
		{"stream_long_prompt", true, "--prompt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setTestConfigDir(t)
			var gotModel string
			var gotStream bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				var req struct {
					Model  string `json:"model"`
					Stream bool   `json:"stream"`
				}
				_ = json.Unmarshal(body, &req)
				gotModel = req.Model
				gotStream = req.Stream
				if req.Stream {
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"streamed ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
					return
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"online ok"}}]}`)
			}))
			defer srv.Close()

			t.Setenv("OPENAI_BASE_URL", srv.URL)
			t.Setenv("OPENAI_API_KEY", "test-key")
			t.Setenv("OPENAI_MODEL", "env-model")

			args := []string{"--dir", t.TempDir(), "--model", "override-model", "--plain", tc.flag, "say hi"}
			if tc.stream {
				args = append(args, "--stream")
			}
			var out bytes.Buffer
			code := RunArgs(args, strings.NewReader(""), &out)
			if code != 0 {
				t.Fatalf("RunArgs returned %d, out:\n%s", code, out.String())
			}
			if gotModel != "override-model" {
				t.Fatalf("server saw model %q, want %q", gotModel, "override-model")
			}
			if gotStream != tc.stream {
				t.Fatalf("server saw stream=%v, want %v", gotStream, tc.stream)
			}
			if tc.stream && !strings.Contains(out.String(), "streamed ok") {
				t.Fatalf("missing streamed reply in:\n%s", out.String())
			}
			if !tc.stream && !strings.Contains(out.String(), "online ok") {
				t.Fatalf("missing online reply in:\n%s", out.String())
			}
		})
	}
}

func TestRunArgsSingleShotErrorsAndEmptyPrompt(t *testing.T) {
	setTestConfigDir(t)
	var out bytes.Buffer
	code := RunArgs([]string{"--dir", t.TempDir(), "-p", "   "}, strings.NewReader(""), &out)
	if code != 1 || !strings.Contains(out.String(), "empty prompt") {
		t.Fatalf("empty prompt code=%d out=%q", code, out.String())
	}

	// Non-zero exit when model fails
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENAI_MODEL", "")
	out.Reset()
	code = RunArgs([]string{"--dir", t.TempDir(), "-p", "hello"}, strings.NewReader(""), &out)
	if code != 1 {
		t.Fatalf("expected exit code 1 on model error, got %d (out=%q)", code, out.String())
	}
}

func TestRunSingleShotLimitReachedReturnsNonZero(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	a.Limit = 1
	a.Model = func(context.Context, sdk.Request) (sdk.Message, error) {
		return sdk.Message{
			Role:  "assistant",
			Calls: []sdk.Call{{ID: "c1", Fn: sdk.Function{Name: "list_files", Arguments: "{}"}}},
		}, nil
	}
	var out bytes.Buffer
	code := runSingleShot(a, "loop", &out)
	if code != 1 {
		t.Fatalf("expected exit code 1 on limit_reached, got %d (out=%q)", code, out.String())
	}
}

func TestRunArgsAllowReadOnly(t *testing.T) {
	setTestConfigDir(t)
	workDir := t.TempDir()
	var toolResult string
	step := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		step++
		w.Header().Set("Content-Type", "application/json")
		if step == 1 {
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"run_command","arguments":"{\"argv\":[\"go\",\"version\"]}"}}]}}]}`)
			return
		}
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		for _, m := range req.Messages {
			if m.Role == "tool" {
				toolResult = m.Content
			}
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"checked go version"}}]}`)
	}))
	defer srv.Close()

	t.Setenv("OPENAI_BASE_URL", srv.URL)
	t.Setenv("OPENAI_API_KEY", "test-key")
	t.Setenv("OPENAI_MODEL", "test-model")

	var out bytes.Buffer
	code := RunArgs([]string{"--dir", workDir, "--allow-readonly", "-p", "check go version"}, strings.NewReader(""), &out)
	if code != 0 {
		t.Fatalf("RunArgs with --allow-readonly returned %d, out:\n%s", code, out.String())
	}
	if !strings.Contains(toolResult, "go version") {
		t.Fatalf("expected go version to execute under --allow-readonly, toolResult=%q, out:\n%s", toolResult, out.String())
	}
	if !strings.Contains(out.String(), "tool c1 run_command go version") {
		t.Fatalf("expected tool args summary in output:\n%s", out.String())
	}
}

func TestRunArgsResumeValidAndInvalid(t *testing.T) {
	setTestConfigDir(t)
	workDir := t.TempDir()
	absWorkDir, err := filepath.Abs(workDir)
	if err != nil {
		t.Fatal(err)
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	sessDir := filepath.Join(cfgDir, "eagent", fileio.Hash(absWorkDir))

	// Invalid resume ID fails with non-zero code
	var out bytes.Buffer
	code := RunArgs([]string{"--dir", workDir, "--resume", "bad-id"}, strings.NewReader(""), &out)
	if code != 1 {
		t.Fatalf("expected code 1 for invalid --resume, got %d (out=%q)", code, out.String())
	}

	// Save a valid session and resume it in single-shot mode
	saved := session.Session{
		Stop: "previous turn",
		History: []sdk.Message{
			{Role: "user", Text: "remember token 42"},
			{Role: "assistant", Text: "noted 42"},
		},
	}
	if err := saved.Save(sessDir, absWorkDir); err != nil {
		t.Fatal(err)
	}

	var sawHistory bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "remember token 42") {
			sawHistory = true
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"resumed ok"}}]}`)
	}))
	defer srv.Close()

	t.Setenv("OPENAI_BASE_URL", srv.URL)
	t.Setenv("OPENAI_API_KEY", "test-key")
	t.Setenv("OPENAI_MODEL", "test-model")

	out.Reset()
	code = RunArgs([]string{"--dir", workDir, "--resume", saved.ID, "-p", "what token?"}, strings.NewReader(""), &out)
	if code != 0 {
		t.Fatalf("RunArgs with valid --resume returned %d, out:\n%s", code, out.String())
	}
	if !sawHistory {
		t.Fatal("resumed session history was not sent to model")
	}
}

func TestCompactRestoresOnEventOnErrorAndPanic(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	sentinelCalled := false
	sentinel := func(sdk.Event) { sentinelCalled = true }
	a.OnEvent = sentinel
	a.History = []sdk.Message{
		{Role: "user", Text: "one"},
		{Role: "assistant", Text: "two"},
		{Role: "user", Text: "three"},
		{Role: "assistant", Text: "four"},
	}
	a.Model = func(context.Context, sdk.Request) (sdk.Message, error) {
		return sdk.Message{}, errors.New("compact failed")
	}

	var out bytes.Buffer
	console(a, strings.NewReader("/compact\n/exit\n"), &out, false)
	if a.OnEvent == nil {
		t.Fatal("a.OnEvent was cleared after /compact")
	}
	a.OnEvent(sdk.Event{})
	if !sentinelCalled {
		t.Fatal("expected original a.OnEvent to be restored after /compact error")
	}

	// Verify defer restoration even on panic
	sentinelCalled = false
	a.OnEvent = sentinel
	a.Model = func(context.Context, sdk.Request) (sdk.Message, error) {
		panic("boom")
	}
	func() {
		defer func() { _ = recover() }()
		runCompact(a, &out)
	}()
	if a.OnEvent == nil {
		t.Fatal("a.OnEvent was nil after panic")
	}
	a.OnEvent(sdk.Event{})
	if !sentinelCalled {
		t.Fatal("expected original a.OnEvent to be restored after /compact panic")
	}
}

func TestSessionsCommandShowsSortedSummariesWithTimestamp(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	a.Dir = t.TempDir()

	s1 := session.Session{Stop: "first", History: []sdk.Message{{Role: "user", Text: "a"}}}
	if err := s1.Save(a.Dir, a.Root); err != nil {
		t.Fatal(err)
	}
	time.Sleep(15 * time.Millisecond)
	s2 := session.Session{Stop: "second", History: []sdk.Message{{Role: "user", Text: "a"}, {Role: "assistant", Text: "b"}}}
	if err := s2.Save(a.Dir, a.Root); err != nil {
		t.Fatal(err)
	}

	got := local(a, "/sessions")
	idx1 := strings.Index(got, s1.ID)
	idx2 := strings.Index(got, s2.ID)
	if idx1 < 0 || idx2 < 0 || idx2 > idx1 {
		t.Fatalf("expected newest session %s before %s, got:\n%s", s2.ID, s1.ID, got)
	}
	if !strings.Contains(got, "2 messages") || !strings.Contains(got, s2.UpdatedAt.UTC().Format("2006-01-02")) {
		t.Fatalf("expected message count and timestamp in /sessions output:\n%s", got)
	}
}
