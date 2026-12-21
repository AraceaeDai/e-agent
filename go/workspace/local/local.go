package local

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/AraceaeDai/e-agent/go/internal/fileio"
	"github.com/AraceaeDai/e-agent/go/internal/wirefmt"
	"github.com/AraceaeDai/e-agent/go/sdk/workspace"
)

type Dir string

var (
	_ workspace.Workspace        = Dir("")
	_ workspace.ContextFiles     = Dir("")
	_ workspace.StreamRunner     = Dir("")
	_ workspace.OptionRunner     = Dir("")
	_ workspace.Writer           = Dir("")
	_ workspace.VersionedWriter  = Dir("")
	_ workspace.Lister           = Dir("")
	_ workspace.AdvancedSearcher = Dir("")
)

func (d Dir) Source() string { return string(d) }

func (root Dir) Read(p string) (string, error) { return fileio.Read(string(root), p) }

func (root Dir) ReadContext(ctx context.Context, p string) (string, error) {
	if ctx != nil && ctx.Err() != nil {
		return "", ctx.Err()
	}
	return root.Read(p)
}

func (root Dir) Search(ctx context.Context, query string) (string, error) {
	return root.SearchOptions(ctx, workspace.SearchOptions{Query: query})
}

func (root Dir) SearchOptions(ctx context.Context, opts workspace.SearchOptions) (string, error) {
	d := string(root)
	var re *regexp.Regexp
	if opts.Regex {
		var err error
		re, err = regexp.Compile(opts.Query)
		if err != nil {
			return "", fmt.Errorf("invalid regex: %w", err)
		}
	}

	startDir := d
	fileGlob := ""
	singleFile := ""

	if scope := strings.TrimSpace(opts.Path); scope != "" {
		if hasGlobMeta(scope) {
			fileGlob = scope
		} else {
			clean := filepath.Clean(scope)
			if clean != "." {
				if !filepath.IsLocal(clean) {
					return "", errors.New("path escapes workspace root")
				}
				r, err := os.OpenRoot(d)
				if err != nil {
					return "", err
				}
				info, err := r.Stat(clean)
				r.Close()
				if err != nil {
					return "", err
				}
				if info.IsDir() {
					startDir = filepath.Join(d, clean)
				} else {
					singleFile = clean
				}
			}
		}
	}

	var b strings.Builder
	searchFile := func(rel string) bool {
		name := filepath.Base(rel)
		if strings.HasPrefix(strings.ToLower(name), ".env") {
			return false
		}
		s, err := fileio.Read(d, rel)
		if err != nil || strings.Contains(s, "\x00") {
			return false
		}
		relSlash := filepath.ToSlash(rel)
		for j, line := range strings.Split(s, "\n") {
			matched := false
			if re != nil {
				matched = re.MatchString(line)
			} else {
				matched = strings.Contains(line, opts.Query)
			}
			if matched {
				fmt.Fprintf(&b, "%s:%d:%s\n", relSlash, j+1, line)
				if b.Len() > 16000 {
					return true
				}
			}
		}
		return false
	}

	if singleFile != "" {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		searchFile(singleFile)
		return wirefmt.Clip(b.String()), nil
	}

	ignore := loadGitignore(d)
	err := filepath.WalkDir(startDir, func(path string, i fs.DirEntry, e error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if e != nil {
			if errors.Is(e, fs.ErrPermission) && path != startDir {
				return nil
			}
			if path == startDir {
				return e
			}
			return nil
		}
		rel, err := filepath.Rel(d, path)
		if err != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if i.IsDir() {
			if path != startDir {
				if isDefaultIgnoredDir(i.Name()) || ignore.Match(relSlash, true) {
					return fs.SkipDir
				}
			}
			return nil
		}
		if ignore.Match(relSlash, false) {
			return nil
		}
		if fileGlob != "" && !matchFilePattern(fileGlob, relSlash) {
			return nil
		}
		if searchFile(rel) {
			return fs.SkipAll
		}
		return nil
	})
	return wirefmt.Clip(b.String()), err
}

