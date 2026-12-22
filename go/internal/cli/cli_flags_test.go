package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/AraceaeDai/e-agent/go/internal/fileio"
	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
	"github.com/AraceaeDai/e-agent/go/sdk/workspace"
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

func TestVersionString(t *testing.T) {
	tests := []struct {
		name       string
		configured string
		bi         *debug.BuildInfo
		want       string
	}{
		{
			name:       "ldflags overrides build info",
			configured: "v0.1.0",
			bi:         &debug.BuildInfo{Main: debug.Module{Version: "v0.0.1"}},
			want:       "v0.1.0",
		},
		{
			name:       "dev falls back to build info module version",
			configured: "dev",
			bi:         &debug.BuildInfo{Main: debug.Module{Version: "v0.2.0"}},
			want:       "v0.2.0",
		},
		{
			name:       "dev with devel build info stays dev",
			configured: "dev",
			bi:         &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}},
			want:       "dev",
		},
		{
			name:       "dev with empty build info stays dev",
			configured: "dev",
			bi:         &debug.BuildInfo{Main: debug.Module{Version: ""}},
			want:       "dev",
		},
		{
			name:       "dev with nil build info stays dev",
			configured: "dev",
			bi:         nil,
			want:       "dev",
		},
		{
			name:       "empty configured with nil build info stays dev",
			configured: "",
			bi:         nil,
			want:       "dev",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := versionString(tc.configured, tc.bi); got != tc.want {
				t.Fatalf("versionString(%q, %+v) = %q, want %q", tc.configured, tc.bi, got, tc.want)
			}
		})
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
	code := runSingleShot(context.Background(), a, "loop", &out)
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

func TestRunArgsPlanModeBlocksWritesAndAllowsReadOnlyCommands(t *testing.T) {
	setTestConfigDir(t)
	workDir := t.TempDir()
	existingFile := filepath.Join(workDir, "hello.txt")
	const initialContent = "alpha\n"
	if err := os.WriteFile(existingFile, []byte(initialContent), 0600); err != nil {
		t.Fatal(err)
	}
	ver := workspace.Version(initialContent)

	readCmd := `["go","version"]`
	if _, err := exec.LookPath("ls"); err == nil {
		readCmd = `["ls"]`
	}
	hasRg := false
	if _, err := exec.LookPath("rg"); err == nil {
		hasRg = true
	}

	var toolResults []string
	step := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		step++
		w.Header().Set("Content-Type", "application/json")
		switch step {
		case 1:
			fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[`+
				`{"id":"c1","type":"function","function":{"name":"write_file","arguments":%q}},`+
				`{"id":"c2","type":"function","function":{"name":"edit_file","arguments":%q}},`+
				`{"id":"c3","type":"function","function":{"name":"run_command","arguments":%q}}`+
				`]}}]}`,
				`{"path":"blocked.txt","content":"nope"}`,
				fmt.Sprintf(`{"path":"hello.txt","version":%q,"old":"alpha","new":"beta"}`, ver),
				fmt.Sprintf(`{"argv":%s}`, readCmd),
			)
		case 2:
			var req struct {
				Messages []struct {
					Role    string `json:"role"`
					ID      string `json:"tool_call_id"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.Unmarshal(body, &req)
			for _, m := range req.Messages {
				if m.Role == "tool" {
					toolResults = append(toolResults, m.ID+":"+m.Content)
				}
			}
			if hasRg {
				fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"c4","type":"function","function":{"name":"run_command","arguments":%q}}]}}]}`, `{"argv":["rg","alpha","hello.txt"]}`)
				return
			}
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"plan check done"}}]}`)
		default:
			var req struct {
				Messages []struct {
					Role    string `json:"role"`
					ID      string `json:"tool_call_id"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.Unmarshal(body, &req)
			for _, m := range req.Messages {
				if m.Role == "tool" && m.ID == "c4" {
					toolResults = append(toolResults, m.ID+":"+m.Content)
				}
			}
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"plan check done"}}]}`)
		}
	}))
	defer srv.Close()

	t.Setenv("OPENAI_BASE_URL", srv.URL)
	t.Setenv("OPENAI_API_KEY", "test-key")
	t.Setenv("OPENAI_MODEL", "gpt-4o")

	var out bytes.Buffer
	code := RunArgs([]string{"--dir", workDir, "--plan", "-p", "explore project"}, strings.NewReader(""), &out)
	if code != 0 {
		t.Fatalf("RunArgs --plan returned %d, out:\n%s", code, out.String())
	}
	if _, err := os.Stat(filepath.Join(workDir, "blocked.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("write_file should have been blocked in --plan mode, stat err=%v", err)
	}
	gotContent, err := os.ReadFile(existingFile)
	if err != nil || string(gotContent) != initialContent {
		t.Fatalf("edit_file should have been blocked in --plan mode, content=%q err=%v", string(gotContent), err)
	}
	joined := strings.Join(toolResults, "\n")
	if !strings.Contains(joined, "c1:error: denied") || !strings.Contains(joined, "c2:error: denied") {
		t.Fatalf("expected c1 and c2 to be denied by plan policy, got:\n%s", joined)
	}
	if !strings.Contains(joined, `"exit":0`) {
		t.Fatalf("expected read-only command to succeed in --plan mode, got:\n%s", joined)
	}
	if hasRg && !strings.Contains(joined, "c4:") {
		t.Fatalf("expected rg command c4 to run in --plan mode, got:\n%s", joined)
	}
}

