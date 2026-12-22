package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/internal/fileio"
	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
)

func TestSessionCost(t *testing.T) {
	cfg := setTestConfigDir(t)
	root := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil || bytes.Contains(data, []byte("estimated_usd")) || bytes.Contains(data, []byte("priced_requests")) {
			t.Errorf("local accounting in request or unreadable body: %v", err)
		}
		const usage = `"usage":{"prompt_tokens":1000,"completion_tokens":100,"total_tokens":1100,"prompt_cache_hit_tokens":800,"completion_tokens_details":{"reasoning_tokens":75}}`
		if bytes.Contains(data, []byte(`"stream":true`)) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: {\"choices\":[],%s}\n\ndata: [DONE]\n\n", usage)
			return
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}],%s}`, usage)
	}))
	defer srv.Close()
	t.Setenv("OPENAI_BASE_URL", srv.URL)
	t.Setenv("OPENAI_API_KEY", "offline-key")
	t.Setenv("EAGENT_PROVIDER", "openai")
	t.Setenv("EAGENT_STREAM", "0")
	t.Setenv("EAGENT_STREAM_USAGE", "1")
	t.Setenv("EAGENT_PRICING", `{"openai/demo":{"input":1,"cached":0.25,"output":2}}`)
	run := func(in string, args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if code := RunArgs(append([]string{"--dir", root, "--plain"}, args...), strings.NewReader(in), &out); code != 0 {
			t.Fatalf("code %d: %s", code, out.String())
		}
		return out.String()
	}
	out := run("/thinking high\nfirst\n/model gpt-5.4\n/thinking low\nsecond\n/model unknown\nthird\n/cost\n/exit\n", "--model", "demo")
	for _, want := range []string{"cost ≈$0.000600", "openai/demo  ≈$0.000600", "openai/gpt-5.4  ≈$0.002200", "openai/unknown  未计价", "≈$0.002800 (部分)", "1 次未计价", "缓存命中 800", "推理 75"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %s in %s", want, out)
		}
	}
	sessions, err := session.ListSummaries(filepath.Join(cfg, "eagent", fileio.Hash(root)), root)
	if err != nil || len(sessions) != 1 {
		t.Fatal(sessions, err)
	}
	t.Setenv("EAGENT_PRICING", `{"openai/demo":{"input":2,"output":1}}`)
	out = run("/cost\n/new\n/cost\n/exit\n", "--resume", sessions[0].ID)
	if !strings.Contains(out, "≈$0.002800 (部分)") || !strings.Contains(out, "暂无用量记录") {
		t.Fatal(out)
	}
	out = run("", "--model", "demo", "--stream", "-p", "test", "--json")
	var request, finished sdk.Usage
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		var e sdk.Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(line, err)
		}
		switch e.Kind {
		case sdk.UsageReported:
			request = e.Usage
		case sdk.RunFinished:
			finished = e.Usage
		}
	}
	if request.Model != "openai/demo" || request.Cost != (sdk.Cost{USD: 0.0021, Priced: 1}) || finished.Cost != request.Cost {
		t.Fatal(out)
	}
}