func (root Dir) List(ctx context.Context, subPath, pattern string, maxDepth int) (string, error) {
	if maxDepth < 0 {
		return "", errors.New("max_depth must be >= 0")
	}
	d := string(root)
	startDir := d
	if scope := strings.TrimSpace(subPath); scope != "" {
		clean := filepath.Clean(scope)
		if clean != "." {
			if !filepath.IsLocal(clean) {
				return "", errors.New("path escapes workspace root")
			}
			r, err := os.OpenRoot(d)
			if err != nil {
				return "", err
			}
			info, err := r.Stat(clean)
			r.Close()
			if err != nil {
				return "", err
			}
			if !info.IsDir() {
				return "", errors.New("path is not a directory")
			}
			startDir = filepath.Join(d, clean)
		}
	}

	ignore := loadGitignore(d)
	pat := strings.TrimSpace(pattern)
	var b strings.Builder
	err := filepath.WalkDir(startDir, func(path string, i fs.DirEntry, e error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if e != nil {
			if errors.Is(e, fs.ErrPermission) && path != startDir {
				return nil
			}
			if path == startDir {
				return e
			}
			return nil
		}
		if path == startDir {
			return nil
		}
		relFromStart, err := filepath.Rel(startDir, path)
		if err != nil {
			return nil
		}
		relFromStartSlash := filepath.ToSlash(relFromStart)
		depth := strings.Count(relFromStartSlash, "/") + 1
		if maxDepth > 0 && depth > maxDepth {
			if i.IsDir() {
				return fs.SkipDir
			}
			return nil
		}

		relFromRoot, err := filepath.Rel(d, path)
		if err != nil {
			return nil
		}
		relFromRootSlash := filepath.ToSlash(relFromRoot)

		if i.IsDir() {
			if isDefaultIgnoredDir(i.Name()) || ignore.Match(relFromRootSlash, true) {
				return fs.SkipDir
			}
		} else if ignore.Match(relFromRootSlash, false) {
			return nil
		}

		matched := pat == "" || matchFilePattern(pat, relFromStartSlash) || matchFilePattern(pat, relFromRootSlash)
		if matched {
			entry := relFromRootSlash
			if i.IsDir() {
				entry += "/"
			}
			b.WriteString(entry)
			b.WriteByte('\n')
			if b.Len() > 16000 {
				return fs.SkipAll
			}
		}
		if i.IsDir() && maxDepth > 0 && depth == maxDepth {
			return fs.SkipDir
		}
		return nil
	})
	return wirefmt.Clip(b.String()), err
}

func (root Dir) Edit(path, version, old, next string, write bool) (string, error) {
	d := string(root)
	s, e := fileio.Read(d, path)
	if e != nil {
		return "", e
	}

	if cur := workspace.Version(s); cur != version {
		return "", fmt.Errorf("version conflict (current %s), reread", cur)
	}
	if old == "" {
		return "", errors.New("empty old text, reread")
	}

	updated, err := applyEditMatch(s, old, next)
	if err != nil {
		return "", err
	}

	diff := wirefmt.Clip(unifiedDiff(filepath.ToSlash(filepath.Clean(path)), s, updated, true))
	if write {
		r, e := os.OpenRoot(d)
		if e != nil {
			return "", e
		}
		i, e := r.Lstat(path)
		r.Close()
		if e != nil {
			return "", e
		}
		return diff, fileio.Replace(d, path, updated, i.Mode().Perm())
	}
	return diff, nil
}

func usesCRLF(s string) bool {
	return strings.Contains(s, "\r\n") && !strings.Contains(strings.ReplaceAll(s, "\r\n", ""), "\n")
}

func mapNormSpan(s string, normStart, normEnd int) (int, int) {
	sStart, sEnd := -1, -1
	normPos := 0
	for i := 0; i < len(s); {
		if normPos == normStart && sStart < 0 {
			sStart = i
		}
		if normPos == normEnd && sEnd < 0 {
			sEnd = i
			break
		}
		if s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n' {
			i += 2
		} else {
			i++
		}
		normPos++
	}
	if sStart < 0 && normPos == normStart {
		sStart = len(s)
	}
	if sEnd < 0 && normPos == normEnd {
		sEnd = len(s)
	}
	return sStart, sEnd
}

type fileLine struct {
	start      int
	contentEnd int
	end        int
	trimmed    string
}

