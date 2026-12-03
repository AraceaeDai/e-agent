package agent

import (
	"context"
	"errors"
	"testing"
)

func TestDiscover(t *testing.T) {
	r := Registry{}
	n := 0
	e := discover(context.Background(), r, "demo", func(_ context.Context, m string, p Args) (Args, error) {
		if m == "tools/list" {
			return Args{"tools": []any{Args{"name": "lookup", "inputSchema": schema("")}}}, nil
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
