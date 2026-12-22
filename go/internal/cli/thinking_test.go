package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk"
)

func TestThinkingAcrossSessions(t *testing.T) {
	setTestConfigDir(t)
	t.Setenv("EAGENT_PRICING", "")
	t.Setenv("EAGENT_REASONING", "low")
	t.Setenv("EAGENT_MCP", "")
	t.Setenv("EAGENT_PLUGIN", "")
	t.Setenv("EAGENT_PROVIDER", "openai")
	t.Setenv("EAGENT_STREAM", "0")
	t.Setenv("OPENAI_MODEL", "gpt-5")
	t.Setenv("OPENAI_API_KEY", "test-key")
	received := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model  string
			Effort string `json:"reasoning_effort"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		received <- body.Model + "/" + body.Effort
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`)
	}))
	defer srv.Close()
	t.Setenv("OPENAI_BASE_URL", srv.URL)
	root := t.TempDir()
	run := func(script string, args ...string) string {
		t.Helper()
		var out bytes.Buffer
		args = append([]string{"--dir", root, "--plain"}, args...)
		if code := RunArgs(args, strings.NewReader(script), &out); code != 0 {
			t.Fatalf("%d: %s", code, out.String())
		}
		return out.String()
	}
	out := run("/thinking\n/thinking medium --save\nhello\n/reasoning high\n/thinking bogus\n/exit\n")
	if !strings.Contains(out, "推理强度 low") || !strings.Contains(out, "不支持") {
		t.Fatal(out)
	}
	sessions := run("/sessions\n/exit\n")
	id := strings.Fields(sessions)[1]
	run("", "--resume", id, "-p", "again")
	run("", "-p", "new")
	run("", "--resume", id, "--reasoning", "low", "-p", "override")
	for _, want := range []string{"gpt-5/medium", "gpt-5/high", "gpt-5/medium", "gpt-5/low"} {
		select {
		case got := <-received:
			if got != want {
				t.Fatalf("got %q want %q", got, want)
			}
		default:
			t.Fatal("missing request")
		}
	}
}

func TestLegacyResumeKeepsInjectedModel(t *testing.T) {
	a := sdk.NewAt(t.TempDir())
	a.Dir = t.TempDir()
	if err := a.NewSession(); err != nil {
		t.Fatal(err)
	}
	cfg := &runtimeConfig{}
	if got := localWithConfig(a, cfg, "/resume "+a.ID); !strings.HasPrefix(got, "resumed ") {
		t.Fatal(got)
	}
}
