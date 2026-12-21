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
	addReadOnly := func(n, desc string, s tool.Args, fn func(context.Context, tool.Args) (string, error)) {
		_ = r.AddBuiltin(n, tool.Tool{
			Source:      ws.Source(),
			Description: desc,
			Schema:      s,
			Risk:        false,
			ReadOnly:    true,
			Run:         fn,
		})
	}
	addReadOnly("search", "Search workspace files by literal text or regex", tool.Schema("query:string path?:string regex?:boolean"), func(ctx context.Context, p tool.Args) (string, error) {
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
	addReadOnly("read_file", "Read numbered lines and full version", tool.Schema("path:string start_line?:integer end_line?:integer"), func(ctx context.Context, p tool.Args) (string, error) {
		s, e := workspace.ReadFile(ctx, ws, p["path"].(string))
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
	edit := func(ctx context.Context, p tool.Args, write bool) (string, error) {
		return workspace.EditFile(ctx, ws, p["path"].(string), p["version"].(string), p["old"].(string), p["new"].(string), write)
	}
	_ = r.AddBuiltin("edit_file", tool.Tool{
		Source: ws.Source(), Description: "Replace one exact match using read_file version",
		Schema:         tool.Schema("path:string version:string old:string new:string"),
		Risk:           true,
		Preview:        func(p tool.Args) (string, error) { return edit(context.Background(), p, false) },
		PreviewContext: func(ctx context.Context, p tool.Args) (string, error) { return edit(ctx, p, false) },
		Run: func(ctx context.Context, p tool.Args) (string, error) {
			diff, err := edit(ctx, p, true)
			if err != nil {
				return "", err
			}
			if updated, rerr := workspace.ReadFile(ctx, ws, p["path"].(string)); rerr == nil {
				return wirefmt.Clip(fmt.Sprintf("version %s\n%s", workspace.Version(updated), diff)), nil
			}
			return diff, nil
		},
	})
	_, hasWriter := ws.(workspace.Writer)
	_, hasVersionedWriter := ws.(workspace.VersionedWriter)
	if hasVersionedWriter {
		registerMultiEdit(r, ws)
	}
	if hasWriter || hasVersionedWriter {
		writeFile := func(ctx context.Context, p tool.Args, write bool) (string, error) {
			expectedVer, _ := p["expected_version"].(string)
			return workspace.WriteFile(ctx, ws, p["path"].(string), expectedVer, p["content"].(string), write)
		}
		_ = r.AddBuiltin("write_file", tool.Tool{
			Source: ws.Source(), Description: "Create or overwrite a file in workspace",
			Schema:         tool.Schema("path:string content:string expected_version?:string"),
			Risk:           true,
			Preview:        func(p tool.Args) (string, error) { return writeFile(context.Background(), p, false) },
			PreviewContext: func(ctx context.Context, p tool.Args) (string, error) { return writeFile(ctx, p, false) },
			Run: func(ctx context.Context, p tool.Args) (string, error) {
				diff, err := writeFile(ctx, p, true)
				if err != nil {
					return "", err
				}
				return wirefmt.Clip(fmt.Sprintf("version %s\n%s", workspace.Version(p["content"].(string)), diff)), nil
			},
		})
	}
	if l, ok := ws.(workspace.Lister); ok {
		addReadOnly("list_files", "List files and directories in workspace", tool.Schema("path?:string pattern?:string max_depth?:integer"), func(ctx context.Context, p tool.Args) (string, error) {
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
