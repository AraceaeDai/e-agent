package local

import (
	"path"
	"path/filepath"
	"strings"

	"github.com/AraceaeDai/e-agent/go/internal/fileio"
)

var defaultIgnoredDirs = map[string]struct{}{
	"node_modules": {},
	"vendor":       {},
	"dist":         {},
	"target":       {},
	"build":        {},
	"__pycache__":  {},
}

func isDefaultIgnoredDir(name string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	_, ok := defaultIgnoredDirs[name]
	return ok
}

type gitignoreRule struct {
	pattern  string
	negated  bool
	dirOnly  bool
	anchored bool
}

type gitignore struct {
	rules []gitignoreRule
}

func loadGitignore(root string) *gitignore {
	content, err := fileio.Read(root, ".gitignore")
	if err != nil {
		return &gitignore{}
	}
	return parseGitignore(content)
}

func parseGitignore(content string) *gitignore {
	g := &gitignore{}
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		line = strings.TrimRight(line, " \t")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		negated := false
		switch {
		case strings.HasPrefix(line, "!"):
			negated = true
			line = line[1:]
		case strings.HasPrefix(line, `\#`) || strings.HasPrefix(line, `\!`):
			line = line[1:]
		}
		if line == "" {
			continue
		}
		dirOnly := strings.HasSuffix(line, "/")
		line = strings.TrimRight(line, "/")
		if line == "" {
			continue
		}
		anchored := strings.HasPrefix(line, "/")
		line = strings.TrimLeft(line, "/")
		if line == "" {
			continue
		}
		if strings.Contains(line, "/") {
			anchored = true
		}
		g.rules = append(g.rules, gitignoreRule{
			pattern:  line,
			negated:  negated,
			dirOnly:  dirOnly,
			anchored: anchored,
		})
	}
	return g
}

// Match reports whether relSlash (slash-separated path relative to workspace root)
// is ignored by the loaded .gitignore rules.
func (g *gitignore) Match(relSlash string, isDir bool) bool {
	if g == nil || len(g.rules) == 0 {
		return false
	}
	relSlash = strings.TrimPrefix(relSlash, "./")
	if relSlash == "" || relSlash == "." {
		return false
	}
	base := path.Base(relSlash)
	ignored := false
	for _, r := range g.rules {
		if r.dirOnly && !isDir {
			continue
		}
		var matched bool
		if r.anchored {
			matched = matchPathGlob(r.pattern, relSlash)
		} else {
			matched = matchPathGlob(r.pattern, base)
		}
		if matched {
			ignored = !r.negated
		}
	}
	return ignored
}

func hasGlobMeta(s string) bool {
	return strings.ContainsAny(s, "*?[")
}

// matchFilePattern matches a user-supplied glob pattern against a slash-separated relative path.
// Patterns without '/' match against the basename; patterns with '/' match against the full relative path.
func matchFilePattern(pattern, relSlash string) bool {
	pat := filepath.ToSlash(strings.TrimSpace(pattern))
	pat = strings.TrimPrefix(pat, "./")
	if pat == "" {
		return true
	}
	relSlash = strings.TrimPrefix(relSlash, "./")
	if strings.Contains(pat, "/") {
		return matchPathGlob(pat, relSlash)
	}
	return matchPathGlob(pat, path.Base(relSlash))
}

// matchPathGlob matches slash-separated paths supporting *, ?, [...], and ** (zero or more segments).
func matchPathGlob(pattern, target string) bool {
	if pattern == "" {
		return target == ""
	}
	patSegs := strings.Split(pattern, "/")
	pathSegs := strings.Split(target, "/")
	cols := len(pathSegs) + 1
	memo := make([]int8, (len(patSegs)+1)*cols)

	var match func(pi, si int) bool
	match = func(pi, si int) bool {
		idx := pi*cols + si
		if memo[idx] != 0 {
			return memo[idx] == 1
		}
		var ok bool
		switch {
		case pi == len(patSegs) && si == len(pathSegs):
			ok = true
		case pi == len(patSegs):
			ok = false
		case patSegs[pi] == "**":
			ok = match(pi+1, si) || (si < len(pathSegs) && match(pi, si+1))
		case si < len(pathSegs):
			segPat := strings.ReplaceAll(patSegs[pi], "**", "*")
			m, err := path.Match(segPat, pathSegs[si])
			ok = err == nil && m && match(pi+1, si+1)
		}
		if ok {
			memo[idx] = 1
		} else {
			memo[idx] = -1
		}
		return ok
	}
	return match(0, 0)
}