func TestRunArgsJSONRequiresPromptAndStreamsRedactedNDJSON(t *testing.T) {
	setTestConfigDir(t)
	var out bytes.Buffer
	code := RunArgs([]string{"--json"}, strings.NewReader(""), &out)
	if code != 2 || !strings.Contains(out.String(), "--json requires --prompt") {
		t.Fatalf("expected exit 2 and '--json requires --prompt', got code=%d out=%q", code, out.String())
	}

	const secretKey = "sk-super-secret-value-999"
	workDir := t.TempDir()
	// Write a file containing the secret to ensure tool_result event redaction scrubs it from JSON output.
	if err := os.WriteFile(filepath.Join(workDir, "note.txt"), []byte("token="+secretKey), 0600); err != nil {
		t.Fatal(err)
	}

	step := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		step++
		w.Header().Set("Content-Type", "application/json")
		if step == 1 {
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"note.txt\"}"}}]}}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15,"prompt_tokens_details":{"cached_tokens":4}}}`)
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"all clear"}}],"usage":{"prompt_tokens":20,"completion_tokens":8,"total_tokens":28,"completion_tokens_details":{"reasoning_tokens":3}}}`)
	}))
	defer srv.Close()

	t.Setenv("OPENAI_BASE_URL", srv.URL)
	t.Setenv("OPENAI_API_KEY", secretKey)
	t.Setenv("OPENAI_MODEL", "gpt-4o")

	out.Reset()
	code = RunArgs([]string{"--dir", workDir, "--json", "-p", "inspect note.txt"}, strings.NewReader(""), &out)
	if code != 0 {
		t.Fatalf("RunArgs --json returned %d, out:\n%s", code, out.String())
	}
	raw := out.String()
	if strings.Contains(raw, secretKey) {
		t.Fatalf("secret leaked in --json output:\n%s", raw)
	}
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	if len(lines) < 4 {
		t.Fatalf("expected multiple NDJSON event lines, got %d:\n%s", len(lines), raw)
	}
	var events []event.Event
	var sawRedactedTool bool
	var sumCached, sumReasoning int
	for i, line := range lines {
		var ev event.Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("line %d is not valid JSON (%v): %q", i, err, line)
		}
		if ev.Version != event.SchemaVersion {
			t.Fatalf("line %d version=%d, want %d", i, ev.Version, event.SchemaVersion)
		}
		if ev.Kind == event.ToolResult && strings.Contains(ev.Text, event.RedactedPlaceholder) {
			sawRedactedTool = true
		}
		if ev.Kind == event.UsageReported {
			sumCached += ev.Usage.CachedTokens
			sumReasoning += ev.Usage.ReasoningTokens
		}
		events = append(events, ev)
	}
	if events[0].Kind != event.RunStarted {
		t.Fatalf("first event = %s, want %s", events[0].Kind, event.RunStarted)
	}
	last := events[len(events)-1]
	if last.Kind != event.RunFinished || last.Status != event.Completed || last.Text != "all clear" {
		t.Fatalf("unexpected final event: %+v", last)
	}
	if sumCached != 4 || sumReasoning != 3 || last.Usage.TotalTokens != 43 {
		t.Fatalf("expected cached=4 reasoning=3 total=43, got cached=%d reasoning=%d final=%+v", sumCached, sumReasoning, last.Usage)
	}
	if !sawRedactedTool {
		t.Fatalf("expected redacted placeholder in tool_result event:\n%s", raw)
	}
}

