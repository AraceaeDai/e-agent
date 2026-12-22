package cli

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func isolateDiscovery(t *testing.T) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	for _, key := range []string{"OPENAI_API_KEY", "OPENAI_RESPONSES_API_KEY", "OPENAI_RESPONSES_BASE_URL", "ANTHROPIC_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY"} {
		t.Setenv(key, "")
	}
}

func TestPlainModelRefresh(t *testing.T) {
	setTestConfigDir(t)
	isolateDiscovery(t)
	t.Setenv("EAGENT_PROVIDER", "responses")
	t.Setenv("EAGENT_MCP", "")
	t.Setenv("EAGENT_PLUGIN", "")
	t.Setenv("OPENAI_RESPONSES_MODEL", "initial")
	t.Setenv("OPENAI_RESPONSES_API_KEY", "test-key")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.RequestURI != "/v1/models" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("wrong endpoint or key")
		}
		fmt.Fprintf(w, `{"data":[{"id":"remote-%d"}]}`, calls.Add(1))
	}))
	defer server.Close()
	t.Setenv("OPENAI_RESPONSES_BASE_URL", server.URL+"/v1")
	var out bytes.Buffer
	script := "/model\n/model\n/model --refresh\n/model responses/my-private-id\n/exit\n"
	code := RunArgs([]string{"--dir", t.TempDir(), "--plain"}, strings.NewReader(script), &out)
	got := out.String()
	if code != 0 || calls.Load() != 2 || strings.Count(got, "model: responses/initial") != 3 || strings.Count(got, "responses/remote-1") != 2 || !strings.Contains(got, "responses/remote-2") || !strings.Contains(got, "model: responses/my-private-id") {
		t.Fatal(code, got)
	}
}

func TestProviderSelection(t *testing.T) {
	setTestConfigDir(t)
	isolateDiscovery(t)
	t.Setenv("EAGENT_PROVIDER", "chatgpt")
	t.Setenv("CHATGPT_MODEL", "")
	t.Setenv("OPENAI_MODEL", "legacy")
	t.Setenv("EAGENT_MCP", "")
	t.Setenv("EAGENT_PLUGIN", "")
	var out bytes.Buffer
	script := "/model\n/model gpt-5.4\n/model gemini/example\n/model next\n/model openai/legacy\n/model other\n/login\n/exit\n"
	if RunArgs([]string{"--dir", t.TempDir(), "--plain", "--stream"}, strings.NewReader(script), &out) != 0 {
		t.Fatal(out.String())
	}
	for _, want := range []string{"model: chatgpt/auto", "model: chatgpt/gpt-5.4", "model: gemini/example", "model: gemini/next", "model: legacy", "model: other", "交互终端"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in %s", want, out.String())
		}
	}
	for _, args := range [][]string{{"--provider", "typo"}, {"--provider", "chatgpt", "--model", "responses/test"}, {"login", "--api-key"}, {"logout"}} {
		out.Reset()
		if RunArgs(args, strings.NewReader(""), &out) != 2 {
			t.Errorf("%v: %s", args, out.String())
		}
	}
}

func TestNativeSingleShot(t *testing.T) {
	setTestConfigDir(t)
	t.Setenv("EAGENT_MCP", "")
	t.Setenv("EAGENT_PLUGIN", "")
	t.Setenv("ANTHROPIC_API_KEY", "local-claude-secret")
	t.Setenv("OPENAI_API_KEY", "local-other-secret")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != "local-claude-secret" || r.Header.Get("Authorization") != "" {
			t.Error("wrong route or key")
		}
		for _, event := range []string{
			`{"type":"message_start","message":{}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok local-claude-secret local-other-secret"}}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"}}`,
			`{"type":"message_stop"}`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", event)
		}
	}))
	defer server.Close()
	t.Setenv("ANTHROPIC_BASE_URL", server.URL+"/v1")
	var out bytes.Buffer
	code := RunArgs([]string{"--dir", t.TempDir(), "--model", "anthropic/example", "-p", "hi", "--json", "--stream"}, strings.NewReader(""), &out)
	if code != 0 || strings.Contains(out.String(), "secret") || !strings.Contains(out.String(), "ok [redacted] [redacted]") {
		t.Fatalf("code %d %s", code, out.String())
	}
}
