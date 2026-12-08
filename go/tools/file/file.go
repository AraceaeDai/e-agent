package file

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"eagent/internal/wirefmt"
	"eagent/sdk/tool"
	"eagent/sdk/workspace"
)

func Register(r tool.Registry, ws workspace.Workspace) {
	add := func(n, desc string, s tool.Args, risk bool, fn func(context.Context, tool.Args) (string, error)) {
		r.Add(n, tool.Tool{Source: ws.Source(), Description: desc, Schema: s, Risk: risk, Run: fn})
	}
	add("search", "Literal text search", tool.Schema("query:string"), false, func(ctx context.Context, p tool.Args) (string, error) {
		return ws.Search(ctx, p["query"].(string))
	})
	add("read_file", "Read numbered lines and full version", tool.Schema("path:string start_line?:integer end_line?:integer"), false, func(_ context.Context, p tool.Args) (string, error) {
		s, e := ws.Read(p["path"].(string))
		if e != nil {
			return "", e
		}
		ls := strings.Split(s, "\n")
		lo, hi := 1, len(ls)
		if v, ok := p["start_line"].(float64); ok {
			lo = int(v)
		}
		if v, ok := p["end_line"].(float64); ok {
			hi = int(v)
		}
		if lo < 1 || hi < lo {
			return "", errors.New("invalid range")
		}
		var b strings.Builder
		fmt.Fprintln(&b, "version", workspace.Version(s))
		for j := lo; j <= min(hi, len(ls)); j++ {
			fmt.Fprintf(&b, "%d %s\n", j, ls[j-1])
		}
		return wirefmt.Clip(b.String()), nil
	})
	edit := func(p tool.Args, write bool) (string, error) {
		return ws.Edit(p["path"].(string), p["version"].(string), p["old"].(string), p["new"].(string), write)
	}
	r.Add("edit_file", tool.Tool{
		Source: ws.Source(), Description: "Replace one exact match using read_file version",
		Schema: tool.Schema("path:string version:string old:string new:string"), Risk: true,
		Preview: func(p tool.Args) (string, error) { return edit(p, false) },
		Run:     func(_ context.Context, p tool.Args) (string, error) { return edit(p, true) },
	})
}
