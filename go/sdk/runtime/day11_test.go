package runtime

import (
	"context"
	"strings"
	"testing"

	"github.com/AraceaeDai/e-agent/go/internal/history"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
)

func testAgent(t *testing.T) *Agent { return New(t.TempDir(), nil, tool.Registry{"demo": {}}) }

func longChat(t *testing.T) *Agent {
	a := testAgent(t)
	a.History = []model.Message{{Role: "user", Text: strings.Repeat("old", 600)}, {Role: "assistant", Text: "done"}, {Role: "user", Text: "recent"}}
	return a
}

func TestCompact(t *testing.T) {
	a := longChat(t)
	a.Model = func(context.Context, model.Request) (model.Message, error) { return model.Message{}, nil }
	if a.Compact(context.Background()) == nil || a.Cut != 0 {
		t.Fatal()
	}
	a.Model = func(context.Context, model.Request) (model.Message, error) {
		return model.Message{Role: "assistant", Text: "brief"}, nil
	}
	if a.Compact(context.Background()) != nil || len(a.History) != 3 || history.View(&a.Session, a.History)[1].Text != "recent" {
		t.Fatal()
	}
}
