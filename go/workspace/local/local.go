package local

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"eagent/internal/fileio"
	"eagent/internal/wirefmt"
	"eagent/sdk/workspace"
)

type Dir string

func (d Dir) Source() string { return string(d) }

func (root Dir) Read(p string) (string, error) { return fileio.Read(string(root), p) }

func (root Dir) Search(ctx context.Context, query string) (string, error) {
	d := string(root)
	var b strings.Builder
	e := filepath.WalkDir(d, func(path string, i fs.DirEntry, e error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if e != nil {
			return e
		}
		if i.IsDir() {
			if path != d && strings.HasPrefix(i.Name(), ".") {
				return fs.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(d, path)
		if strings.HasPrefix(i.Name(), ".env") {
			return nil
		}
		s, e := fileio.Read(d, rel)
		if e != nil || strings.Contains(s, "\x00") {
			return nil
		}
		for j, l := range strings.Split(s, "\n") {
			if strings.Contains(l, query) {
				fmt.Fprintf(&b, "%s:%d:%s\n", rel, j+1, l)
				if b.Len() > 16000 {
					return fs.SkipAll
				}
			}
		}
		return nil
	})
	return wirefmt.Clip(b.String()), e
}

func (root Dir) Edit(path, version, old, next string, write bool) (string, error) {
	d := string(root)
	s, e := fileio.Read(d, path)
	if e != nil {
		return "", e
	}

	if workspace.Version(s) != version || old == "" || strings.Count(s, old) != 1 {
		return "", errors.New("version or match conflict, reread")
	}
	diff := fmt.Sprintf("%q\n- %q\n+ %q", path, old, next)
	if write {
		i, e := os.Stat(filepath.Join(d, path))
		if e != nil {
			return "", e
		}
		return diff, fileio.Replace(d, path, strings.Replace(s, old, next, 1), i.Mode().Perm())
	}
	return diff, nil
}

func (root Dir) Run(ctx context.Context, args []string) (string, error) {
	d := string(root)
	if len(args) == 0 {
		return "", errors.New("empty command")
	}
	ctx, c := context.WithTimeout(ctx, 2*time.Minute)
	defer c()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = d
	cmd.WaitDelay = time.Second
	var out, errout bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errout
	e := cmd.Run()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if e != nil && cmd.ProcessState == nil {
		return "", e
	}
	return wirefmt.Encode(map[string]any{"exit": cmd.ProcessState.ExitCode(), "stdout": wirefmt.Clip(out.String()), "stderr": wirefmt.Clip(errout.String())}), nil
}