func TestRunArgsReasoningFlagAndContextWindowAutoSizing(t *testing.T) {
	setTestConfigDir(t)
	var out bytes.Buffer
	if code := RunArgs([]string{"--reasoning", "invalid-mode", "-p", "hi"}, strings.NewReader(""), &out); code != 2 {
		t.Fatalf("expected exit 2 for invalid --reasoning, got %d (%q)", code, out.String())
	}

	var gotEffort string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload struct {
			ReasoningEffort string `json:"reasoning_effort"`
		}
		_ = json.Unmarshal(body, &payload)
		gotEffort = payload.ReasoningEffort
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"reasoned"}}]}`)
	}))
	defer srv.Close()

	t.Setenv("OPENAI_BASE_URL", srv.URL)
	t.Setenv("OPENAI_API_KEY", "test-key")
	t.Setenv("OPENAI_MODEL", "")
	t.Setenv("EAGENT_WINDOW", "")

	out.Reset()
	code := RunArgs([]string{"--dir", t.TempDir(), "--model", "gpt-5-mini", "--reasoning", "high", "--json", "-p", "think"}, strings.NewReader(""), &out)
	if code != 0 {
		t.Fatalf("RunArgs returned %d, out:\n%s", code, out.String())
	}
	if gotEffort != "high" {
		t.Fatalf("server saw reasoning_effort=%q, want %q", gotEffort, "high")
	}
	// Verify BudgetEstimated event reports auto-sized 256000 window for gpt-5-mini.
	var sawWindow int
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var ev event.Event
		if json.Unmarshal([]byte(line), &ev) == nil && ev.Kind == event.BudgetEstimated {
			sawWindow = ev.Window
		}
	}
	if want := model.DefaultWindow("gpt-5-mini"); sawWindow != want {
		t.Fatalf("BudgetEstimated window = %d, want %d", sawWindow, want)
	}
}

func TestRuntimeCommandsPlanBuildModelAndCommandTemplates(t *testing.T) {
	setTestConfigDir(t)
	isolateDiscovery(t)
	workDir := t.TempDir()
	cmdDir := filepath.Join(workDir, ".agents", "commands")
	if err := os.MkdirAll(cmdDir, 0755); err != nil {
		t.Fatal(err)
	}
	tmplContent := "---\ndescription: 代码审查模板\n---\n请审查目标文件: $ARGUMENTS\n"
	if err := os.WriteFile(filepath.Join(cmdDir, "review.md"), []byte(tmplContent), 0600); err != nil {
		t.Fatal(err)
	}

	var seenModels []string
	var seenUserPrompts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/models" {
			fmt.Fprint(w, `{"data":[{"id":"test-model"}]}`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		seenModels = append(seenModels, req.Model)
		for i := len(req.Messages) - 1; i >= 0; i-- {
			if req.Messages[i].Role == "user" {
				seenUserPrompts = append(seenUserPrompts, req.Messages[i].Content)
				break
			}
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"template executed"}}]}`)
	}))
	defer srv.Close()

	t.Setenv("OPENAI_BASE_URL", srv.URL)
	t.Setenv("OPENAI_API_KEY", "test-key")
	t.Setenv("OPENAI_MODEL", "deepseek-chat")
	t.Setenv("EAGENT_WINDOW", "")

	// Test console session: /help lists /review, /plan, /build, /model switches model, /review expands template.
	script := strings.Join([]string{
		"/help",
		"/plan",
		"/build",
		"/model",
		"/model claude-sonnet-4",
		"/review pkg/auth.go",
		"/exit",
		"",
	}, "\n")
	var out bytes.Buffer
	code := RunArgs([]string{"--dir", workDir, "--plain", "--allow-readonly"}, strings.NewReader(script), &out)
	if code != 0 {
		t.Fatalf("RunArgs console returned %d, out:\n%s", code, out.String())
	}
	gotOut := out.String()
	for _, want := range []string{
		"/review",
		"mode: plan (read-only)",
		"mode: build",
		"model: deepseek-chat",
		"model: claude-sonnet-4",
		"Model: template executed",
	} {
		if !strings.Contains(gotOut, want) {
			t.Fatalf("console output missing %q:\n%s", want, gotOut)
		}
	}
	if len(seenModels) != 1 || seenModels[0] != "claude-sonnet-4" {
		t.Fatalf("expected switched model claude-sonnet-4, got %v", seenModels)
	}
	if len(seenUserPrompts) != 1 || seenUserPrompts[0] != "请审查目标文件: pkg/auth.go" {
		t.Fatalf("expected expanded template prompt, got %v", seenUserPrompts)
	}

	// Verify direct localWithConfig policy restoration and window update.
	a := sdk.NewAt(workDir)
	roPol := policy.NewPolicy(policy.ReadOnlyCommandsRule())
	cfg := &runtimeConfig{buildPolicy: roPol, useStream: true}
	if got := localWithConfig(a, cfg, "/plan"); got != "mode: plan (read-only)" {
		t.Fatalf("/plan = %q", got)
	}
	if a.Policy.Evaluate(policy.Request{Tool: "write_file"}) != policy.RuleDeny {
		t.Fatal("expected /plan to deny write_file")
	}
	if got := localWithConfig(a, cfg, "/build"); got != "mode: build" || a.Policy != roPol {
		t.Fatalf("expected /build to restore buildPolicy, got %q", got)
	}
	if got := localWithConfig(a, cfg, "/model gpt-5"); got != "model: gpt-5" {
		t.Fatalf("/model gpt-5 = %q", got)
	}
	if a.Window != model.DefaultWindow("gpt-5") || a.Stream == nil {
		t.Fatalf("expected Window=%d and non-nil Stream after /model, got Window=%d Stream=%v", model.DefaultWindow("gpt-5"), a.Window, a.Stream != nil)
	}
}

