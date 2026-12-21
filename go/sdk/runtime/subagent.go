package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"

	"github.com/AraceaeDai/e-agent/go/sdk/event"
	"github.com/AraceaeDai/e-agent/go/sdk/model"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
)

// DefaultMaxSubagentDepth bounds nested subagent recursion when Agent.MaxSubagentDepth <= 0.
const DefaultMaxSubagentDepth = 2

// ErrSubagentDepth indicates that spawning another subagent would exceed MaxSubagentDepth.
var ErrSubagentDepth = errors.New("subagent depth limit reached")

type subagentDepthKey struct{}

// SubagentDepth returns the current nested subagent depth stored in ctx (0 for root).
func SubagentDepth(ctx context.Context) int {
	if ctx == nil {
		return 0
	}
	d, _ := ctx.Value(subagentDepthKey{}).(int)
	return d
}

// WithSubagentDepth returns a derived context carrying depth.
func WithSubagentDepth(ctx context.Context, depth int) context.Context {
	return context.WithValue(ctx, subagentDepthKey{}, depth)
}

// SubagentConfig configures one isolated child agent run spawned from a parent Agent.
type SubagentConfig struct {
	Input        string
	SystemPrompt string
	ParentCallID string
	AllowWrite   bool
	Tools        tool.Registry
	Model        model.Model
	Stream       model.Stream
	Limit        int
	Root         string
}

// BatchMapConfig configures bounded-concurrency fan-out execution over homogeneous items
// (such as extracting structured rows from 20+ PDFs in isolated short contexts).
type BatchMapConfig struct {
	Items        []string
	Instruction  string
	BuildPrompt  func(index int, item string) string
	SystemPrompt string
	ParentCallID string
	Concurrency  int
	Limit        int
	Tools        tool.Registry
	Model        model.Model
	Stream       model.Stream
}

// BatchItemResult captures the isolated outcome for one item in BatchMap.
type BatchItemResult struct {
	Index int         `json:"index"`
	Item  string      `json:"item"`
	Text  string      `json:"text"`
	Usage model.Usage `json:"usage"`
	Error string      `json:"error,omitempty"`
}

func (a *Agent) effectiveMaxSubagentDepth() int {
	if a.MaxSubagentDepth > 0 {
		return a.MaxSubagentDepth
	}
	return DefaultMaxSubagentDepth
}

// SpawnSubagent runs an isolated child agent in a fresh short context. By default
// only read-only tools are mounted, nested depth is capped at MaxSubagentDepth,
// token usage is rolled up into the parent Agent, taint propagates back if the
// child consumes untrusted data, and child step events bubble up with ParentCallID.
func (a *Agent) SpawnSubagent(ctx context.Context, cfg SubagentConfig) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	depth := SubagentDepth(ctx)
	maxDepth := a.effectiveMaxSubagentDepth()
	if depth >= maxDepth {
		return Result{Status: event.Failed}, ErrSubagentDepth
	}
	if strings.TrimSpace(cfg.Input) == "" {
		return Result{Status: event.Failed}, errors.New("subagent input is required")
	}

	var childTools tool.Registry
	switch {
	case cfg.Tools != nil:
		childTools = maps.Clone(cfg.Tools)
	case cfg.AllowWrite:
		childTools = maps.Clone(a.Tools)
	default:
		childTools = a.Tools.ReadOnlyClone()
	}
	if depth+1 >= maxDepth {
		delete(childTools, "spawn_subagent")
		delete(childTools, "batch_map")
	}

	root := cfg.Root
	if root == "" {
		root = a.Root
	}
	childModel := cfg.Model
	childStream := cfg.Stream
	if childModel == nil && childStream == nil {
		childModel = a.Model
		childStream = a.Stream
	}
	limit := cfg.Limit
	if limit <= 0 {
		limit = min(a.Limit, 12)
		if limit <= 0 {
			limit = 12
		}
	}
	sysPrompt := cfg.SystemPrompt
	if strings.TrimSpace(sysPrompt) == "" {
		sysPrompt = "Complete the assigned subtask accurately and concisely using available tools. Return only the requested findings or structured output."
	}

	child := &Agent{
		Root:             root,
		Model:            childModel,
		Stream:           childStream,
		CompactModel:     a.CompactModel,
		CompactStream:    a.CompactStream,
		SystemPrompt:     sysPrompt,
		SkillProvider:    a.SkillProvider,
		Tools:            childTools,
		Policy:           a.Policy,
		Approver:         a.Approver,
		Approve:          a.Approve,
		Window:           a.Window,
		Reserve:          a.Reserve,
		PruneRatio:       a.PruneRatio,
		Limit:            limit,
		MaxRepeatCalls:   a.MaxRepeatCalls,
		MaxSubagentDepth: maxDepth,
		WrapUntrusted:    a.WrapUntrusted,
	}
	a.loopMu.Lock()
	child.Tainted = a.Tainted
	a.loopMu.Unlock()

	parentCallID := cfg.ParentCallID
	child.OnEvent = func(ce event.Event) {
		switch ce.Kind {
		case event.UsageReported:
			a.addUsage(ce.Usage)
			ce.ParentCallID = parentCallID
			a.emit(ce)
		case event.ModelDelta, event.ToolRequested, event.ToolOutput, event.ToolResult, event.Warning, event.CompactRequested:
			ce.ParentCallID = parentCallID
			a.emit(ce)
		}
	}

	childCtx := WithSubagentDepth(ctx, depth+1)
	res, err := child.Run(childCtx, cfg.Input)
	if child.Tainted {
		a.loopMu.Lock()
		a.Tainted = true
		a.loopMu.Unlock()
	}
	return res, err
}

