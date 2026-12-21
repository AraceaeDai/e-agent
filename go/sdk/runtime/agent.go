package runtime

import (
	"context"
	"sync"

	"github.com/AraceaeDai/e-agent/go/extensions/plugin"
	"github.com/AraceaeDai/e-agent/go/extensions/skill"
	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
)

// PromptFunc builds the system message for a turn without requiring a local workspace root.
type PromptFunc func(ctx context.Context, s *session.Session) (model.Message, error)

// Agent owns one mutable session. Run and its control methods are safe to
// call concurrently. Configure the agent and access its history only when idle.
// Do not copy an Agent after first use.
type Agent struct {
	control  controlState
	emitMu   sync.Mutex
	usageMu  sync.Mutex
	loopMu   sync.Mutex
	metaMu   sync.Mutex
	callMeta map[string]map[string]string
	usage    model.Usage
	// Stream, when set, takes precedence over Model.
	Stream model.Stream
	// CompactModel and CompactStream optionally route history summarization to a
	// cheaper, faster model (such as platform fast-compact) instead of the main model.
	CompactModel  model.Model
	CompactStream model.Stream
	// CompactKeepNote optionally appends critical caller state (such as platform
	// ReadTracker versions) to generated summaries so compaction never drops it.
	CompactKeepNote func(*session.Session) string
	// PruneRatio, when in (0, 1), proactively folds older verbose tool outputs once
	// estimated context usage crosses PruneRatio * Window. New defaults to 0.8.
	PruneRatio float64
	// SystemPrompt overrides the default local-disk prompt when PromptBuilder is nil.
	SystemPrompt string
	// PromptBuilder overrides system prompt construction completely when non-nil.
	PromptBuilder PromptFunc
	// SkillProvider supplies skills from memory or a database instead of local disk.
	SkillProvider skill.Provider
	// SaveHook receives portable JSON snapshot bytes at every checkpoint without
	// requiring a local Dir.
	SaveHook func([]byte) error
	// WrapUntrusted automatically wraps Untrusted tool outputs in <untrusted_data>
	// tags and marks the session Tainted for subsequent policy checks.
	WrapUntrusted bool
	// MaxSubagentDepth bounds nested subagent recursion (0 defaults to DefaultMaxSubagentDepth).
	MaxSubagentDepth int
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
		PruneRatio:     0.8,
		Limit:          20,
		MaxRepeatCalls: 3,
	}
}