func parseFileLines(s string) []fileLine {
	if s == "" {
		return nil
	}
	var lines []fileLine
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			contentEnd := i
			if contentEnd > start && s[contentEnd-1] == '\r' {
				contentEnd--
			}
			lines = append(lines, fileLine{
				start:      start,
				contentEnd: contentEnd,
				end:        i + 1,
				trimmed:    strings.TrimRight(s[start:contentEnd], " \t\r"),
			})
			start = i + 1
		}
	}
	if start < len(s) {
		lines = append(lines, fileLine{
			start:      start,
			contentEnd: len(s),
			end:        len(s),
			trimmed:    strings.TrimRight(s[start:], " \t\r"),
		})
	}
	return lines
}

func applyEditMatch(s, old, next string) (string, error) {
	count := strings.Count(s, old)
	if count == 1 {
		return strings.Replace(s, old, next, 1), nil
	}
	if count > 1 {
		return "", fmt.Errorf("multiple matches (%d) conflict, reread", count)
	}

	// Fallback a: line-ending normalization (\r\n vs \n).
	normS := strings.ReplaceAll(s, "\r\n", "\n")
	normOld := strings.ReplaceAll(old, "\r\n", "\n")
	if normOld != "" {
		c := strings.Count(normS, normOld)
		if c > 1 {
			return "", fmt.Errorf("multiple matches (%d) conflict, reread", c)
		}
		if c == 1 {
			idx := strings.Index(normS, normOld)
			sStart, sEnd := mapNormSpan(s, idx, idx+len(normOld))
			adaptedNext := strings.ReplaceAll(next, "\r\n", "\n")
			if usesCRLF(s) {
				adaptedNext = strings.ReplaceAll(adaptedNext, "\n", "\r\n")
			}
			return s[:sStart] + adaptedNext + s[sEnd:], nil
		}
	}

	// Fallback b: trailing horizontal whitespace (' ' and '\t') insensitive full-line block match.
	oldBody := old
	oldHadTrailingNL := false
	if strings.HasSuffix(oldBody, "\r\n") {
		oldBody = strings.TrimSuffix(oldBody, "\r\n")
		oldHadTrailingNL = true
	} else if strings.HasSuffix(oldBody, "\n") {
		oldBody = strings.TrimSuffix(oldBody, "\n")
		oldHadTrailingNL = true
	}

	var oldLines []string
	if oldBody != "" || !oldHadTrailingNL {
		rawOld := strings.Split(strings.ReplaceAll(oldBody, "\r\n", "\n"), "\n")
		oldLines = make([]string, len(rawOld))
		for i, line := range rawOld {
			oldLines[i] = strings.TrimRight(line, " \t\r")
		}
	}

	sLines := parseFileLines(s)
	matchIdx := -1
	matchCount := 0
	if len(oldLines) > 0 && len(sLines) >= len(oldLines) {
		for i := 0; i <= len(sLines)-len(oldLines); i++ {
			matched := true
			for j, want := range oldLines {
				if sLines[i+j].trimmed != want {
					matched = false
					break
				}
			}
			if matched {
				matchIdx = i
				matchCount++
			}
		}
	}
	if matchCount > 1 {
		return "", errors.New("multiple fuzzy matches conflict, reread")
	}
	if matchCount == 0 {
		return "", errors.New("no match conflict, reread")
	}

	first := sLines[matchIdx]
	last := sLines[matchIdx+len(oldLines)-1]
	if next == "" && oldHadTrailingNL {
		return s[:first.start] + s[last.end:], nil
	}
	nextBody := next
	if strings.HasSuffix(nextBody, "\r\n") {
		nextBody = strings.TrimSuffix(nextBody, "\r\n")
	} else if strings.HasSuffix(nextBody, "\n") {
		nextBody = strings.TrimSuffix(nextBody, "\n")
	}
	adaptedNext := strings.ReplaceAll(nextBody, "\r\n", "\n")
	if usesCRLF(s) {
		adaptedNext = strings.ReplaceAll(adaptedNext, "\n", "\r\n")
	}
	return s[:first.start] + adaptedNext + s[last.contentEnd:], nil
}

func (root Dir) EditContext(ctx context.Context, path, version, old, next string, write bool) (string, error) {
	if ctx != nil && ctx.Err() != nil {
		return "", ctx.Err()
	}
	return root.Edit(path, version, old, next, write)
}