// BatchMap executes isolated short-context subagents over cfg.Items with bounded
// concurrency, keeping raw per-document transcripts out of the parent history and
// returning ordered results while rolling up all token usage and child events.
func (a *Agent) BatchMap(ctx context.Context, cfg BatchMapConfig) ([]BatchItemResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if SubagentDepth(ctx) >= a.effectiveMaxSubagentDepth() {
		return nil, ErrSubagentDepth
	}
	if len(cfg.Items) == 0 {
		return nil, nil
	}
	if cfg.BuildPrompt == nil && strings.TrimSpace(cfg.Instruction) == "" {
		return nil, errors.New("batch_map requires Instruction or BuildPrompt")
	}

	concurrency := cfg.Concurrency
	if concurrency <= 0 {
		concurrency = 4
	}
	if concurrency > len(cfg.Items) {
		concurrency = len(cfg.Items)
	}
	limit := cfg.Limit
	if limit <= 0 {
		limit = 8
	}
	sysPrompt := cfg.SystemPrompt
	if strings.TrimSpace(sysPrompt) == "" {
		sysPrompt = "Process the single provided item and return only concise structured output (such as a single JSON object) without surrounding commentary."
	}

	results := make([]BatchItemResult, len(cfg.Items))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup

	for i, item := range cfg.Items {
		if err := ctx.Err(); err != nil {
			for k := i; k < len(cfg.Items); k++ {
				results[k] = BatchItemResult{Index: k, Item: cfg.Items[k], Error: err.Error()}
			}
			break
		}
		wg.Add(1)
		idx := i
		val := item
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx] = BatchItemResult{Index: idx, Item: val, Error: ctx.Err().Error()}
				return
			}

			var promptText string
			if cfg.BuildPrompt != nil {
				promptText = cfg.BuildPrompt(idx, val)
			} else {
				promptText = fmt.Sprintf("%s\n\nItem [%d]:\n%s", strings.TrimSpace(cfg.Instruction), idx, val)
			}
			parentID := cfg.ParentCallID
			if parentID == "" {
				parentID = fmt.Sprintf("batch_%d", idx)
			}

			res, err := a.SpawnSubagent(ctx, SubagentConfig{
				Input:        promptText,
				SystemPrompt: sysPrompt,
				ParentCallID: parentID,
				AllowWrite:   false,
				Tools:        cfg.Tools,
				Model:        cfg.Model,
				Stream:       cfg.Stream,
				Limit:        limit,
			})
			entry := BatchItemResult{
				Index: idx,
				Item:  val,
				Text:  res.Text,
				Usage: res.Usage,
			}
			if err != nil {
				entry.Error = err.Error()
			}
			results[idx] = entry
		}()
	}
	wg.Wait()
	return results, ctx.Err()
}

// RegisterSubagentTool wires a read-only "spawn_subagent" built-in tool onto a.Tools.
func RegisterSubagentTool(a *Agent) error {
	if a == nil {
		return errors.New("nil agent")
	}
	if a.Tools == nil {
		a.Tools = tool.Registry{}
	}
	return a.Tools.AddBuiltin("spawn_subagent", tool.Tool{
		Source:      "runtime",
		Description: "Delegate a focused research or verification subtask to an isolated read-only subagent",
		Schema:      tool.Schema("prompt:string system_prompt?:string"),
		Risk:        false,
		ReadOnly:    true,
		Run: func(ctx context.Context, p tool.Args) (string, error) {
			promptText, _ := p["prompt"].(string)
			sysPrompt, _ := p["system_prompt"].(string)
			res, err := a.SpawnSubagent(ctx, SubagentConfig{
				Input:        promptText,
				SystemPrompt: sysPrompt,
			})
			if err != nil {
				return "", err
			}
			return res.Text, nil
		},
	})
}

// RegisterBatchMapTool wires a read-only "batch_map" built-in tool onto a.Tools
// for parallel extraction over homogeneous items (e.g. multiple PDFs or files).
func RegisterBatchMapTool(a *Agent) error {
	if a == nil {
		return errors.New("nil agent")
	}
	if a.Tools == nil {
		a.Tools = tool.Registry{}
	}
	s := tool.Schema("")
	s["properties"] = tool.Args{
		"instruction": tool.Args{"type": "string"},
		"items":       tool.Args{"type": "array", "items": tool.Args{"type": "string"}},
		"concurrency": tool.Args{"type": "integer"},
	}
	s["required"] = []any{"instruction", "items"}

	return a.Tools.AddBuiltin("batch_map", tool.Tool{
		Source:      "runtime",
		Description: "Process multiple homogeneous items in parallel isolated short contexts and return structured JSON results",
		Schema:      s,
		Risk:        false,
		ReadOnly:    true,
		Run: func(ctx context.Context, p tool.Args) (string, error) {
			instruction, _ := p["instruction"].(string)
			rawItems, _ := p["items"].([]any)
			items := make([]string, 0, len(rawItems))
			for _, it := range rawItems {
				if str, ok := it.(string); ok {
					items = append(items, str)
				}
			}
			concurrency := 4
			switch v := p["concurrency"].(type) {
			case float64:
				concurrency = int(v)
			case int:
				concurrency = v
			}
			out, err := a.BatchMap(ctx, BatchMapConfig{
				Items:       items,
				Instruction: instruction,
				Concurrency: concurrency,
			})
			if err != nil {
				return "", err
			}
			b, err := json.Marshal(out)
			if err != nil {
				return "", err
			}
			return string(b), nil
		},
	})
}
