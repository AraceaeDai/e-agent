package mcp

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
)

func TestDiscover(t *testing.T) {
	r := tool.Registry{}
	n := 0
	e := discover(context.Background(), r, "demo", func(_ context.Context, m string, p tool.Args) (tool.Args, error) {
		if m == "tools/list" {
			return tool.Args{"tools": []any{tool.Args{"name": "lookup", "inputSchema": tool.Schema("")}}}, nil
		}
		n++
		return nil, errors.New("disconnect")
	})
	if e != nil {
		t.Fatal(e)
	}
	c := call("x", "demo__lookup", "{}")
	r.Exec(context.Background(), c, nil)
	v := r.Exec(context.Background(), c, yes)
	if n != 1 || v.ID != "x" {
		t.Fatal(n, v)
	}
}

func TestWire(t *testing.T) {
	var w strings.Builder
	send := wire(&w, strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{}}\n"), func() {})
	if _, e := send(context.Background(), "tools/list", tool.Args{}); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(w.String(), "tools/list") {
		t.Fatal()
	}
}

func TestPagination(t *testing.T) {
	r := tool.Registry{}
	pages := 0
	e := discover(context.Background(), r, "demo", func(_ context.Context, _ string, p tool.Args) (tool.Args, error) {
		pages++
		if pages == 1 {
			return tool.Args{"tools": []any{}, "nextCursor": "two"}, nil
		}
		if p["cursor"] != "two" {
			t.Fatal(p)
		}
		return tool.Args{"tools": []any{tool.Args{"name": "late", "inputSchema": tool.Schema("")}}}, nil
	})
	if e != nil || pages != 2 || r["demo__late"].Run == nil {
		t.Fatal(e)
	}
}

func yes(string) bool { return true }

func call(id, name, args string) model.Call {
	return model.Call{ID: id, Type: "function", Fn: model.Function{Name: name, Arguments: args}}
}
