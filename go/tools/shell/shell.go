package shell

import (
	"context"
	"errors"
	"time"

	"github.com/AraceaeDai/e-agent/go/sdk/tool"
	"github.com/AraceaeDai/e-agent/go/sdk/workspace"
)

func Register(r tool.Registry, ws workspace.Workspace) {
	s := tool.Schema("")
	s["properties"] = tool.Args{
		"argv":        tool.Args{"type": "array", "items": tool.Args{"type": "string"}},
		"workdir":     tool.Args{"type": "string"},
		"timeout_sec": tool.Args{"type": "integer"},
	}
	s["required"] = []any{"argv"}
	_ = r.AddBuiltin("run_command", tool.Tool{Source: ws.Source(), Description: "Run argv in workspace", Schema: s, Risk: true, Run: func(ctx context.Context, p tool.Args) (string, error) {
		var args []string
		for _, v := range p["argv"].([]any) {
			args = append(args, v.(string))
		}
		workdir, _ := p["workdir"].(string)
		var timeout time.Duration
		if rawTimeout, exists := p["timeout_sec"]; exists && rawTimeout != nil {
			var sec int
			switch v := rawTimeout.(type) {
			case float64:
				sec = int(v)
			case int:
				sec = v
			case int64:
				sec = int(v)
			default:
				return "", errors.New("invalid timeout_sec")
			}
			if sec < 1 || sec > 600 {
				return "", errors.New("timeout_sec must be between 1 and 600")
			}
			timeout = time.Duration(sec) * time.Second
		}
		var emitFn func(string, string)
		if tool.OutputFunc(ctx) != nil {
			emitFn = func(_ string, chunk string) {
				tool.EmitOutput(ctx, chunk)
			}
		}
		if or, ok := ws.(workspace.OptionRunner); ok && (workdir != "" || timeout > 0 || emitFn != nil) {
			return or.RunWithOptions(ctx, args, workspace.CommandOptions{
				Workdir: workdir,
				Timeout: timeout,
			}, emitFn)
		}
		if sr, ok := ws.(workspace.StreamRunner); ok && emitFn != nil {
			return sr.RunStream(ctx, args, emitFn)
		}
		return ws.Run(ctx, args)
	}})
}
