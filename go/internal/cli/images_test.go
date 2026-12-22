package cli

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImageInputs(t *testing.T) {
	setTestConfigDir(t)
	root := t.TempDir()
	const png = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	data, _ := base64.StdEncoding.DecodeString(png)
	if err := os.WriteFile(filepath.Join(root, "shot.png"), data, 0600); err != nil {
		t.Fatal(err)
	}
	commands := filepath.Join(root, ".agents", "commands")
	if err := os.MkdirAll(commands, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(commands, "compare.md"), []byte("look @missing.png $ARGUMENTS"), 0600); err != nil {
		t.Fatal(err)
	}
	requests := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests <- string(body)
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"saw it"}}]}`)
	}))
	defer srv.Close()
	t.Setenv("OPENAI_API_KEY", "offline")
	t.Setenv("OPENAI_BASE_URL", srv.URL)
	t.Setenv("EAGENT_STREAM", "")
	t.Setenv("EAGENT_MCP", "")
	for _, tc := range []struct {
		args  []string
		input string
		n     int
	}{
		{[]string{"--json", "-p", "look", "--image", "shot.png", "-i", "shot.png"}, "", 2},
		{[]string{"--image", "shot.png"}, "", 1},
		{[]string{"-p", "/compare"}, "", 0},
		{[]string{"--plain"}, "/compare @shot.png\n/exit\n", 1},
		{[]string{"--plain"}, "look @shot.png\n/exit\n", 1},
	} {
		var out bytes.Buffer
		args := append([]string{"--provider", "openai", "--model", "vision-test", "--dir", root}, tc.args...)
		if code := RunArgs(args, strings.NewReader(tc.input), &out); code != 0 || !strings.Contains(out.String(), "saw it") || strings.Contains(out.String(), png) {
			t.Fatal(code, out.String())
		}
		select {
		case body := <-requests:
			if (tc.n == 0 || strings.HasPrefix(tc.input, "/compare")) && !strings.Contains(body, "@missing.png") {
				t.Fatal("template not expanded")
			}
			if strings.Count(body, "data:image/png;base64,"+png) != tc.n {
				t.Fatalf("missing image in %v", tc.args)
			}
		default:
			t.Fatal("no request")
		}
	}
}
