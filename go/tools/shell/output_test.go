package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/internal/wirefmt"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
	"github.com/AraceaeDai/e-agent/go/workspace/local"
)

func TestOutputHelper(t *testing.T) {
	if os.Getenv("EAGENT_TEST_LONG_OUTPUT") != "yes" {
		return
	}
	fmt.Print(strings.Repeat("好", 6000) + "END")
	fmt.Fprint(os.Stderr, "warning")
	os.Exit(3)
}

func TestReadOutput(t *testing.T) {
	t.Setenv("EAGENT_TEST_LONG_OUTPUT", "yes")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r := tool.Registry{}
	Register(r, local.Dir(t.TempDir()))
	ctx := tool.WithSessionID(context.Background(), "one")
	result := r.Exec(ctx, model.Call{ID: "run", Fn: model.Function{Name: "run_command", Arguments: wirefmt.Encode(tool.Args{
		"argv": []string{exe, "-test.run=^TestOutputHelper$"},
	})}}, func(string) bool { return true })
	var response struct {
		Exit   int
		Stdout string
		ID     string `json:"output_id"`
	}
	if err := json.Unmarshal([]byte(result.Text), &response); err != nil || response.Exit != 3 || response.ID == "" || !strings.HasSuffix(response.Stdout, "[truncated]") {
		t.Fatal(err, response)
	}
	read := func(ctx context.Context, args tool.Args) string {
		args["output_id"] = response.ID
		return r.Exec(ctx, model.Call{ID: "read", Fn: model.Function{Name: "read_output", Arguments: wirefmt.Encode(args)}}, nil).Text
	}
	var got strings.Builder
	offset := 0
	for {
		var page struct {
			Text string
			Next int `json:"next_offset"`
			EOF  bool
		}
		raw := read(ctx, tool.Args{"offset": offset})
		if err := json.Unmarshal([]byte(raw), &page); err != nil || page.Next <= offset {
			t.Fatal(err, raw)
		}
		got.WriteString(page.Text)
		offset = page.Next
		if page.EOF {
			break
		}
	}
	if got.String() != strings.Repeat("好", 6000)+"END" || !strings.Contains(read(ctx, tool.Args{"stream": "stderr"}), "warning") {
		t.Fatal("incomplete output")
	}
	for _, p := range []tool.Args{{"offset": 1}, {"limit": 1}, {"limit": 16001}, {"offset": -1}, {"stream": "invalid"}} {
		if s := read(ctx, p); !strings.HasPrefix(s, "error:") {
			t.Fatal(s)
		}
	}
	if s := read(tool.WithSessionID(ctx, "other"), tool.Args{}); !strings.HasPrefix(s, "error:") {
		t.Fatal(s)
	}
}

func TestOutputBoundAndEviction(t *testing.T) {
	var cache outputCache
	var c commandCapture
	c.append("stdout", strings.Repeat("x", maxStream+40))
	reply := cache.save("", "{}", &c)
	var info map[string]any
	if err := json.Unmarshal([]byte(reply), &info); err != nil || info["stdout_capped"] != true || info["stdout_bytes"] != float64(maxStream) {
		t.Fatal(reply)
	}
	for range maxOutputs {
		cache.save("", "{}", &c)
	}
	if _, err := cache.read(context.Background(), tool.Args{"output_id": info["output_id"]}); err == nil {
		t.Fatal("expired output readable")
	}
}
