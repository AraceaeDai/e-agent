package agent

import (
	"context"
	"strings"
	"testing"
)

func longChat() *Agent {
	a := New()
	a.History = []Message{{Role: "user", Text: strings.Repeat("old", 600)}, {Role: "assistant", Text: "done"}, {Role: "user", Text: "recent"}}
	return a
}
func TestCompact(t *testing.T) {
	a := longChat()
	a.Model = func(context.Context, Request) (Message, error) { return Message{}, nil }
	if a.compact(context.Background()) == nil || a.Cut != 0 {
		t.Fatal()
	}
	a.Model = func(context.Context, Request) (Message, error) { return Message{Role: "assistant", Text: "brief"}, nil }
	if a.compact(context.Background()) != nil || len(a.History) != 3 || a.view(a.History)[1].Text != "recent" {
		t.Fatal()
	}
}
