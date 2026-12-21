package session

import (
	"cmp"
	"encoding/json"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

// TrackedFile describes the last successful observation of a workspace path.
// Version may be stale if something outside the file tools changed the file.
type TrackedFile struct {
	Path     string `json:"path"`
	Version  string `json:"version,omitempty"`
	Modified bool   `json:"modified"`
}

// TrackedFiles derives file state from paired results, including in old snapshots.
// Modified files come first, then read-only files, newest observation first.
func (s *Session) TrackedFiles() []TrackedFile {
	var calls []model.Call
	files := make(map[string]TrackedFile)
	last := make(map[string]int)
	for i, m := range s.History {
		if m.Role != "tool" {
			calls = m.Calls
			continue
		}
		if len(calls) == 0 || calls[0].ID != m.ID {
			continue
		}
		fn := calls[0].Fn
		calls = calls[1:]
		switch fn.Name {
		case "read_file", "edit_file", "multi_edit", "write_file":
		default:
			continue
		}
		line, _, _ := strings.Cut(m.Text, "\n")
		version, ok := strings.CutPrefix(line, "version ")
		// An edit can succeed but fail to read back its new version.
		if !ok {
			if fn.Name == "read_file" || !strings.HasPrefix(line, "--- ") {
				continue
			}
			version = ""
		}
		var args struct{ Path string }
		if json.Unmarshal([]byte(fn.Arguments), &args) != nil || args.Path == "" {
			continue
		}
		name := path.Clean(filepath.ToSlash(args.Path))
		files[name] = TrackedFile{Path: name, Version: version, Modified: fn.Name != "read_file" || files[name].Modified}
		last[name] = i
	}
	result := slices.Collect(maps.Values(files))
	slices.SortFunc(result, func(a, b TrackedFile) int {
		if a.Modified == b.Modified {
			return cmp.Compare(last[b.Path], last[a.Path])
		}
		if a.Modified {
			return -1
		}
		return 1
	})
	return result
}
