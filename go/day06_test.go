package agent

import (
	"context"
	"strings"
	"testing"
)

func TestLoop(t *testing.T) {
	a := New()
	a.Limit = 1
	a.Model = func(context.Context, Request) (Message, error) {
		return Message{Role: "assistant", Calls: []Call{call("x", "missing", "{}")}}, nil
	}
	if !strings.Contains(a.Ask(context.Background(), "go"), "limit") || a.History[2].ID != "x" {
		t.Fatal(a.History)
	}
}
