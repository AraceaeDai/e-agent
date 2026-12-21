package shell

import (
	"context"
	"errors"
	"time"

	"github.com/AraceaeDai/e-agent/go/sdk/tool"
	"github.com/AraceaeDai/e-agent/go/sdk/workspace"
)

func Register(r tool.Registry, ws workspace.Workspace) {
	var outputs outputCache
	_, options := ws.(workspace.OptionRunner)
	_, streaming := ws.(workspace.StreamRunner)
	if options || streaming {
		_ = r.AddBuiltin("read_output", tool.Tool{
			Source: ws.Source(), ReadOnly: true,
			Description: "Read cached run_command output by output_id. stream is stdout (default) or stderr. UTF-8 byte offset starts at 0. Follow next_offset until eof.",
			Schema:      tool.Schema("output_id:string stream?:string offset?:integer limit?:integer"),
			Run:         outputs.read,
		})
	}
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
		var capture commandCapture
		emitFn := func(stream, chunk string) {
			capture.append(stream, chunk)
			tool.EmitOutput(ctx, chunk)
		}
		var result string
		var err error
		if or, ok := ws.(workspace.OptionRunner); ok {
			result, err = or.RunWithOptions(ctx, args, workspace.CommandOptions{
				Workdir: workdir,
				Timeout: timeout,
			}, emitFn)
		} else if sr, ok := ws.(workspace.StreamRunner); ok {
			result, err = sr.RunStream(ctx, args, emitFn)
		} else {
			return ws.Run(ctx, args)
		}
		if err != nil || ctx.Err() != nil {
			return result, err
		}
		return outputs.save(tool.SessionID(ctx), result, &capture), nil
	}})
}