func (root Dir) Write(path, content string, write bool) (string, error) {
	return root.WriteContext(context.Background(), path, "", content, write)
}

func (root Dir) WriteContext(ctx context.Context, path, expectedVersion, content string, write bool) (string, error) {
	if ctx != nil && ctx.Err() != nil {
		return "", ctx.Err()
	}
	d := string(root)
	clean, err := fileio.CleanLocal(path)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(strings.ToLower(filepath.Base(clean)), ".env") {
		return "", errors.New("refusing to write .env file")
	}
	exists, mode, err := fileio.CheckWrite(d, clean)
	if err != nil {
		return "", err
	}

	displayPath := filepath.ToSlash(clean)
	var diff string
	if exists {
		oldContent, err := fileio.Read(d, clean)
		if err != nil {
			return "", err
		}
		if expectedVersion != "" {
			if cur := workspace.Version(oldContent); cur != expectedVersion {
				return "", fmt.Errorf("version conflict (current %s), reread", cur)
			}
		}
		diff = unifiedDiff(displayPath, oldContent, content, true)
	} else {
		if expectedVersion != "" {
			return "", errors.New("version conflict (file does not exist), reread")
		}
		mode = 0o644
		diff = unifiedDiff(displayPath, "", content, false)
	}
	diff = wirefmt.Clip(diff)
	if write {
		if ctx != nil && ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err := fileio.Write(d, clean, content, mode); err != nil {
			return "", err
		}
	}
	return diff, nil
}

func (root Dir) Run(ctx context.Context, args []string) (string, error) {
	return root.RunStream(ctx, args, nil)
}

func (root Dir) RunStream(ctx context.Context, args []string, onOutput func(stream, text string)) (string, error) {
	return root.RunWithOptions(ctx, args, workspace.CommandOptions{}, onOutput)
}

func (root Dir) RunWithOptions(ctx context.Context, args []string, opts workspace.CommandOptions, onOutput func(stream, text string)) (string, error) {
	d := string(root)
	if len(args) == 0 {
		return "", errors.New("empty command")
	}
	cmdDir := d
	if sub := strings.TrimSpace(opts.Workdir); sub != "" {
		clean := filepath.Clean(sub)
		if clean != "." {
			if !filepath.IsLocal(clean) {
				return "", errors.New("workdir escapes workspace root")
			}
			r, err := os.OpenRoot(d)
			if err != nil {
				return "", err
			}
			info, err := r.Stat(clean)
			r.Close()
			if err != nil {
				return "", err
			}
			if !info.IsDir() {
				return "", errors.New("workdir is not a directory")
			}
			cmdDir = filepath.Join(d, clean)
		}
	}
	timeout := 2 * time.Minute
	if opts.Timeout > 0 {
		timeout = opts.Timeout
	}
	ctx, c := context.WithTimeout(ctx, timeout)
	defer c()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = cmdDir
	cmd.WaitDelay = time.Second
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", err
	}
	var out, errout bytes.Buffer
	var cbMu sync.Mutex
	readPipe := func(stream string, r io.Reader, buf *bytes.Buffer) {
		tmp := make([]byte, 4096)
		for {
			n, rerr := r.Read(tmp)
			if n > 0 {
				// Keep only the preview here. The streaming consumer can retain more.
				keep := min(n, wirefmt.ClipBytes+1-buf.Len())
				buf.Write(tmp[:keep])
				if onOutput != nil {
					chunk := string(tmp[:n])
					cbMu.Lock()
					onOutput(stream, chunk)
					cbMu.Unlock()
				}
			}
			if rerr != nil {
				return
			}
		}
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		readPipe("stdout", stdoutPipe, &out)
	}()
	go func() {
		defer wg.Done()
		readPipe("stderr", stderrPipe, &errout)
	}()
	wg.Wait()
	e := cmd.Wait()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if e != nil && cmd.ProcessState == nil {
		return "", e
	}
	return wirefmt.Encode(map[string]any{"exit": cmd.ProcessState.ExitCode(), "stdout": wirefmt.Clip(out.String()), "stderr": wirefmt.Clip(errout.String())}), nil
}
