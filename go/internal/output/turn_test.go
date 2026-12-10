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
