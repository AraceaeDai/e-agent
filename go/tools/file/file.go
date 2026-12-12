package file

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/AraceaeDai/e-agent/go/internal/wirefmt"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
	"github.com/AraceaeDai/e-agent/go/sdk/workspace"
)

func Register(r tool.Registry, ws workspace.Workspace) {
	add := func(n, desc string, s tool.Args, risk bool, fn func(context.Context, tool.Args) (string, error)) {
		r.Add(n, tool.Tool{Source: ws.Source(), Description: desc, Schema: s, Risk: risk, Run: fn})
	}
	add("search", "Search workspace files by literal text or regex", tool.Schema("query:string path?:string regex?:boolean"), false, func(ctx context.Context, p tool.Args) (string, error) {
		query := p["query"].(string)
		pathFilter, _ := p["path"].(string)
		regex, _ := p["regex"].(bool)
		if as, ok := ws.(workspace.AdvancedSearcher); ok {
			return as.SearchOptions(ctx, workspace.SearchOptions{
				Query: query,
				Path:  pathFilter,
				Regex: regex,
			})
		}
		if pathFilter != "" || regex {
			return "", errors.New("workspace does not support path or regex search options")
		}
		return ws.Search(ctx, query)
	})
	add("read_file", "Read numbered lines and full version", tool.Schema("path:string start_line?:integer end_line?:integer"), false, func(_ context.Context, p tool.Args) (string, error) {
		s, e := ws.Read(p["path"].(string))
		if e != nil {
			return "", e
		}
		ls := strings.Split(s, "\n")
		lo, hi := 1, len(ls)
		if v, ok := optInt(p, "start_line"); ok {
			lo = v
		}
		if v, ok := optInt(p, "end_line"); ok {
			hi = v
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
		Run: func(_ context.Context, p tool.Args) (string, error) {
			diff, err := edit(p, true)
			if err != nil {
				return "", err
			}
			if updated, rerr := ws.Read(p["path"].(string)); rerr == nil {
				return wirefmt.Clip(fmt.Sprintf("version %s\n%s", workspace.Version(updated), diff)), nil
			}
			return diff, nil
		},
	})
	if w, ok := ws.(workspace.Writer); ok {
		writeFile := func(p tool.Args, write bool) (string, error) {
			return w.Write(p["path"].(string), p["content"].(string), write)
		}
		r.Add("write_file", tool.Tool{
			Source: ws.Source(), Description: "Create or overwrite a file in workspace",
			Schema: tool.Schema("path:string content:string"), Risk: true,
			Preview: func(p tool.Args) (string, error) { return writeFile(p, false) },
			Run: func(_ context.Context, p tool.Args) (string, error) {
				diff, err := writeFile(p, true)
				if err != nil {
					return "", err
				}
				return wirefmt.Clip(fmt.Sprintf("version %s\n%s", workspace.Version(p["content"].(string)), diff)), nil
			},
		})
	}
	if l, ok := ws.(workspace.Lister); ok {
		add("list_files", "List files and directories in workspace", tool.Schema("path?:string pattern?:string max_depth?:integer"), false, func(ctx context.Context, p tool.Args) (string, error) {
			subPath, _ := p["path"].(string)
			pattern, _ := p["pattern"].(string)
			maxDepth := 0
			if v, ok := optInt(p, "max_depth"); ok {
				if v < 0 {
					return "", errors.New("invalid max_depth")
				}
				maxDepth = v
			}
			return l.List(ctx, subPath, pattern, maxDepth)
		})
	}
}

func optInt(p tool.Args, key string) (int, bool) {
	switch v := p[key].(type) {
	case float64:
		return int(v), true
	case int:
		return v, true
	default:
		return 0, false
	}
}
