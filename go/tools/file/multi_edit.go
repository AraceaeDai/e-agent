package file

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/AraceaeDai/e-agent/go/internal/wirefmt"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
	"github.com/AraceaeDai/e-agent/go/sdk/workspace"
)

// All matches refer to the same original version. Never apply a partial batch.
func registerMultiEdit(r tool.Registry, ws workspace.Workspace) {
	schema := tool.Schema("path:string version:string edits:array")
	schema["properties"].(tool.Args)["edits"] = tool.Args{
		"type": "array", "items": tool.Schema("old:string new:string"), "minItems": 1, "maxItems": 100,
	}
	apply := func(ctx context.Context, p tool.Args, write bool) (string, error) {
		path, version := p["path"].(string), p["version"].(string)
		edits := p["edits"].([]any)
		if len(edits) == 0 || len(edits) > 100 {
			return "", errors.New("expected 1 to 100 edits")
		}
		original, err := workspace.ReadFile(ctx, ws, path)
		if err != nil {
			return "", err
		}
		if version != workspace.Version(original) {
			return "", errors.New("version conflict, reread")
		}
		type change struct {
			start, end int
			text       string
		}
		changes := make([]change, 0, len(edits))
		for i, raw := range edits {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			edit := raw.(tool.Args)
			old := edit["old"].(string)
			at := strings.Index(original, old)
			if old == "" || at < 0 || strings.Contains(original[at+1:], old) {
				return "", fmt.Errorf("edit %d must match exactly once in original file", i+1)
			}
			changes = append(changes, change{at, at + len(old), edit["new"].(string)})
		}
		sort.Slice(changes, func(i, j int) bool { return changes[i].start < changes[j].start })
		var result strings.Builder
		pos := 0
		for _, c := range changes {
			if c.start < pos {
				return "", errors.New("overlapping edits")
			}
			result.WriteString(original[pos:c.start])
			result.WriteString(c.text)
			pos = c.end
		}
		result.WriteString(original[pos:])
		updated := result.String()
		diff, err := workspace.WriteFile(ctx, ws, path, version, updated, write)
		if !write && err == nil && strings.HasSuffix(diff, " [truncated]") {
			return "", errors.New("multi_edit preview too large, split into smaller batches")
		}
		if err != nil || !write {
			return diff, err
		}
		return wirefmt.Clip("version " + workspace.Version(updated) + "\n" + diff), nil
	}
	_ = r.AddBuiltin("multi_edit", tool.Tool{
		Source: ws.Source(), Description: "Apply 1-100 non-overlapping exact replacements atomically in one file. Each old must match once in the original read_file version.",
		Schema: schema, Risk: true,
		Preview:        func(p tool.Args) (string, error) { return apply(context.Background(), p, false) },
		PreviewContext: func(ctx context.Context, p tool.Args) (string, error) { return apply(ctx, p, false) },
		Run:            func(ctx context.Context, p tool.Args) (string, error) { return apply(ctx, p, true) },
	})
}
