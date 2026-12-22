// Package sdk assembles a general-purpose or coding agent with configurable models and workspaces.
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
type ContentPart = model.ContentPart
type Model = model.Model
type Stream = model.Stream
type Delta = model.Delta
type Usage = model.Usage
type Cost = model.Cost
type Message = model.Message
type Request = model.Request
type Tool = tool.Tool
type ToolOutputPayload = tool.Output
type Registry = tool.Registry
type Session = session.Session
type TrackedFile = session.TrackedFile
type Skill = skill.Skill
type SkillProvider = skill.Provider
type SliceSkillProvider = skill.SliceProvider
type Plugin = plugin.Plugin
type Event = event.Event
type EventKind = event.EventKind
type Status = event.Status
type Agent = rt.Agent
type PromptFunc = rt.PromptFunc
type Result = rt.Result
type SubagentConfig = rt.SubagentConfig
type BatchMapConfig = rt.BatchMapConfig
type BatchItemResult = rt.BatchItemResult
type Approve = policy.Approve
type Approver = policy.Approver
type ApprovalRequest = policy.Request
type ApprovalDecision = policy.Decision
type ApprovalPolicy = policy.Policy
type PolicyRule = policy.Rule
type PolicyEffect = policy.RuleEffect
type DenialError = policy.DenialError

const Completed = event.Completed
const Failed = event.Failed
const Cancelled = event.Cancelled
const LimitReached = event.LimitReached
const Yielded = event.Yielded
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
const RunYielded = event.RunYielded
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
var ErrNotYielded = rt.ErrNotYielded
var ErrWindow = model.ErrWindow
var ErrStepLimit = rt.ErrStepLimit
var ErrYield = rt.ErrYield
var ErrApprovalYield = policy.ErrYield
var ErrSubagentDepth = rt.ErrSubagentDepth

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
	if root != "" {
		skill.RegisterTool(r, root)
	}
	return rt.New(root, m, r)
}

// NewStateless constructs an Agent for remote/platform workers without reading
// any local workspace directory, binding tools to ws and skills to sp (optional).
func NewStateless(m Model, ws workspace.Workspace, sp SkillProvider) *Agent {
	r := Registry{}
	if ws != nil {
		RegisterWorkspace(r, ws)
	}
	if sp != nil {
		skill.RegisterProviderTool(r, sp)
	}
	a := rt.New("", m, r)
	a.SkillProvider = sp
	return a
}

func RegisterWorkspace(r Registry, ws workspace.Workspace) {
	file.Register(r, ws)
	shell.Register(r, ws)
}

func RegisterSkillProvider(r Registry, sp SkillProvider) {
	skill.RegisterProviderTool(r, sp)
}

func RegisterSubagentTools(a *Agent) error {
	if err := rt.RegisterSubagentTool(a); err != nil {
		return err
	}
	return rt.RegisterBatchMapTool(a)
}

// Schema builds a strict JSON Schema object from concise "field:type opt?:type" specs.
func Schema(fields string) Args { return tool.Schema(fields) }

// DenyWithReason returns a structured denial error whose reason is shown to the model.
func DenyWithReason(reason string) error { return policy.DenyWithReason(reason) }

// ValidToolName reports whether name satisfies ^[a-zA-Z0-9_-]{1,64}$.
func ValidToolName(name string) bool { return tool.ValidName(name) }

// WrapUntrusted wraps external untrusted tool text in <untrusted_data> boundaries.
func WrapUntrusted(source, text string) string { return tool.WrapUntrusted(source, text) }

// DefaultWindow returns a default context window size (in tokens) for a model name.
func DefaultWindow(modelName string) int { return model.DefaultWindow(modelName) }

// PlanModeRules returns policy rules suitable for read-only exploration and planning mode.
func PlanModeRules() []PolicyRule { return policy.PlanModeRules() }
