package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/providers/openai"
	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
)

func TestStreamToolTurn(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		wantCalls   int
	}{
		{"approve", "y\n", 1}, {"cancel", "/cancel\n", 0}, {"eof", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				if strings.Contains(string(body), `"role":"tool"`) {
					if strings.Contains(string(body), `"usage"`) {
						t.Error("local usage sent upstream")
					}
					fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"final answer"},"finish_reason":"stop"}]}

`)
				} else {
					fmt.Fprint(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"one","type":"function","function":{"name":"probe","arguments":"{"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"}"}}]},"finish_reason":"tool_calls"}]}

`)
				}
				fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":1,\"total_tokens\":3}}\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()
			t.Setenv("OPENAI_BASE_URL", server.URL)
			t.Setenv("OPENAI_MODEL", "test")
			t.Setenv("OPENAI_API_KEY", "offline-test-key")
			a := sdk.NewAt(t.TempDir())
			a.Stream = openai.Stream
			calls := 0
			a.Tools["probe"] = sdk.Tool{Schema: tool.Schema(""), Risk: true, Run: func(context.Context, sdk.Args) (string, error) { calls++; return "ok", nil }}
			var out bytes.Buffer
			repl(a, strings.NewReader("start\n"+tc.input), &out)
			if calls != tc.wantCalls || !strings.Contains(out.String(), "Approve?") || !strings.Contains(out.String(), "total 3") {
				t.Fatal(calls, out.String())
			}
			if tc.name == "cancel" {
				if !strings.Contains(out.String(), "canceled") {
					t.Fatal(out.String())
				}
			} else if strings.Count(out.String(), "final answer") != 1 {
				t.Fatal(out.String())
			}
		})
	}
}
