package shell

import (
	"context"

	"github.com/AraceaeDai/e-agent/go/sdk/tool"
	"github.com/AraceaeDai/e-agent/go/sdk/workspace"
)

func Register(r tool.Registry, ws workspace.Workspace) {
	s := tool.Schema("")
	s["properties"] = tool.Args{"argv": tool.Args{"type": "array", "items": tool.Args{"type": "string"}}}
	s["required"] = []any{"argv"}
	r.Add("run_command", tool.Tool{Source: ws.Source(), Description: "Run argv in workspace", Schema: s, Risk: true, Run: func(ctx context.Context, p tool.Args) (string, error) {
		var args []string
		for _, v := range p["argv"].([]any) {
			args = append(args, v.(string))
		}
		if sr, ok := ws.(workspace.StreamRunner); ok && tool.OutputFunc(ctx) != nil {
			return sr.RunStream(ctx, args, func(_ string, chunk string) {
				tool.EmitOutput(ctx, chunk)
			})
		}
		return ws.Run(ctx, args)
	}})
}