func TestHelperMCPServer(t *testing.T) {
	if os.Getenv("EAGENT_TEST_MCP_HELPER") != "1" {
		return
	}
	scan := bufio.NewScanner(os.Stdin)
	for scan.Scan() {
		var msg struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		if json.Unmarshal(scan.Bytes(), &msg) != nil {
			continue
		}
		switch msg.Method {
		case "initialize":
			resp, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": map[string]any{
					"protocolVersion": "2024-11-05",
					"capabilities":    map[string]any{},
					"serverInfo":      map[string]any{"name": "mock", "version": "1"},
				},
			})
			os.Stdout.Write(append(resp, '\n'))
		case "tools/list":
			resp, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result": map[string]any{
					"tools": []map[string]any{
						{
							"name":        "ping",
							"description": "mock ping tool",
							"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
						},
					},
				},
			})
			os.Stdout.Write(append(resp, '\n'))
		case "tools/call":
			resp, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result":  map[string]any{"pong": true},
			})
			os.Stdout.Write(append(resp, '\n'))
		}
	}
	os.Exit(0)
}

func TestRunArgsProjectMCPJsonAndReadSkillTool(t *testing.T) {
	setTestConfigDir(t)
	workDir := t.TempDir()

	// Create a project skill to test on-demand read_skill registration.
	skillDir := filepath.Join(workDir, ".agents", "skills", "deploy-guide")
	if err := os.MkdirAll(skillDir, 0755); err != nil {
		t.Fatal(err)
	}
	skillContent := "---\nname: deploy-guide\ndescription: Deployment steps\n---\nRun ./deploy.sh --dry-run first.\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skillContent), 0600); err != nil {
		t.Fatal(err)
	}

	// Create .mcp.json pointing to TestHelperMCPServer in this test binary.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	mcpCfg, err := json.Marshal(map[string]any{
		"mcpServers": map[string]any{
			"demo": map[string]any{
				"command": exe,
				"args":    []string{"-test.run=^TestHelperMCPServer$"},
				"env":     map[string]string{"EAGENT_TEST_MCP_HELPER": "1"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, ".mcp.json"), mcpCfg, 0600); err != nil {
		t.Fatal(err)
	}

	var sawMCPDef, sawReadSkillDef bool
	var skillResult string
	step := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		step++
		w.Header().Set("Content-Type", "application/json")
		if step == 1 {
			s := string(body)
			if strings.Contains(s, `"demo__ping"`) {
				sawMCPDef = true
			}
			if strings.Contains(s, `"read_skill"`) {
				sawReadSkillDef = true
			}
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"s1","type":"function","function":{"name":"read_skill","arguments":"{\"name\":\"deploy-guide\"}"}}]}}]}`)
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
				skillResult = m.Content
			}
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"loaded skill and mcp"}}]}`)
	}))
	defer srv.Close()

	t.Setenv("OPENAI_BASE_URL", srv.URL)
	t.Setenv("OPENAI_API_KEY", "test-key")
	t.Setenv("OPENAI_MODEL", "gpt-4o")

	var out bytes.Buffer
	if code := RunArgs([]string{"--dir", workDir, "--plain"}, strings.NewReader("/trust on\n/exit\n"), &out); code != 0 || !strings.Contains(out.String(), "已跳过 .mcp.json") {
		t.Fatalf("untrusted startup: %s", out.String())
	}
	code := RunArgs([]string{"--dir", workDir, "-p", "check tools"}, strings.NewReader(""), &out)
	if code != 0 {
		t.Fatalf("RunArgs returned %d, out:\n%s", code, out.String())
	}
	if !sawMCPDef {
		t.Fatal("expected demo__ping from project .mcp.json in model tool definitions")
	}
	if !sawReadSkillDef {
		t.Fatal("expected read_skill in model tool definitions")
	}
	if !strings.Contains(skillResult, "Run ./deploy.sh --dry-run first.") {
		t.Fatalf("unexpected read_skill result: %q", skillResult)
	}
}

func TestRunArgsInlineFlagAndRedirectedFallback(t *testing.T) {
	setTestConfigDir(t)
	var out bytes.Buffer
	if code := RunArgs([]string{"--help"}, strings.NewReader(""), &out); code != 0 || !strings.Contains(out.String(), "-inline") {
		t.Fatalf("expected -inline in --help output, code=%d out=%q", code, out.String())
	}

	out.Reset()
	t.Setenv("EAGENT_INLINE", "1")
	code := RunArgs([]string{"--dir", t.TempDir(), "--inline"}, strings.NewReader("/help\n/exit\n"), &out)
	if code != 0 {
		t.Fatalf("expected redirected --inline session to stay in line mode and exit 0, got %d (out=%q)", code, out.String())
	}
	if !strings.Contains(out.String(), "/plan") || strings.Contains(out.String(), "\x1b[?1049h") {
		t.Fatalf("expected plain line output without alt-screen escape, got:\n%s", out.String())
	}
}
