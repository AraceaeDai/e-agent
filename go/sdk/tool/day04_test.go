package tool

import (
	"context"
	"fmt"
	"testing"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func TestRegistry(t *testing.T) {
	r := Registry{}
	n := 0
	x := Tool{Schema: Schema("a:integer b:integer"), Risk: true, Run: func(_ context.Context, p Args) (string, error) {
		n++
		return fmt.Sprint(p["a"].(float64) + p["b"].(float64)), nil
	}}
	if r.Add("add", x) != nil || r.Add("add", x) == nil {
		t.Fatal()
	}
	for _, s := range []string{"{}", `{"a":2,"b":3}`} {
		r.Exec(context.Background(), call("1", "add", s), nil)
	}
	m := r.Exec(context.Background(), call("2", "add", `{"a":2,"b":3}`), yes)
	if n != 1 || m.Text != "5" || m.ID != "2" {
		t.Fatal(m, n)
	}
}

func yes(string) bool { return true }

func call(id, name, args string) model.Call {
	return model.Call{ID: id, Type: "function", Fn: model.Function{Name: name, Arguments: args}}
}
