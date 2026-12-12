package runtime

import (
	"sync"

	"github.com/AraceaeDai/e-agent/go/extensions/plugin"
	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
)

// Agent owns one mutable session. Run and its control methods are safe to
// call concurrently. Configure the agent and access its history only when idle.
// Do not copy an Agent after first use.
type Agent struct {
	control controlState
	emitMu  sync.Mutex
	loopMu  sync.Mutex
	usage   model.Usage
	// Stream, when set, takes precedence over Model.
	Stream model.Stream
	// OnEvent receives progress synchronously.
	OnEvent         func(event.Event)
	runID           string
	sequence        int
	loopGuard       *policy.LoopDetector
	plugins         plugin.Set
	Window, Reserve int
	MaxRepeatCalls  int
	Model           model.Model
	session.Session
	Dir      string
	Tools    tool.Registry
	Approve  policy.Approve
	Approver policy.Approver
	Policy   *policy.Policy
	Limit    int
	Root     string
}

// New constructs an engine with caller-supplied model and tools.
func New(root string, m model.Model, r tool.Registry) *Agent {
	if r == nil {
		r = tool.Registry{}
	}
	return &Agent{
		Root:           root,
		Model:          m,
		Tools:          r,
		Window:         32768,
		Reserve:        2048,
		Limit:          20,
		MaxRepeatCalls: 3,
	}
}
