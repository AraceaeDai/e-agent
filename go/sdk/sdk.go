// Package sdk assembles a coding agent with configurable models and workspaces.
package sdk

import (
	"os"

	"github.com/AraceaeDai/e-agent/go/extensions/plugin"
	"github.com/AraceaeDai/e-agent/go/extensions/skill"
	"github.com/AraceaeDai/e-agent/go/providers/openai"
	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/policy"
	rt "github.com/AraceaeDai/e-agent/go/sdk/runtime"
	"github.com/AraceaeDai/e-agent/go/sdk/session"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
	"github.com/AraceaeDai/e-agent/go/sdk/workspace"
	"github.com/AraceaeDai/e-agent/go/tools/file"
	"github.com/AraceaeDai/e-agent/go/tools/shell"
	"github.com/AraceaeDai/e-agent/go/workspace/local"
)

type Args = model.Args
type Function = model.Function
type Call = model.Call
type Model = model.Model
type Stream = model.Stream
type Delta = model.Delta
type Usage = model.Usage
type Message = model.Message
type Request = model.Request
type Tool = tool.Tool
type Registry = tool.Registry
type Session = session.Session
type Skill = skill.Skill
type Plugin = plugin.Plugin
type Event = event.Event
type EventKind = event.EventKind
type Status = event.Status
type Agent = rt.Agent
type Result = rt.Result
type Approve = policy.Approve
type Approver = policy.Approver
type ApprovalRequest = policy.Request
type ApprovalDecision = policy.Decision
type ApprovalPolicy = policy.Policy
type PolicyRule = policy.Rule
type PolicyEffect = policy.RuleEffect

const Completed = event.Completed
const Failed = event.Failed
const Cancelled = event.Cancelled
const LimitReached = event.LimitReached
const ModelDelta = event.ModelDelta
const UsageReported = event.UsageReported
const InputAccepted = event.InputAccepted
const RunStarted = event.RunStarted
const BudgetEstimated = event.BudgetEstimated
const CompactRequested = event.CompactRequested
const ToolRequested = event.ToolRequested
const ToolOutput = event.ToolOutput
const ToolResult = event.ToolResult
const Warning = event.Warning
const RunFinished = event.RunFinished
const Deny = policy.Deny
const AllowOnce = policy.AllowOnce
const AllowSession = policy.AllowSession
const RuleAsk = policy.RuleAsk
const RuleAllow = policy.RuleAllow
const RuleDeny = policy.RuleDeny

var ErrBusy = rt.ErrBusy
var ErrNotRunning = rt.ErrNotRunning
var ErrPending = rt.ErrPending
var ErrWindow = model.ErrWindow
var ErrStepLimit = rt.ErrStepLimit

// New uses the current working directory.
func New() *Agent {
	d, _ := os.Getwd()
	return NewAt(d)
}

// NewAt uses the OpenAI-compatible provider and local file and command tools.
func NewAt(d string) *Agent { return NewWith(d, openai.Online, local.Dir(d)) }

// NewWith reads project instructions from root and binds tools to ws.
func NewWith(root string, m Model, ws workspace.Workspace) *Agent {
	r := Registry{}
	RegisterWorkspace(r, ws)
	skill.RegisterTool(r, root)
	return rt.New(root, m, r)
}

func RegisterWorkspace(r Registry, ws workspace.Workspace) {
	file.Register(r, ws)
	shell.Register(r, ws)
}

// DefaultWindow returns a default context window size (in tokens) for a model name.
func DefaultWindow(modelName string) int { return model.DefaultWindow(modelName) }

// PlanModeRules returns policy rules suitable for read-only exploration and planning mode.
func PlanModeRules() []PolicyRule { return policy.PlanModeRules() }
