package output

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func TestStreamRetainsEvidence(t *testing.T) {
	var out bytes.Buffer
	turn := NewTurn(&out)
	turn.Event(event.Event{Kind: event.ModelDelta, Delta: model.Delta{Text: "answer"}})
	turn.Finish("answer", "FAILED: exit 1", true, errors.New("save failed"))
	s := out.String()
	if strings.Count(s, "answer") != 1 || !strings.Contains(s, "Unresolved command failure: FAILED: exit 1") || !strings.Contains(s, "save failed") {
		t.Fatal(s)
	}
}

func TestFormatToolArgs(t *testing.T) {
	cases := []struct {
		tool, args, want string
	}{
		{"read_file", `{"path":"go/main.go"}`, "go/main.go"},
		{"edit_file", `{"path":"a/b.go","old":"x","new":"y"}`, "a/b.go"},
		{"write_file", `{"path":"out.txt","content":"hi"}`, "out.txt"},
		{"list_files", `{"path":"go/","pattern":"*.go"}`, "go/ *.go"},
		{"list_files", `{"pattern":"*.md"}`, "*.md"},
		{"search", `{"query":"foo"}`, `"foo"`},
		{"search", `{"query":"foo","path":"go/"}`, `"foo" go/`},
		{"run_command", `{"argv":["go","test","./..."]}`, "go test ./..."},
		{"custom_tool", `{"url":"https://example.com"}`, "https://example.com"},
		{"probe", `{}`, ""},
		{"probe", `not-json`, ""},
		{"probe", "", ""},
	}
	for _, tc := range cases {
		if got := FormatToolArgs(tc.tool, tc.args); got != tc.want {
			t.Errorf("FormatToolArgs(%q, %q) = %q, want %q", tc.tool, tc.args, got, tc.want)
		}
	}
}

func TestTurnToolArgsAndOutput(t *testing.T) {
	var out bytes.Buffer
	turn := NewTurn(&out)
	turn.Event(event.Event{Kind: event.ToolRequested, CallID: "c1", Tool: "run_command", Arguments: `{"argv":["go","test","./..."]}`})
	turn.Event(event.Event{Kind: event.ToolOutput, CallID: "c1", Tool: "run_command", Text: "line1\n"})
	turn.Event(event.Event{Kind: event.ToolOutput, CallID: "c1", Tool: "run_command", Text: "partial"})
	turn.Event(event.Event{Kind: event.ToolResult, CallID: "c1", Tool: "run_command", Text: `{"exit":0}`})
	turn.Event(event.Event{Kind: event.ModelDelta, Delta: model.Delta{Text: "done"}})
	turn.Finish("done", "", false, nil)
	s := out.String()
	for _, want := range []string{"tool c1 run_command go test ./...\n", "line1\n", "partial\nc1 {\"exit\":0}\n", "Model: done\n"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q in output:\n%s", want, s)
		}
	}
}

func TestTurnUsageFormatting(t *testing.T) {
	cases := []struct {
		name  string
		usage model.Usage
		want  string
	}{
		{
			name:  "basic counts only",
			usage: model.Usage{InputTokens: 10, OutputTokens: 5, TotalTokens: 15},
			want:  "tokens: input 10, output 5, total 15\n",
		},
		{
			name:  "cached only",
			usage: model.Usage{InputTokens: 100, OutputTokens: 20, TotalTokens: 120, CachedTokens: 80},
			want:  "tokens: input 100, output 20, total 120 (cached 80)\n",
		},
		{
			name:  "reasoning only",
			usage: model.Usage{InputTokens: 50, OutputTokens: 60, TotalTokens: 110, ReasoningTokens: 40},
			want:  "tokens: input 50, output 60, total 110 (reasoning 40)\n",
		},
		{
			name:  "cached and reasoning",
			usage: model.Usage{InputTokens: 200, OutputTokens: 90, TotalTokens: 290, CachedTokens: 150, ReasoningTokens: 60},
			want:  "tokens: input 200, output 90, total 290 (cached 150, reasoning 60)\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			turn := NewTurn(&out)
			turn.Event(event.Event{Kind: event.UsageReported, Usage: tc.usage})
			if got := out.String(); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
