package shell

import (
	"context"

	"eagent/sdk/tool"
	"eagent/sdk/workspace"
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
		return ws.Run(ctx, args)
	}})
}
