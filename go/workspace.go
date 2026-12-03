package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func encode(x any) string  { b, _ := json.Marshal(x); return string(b) }
func hash(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func clip(s string) string {
	if len(s) > 16000 {
		return s[:16000] + " [truncated]"
	}
	return s
}
func read(d, p string) (string, error) {
	r, e := os.OpenRoot(d)
	if e != nil {
		return "", e
	}
	defer r.Close()
	i, e := r.Lstat(p)
	if e != nil {
		return "", e
	}
	if !i.Mode().IsRegular() || i.Size() > 4<<20 {
		return "", errors.New("expected regular file <=4 MiB")
	}
	b, e := r.ReadFile(p)
	return string(b), e
}
func replace(d, p, s string, mode os.FileMode) error {
	r, e := os.OpenRoot(d)
	if e != nil {
		return e
	}
	defer r.Close()
	tmp := fmt.Sprintf("%s.%d.tmp", p, time.Now().UnixNano())
	f, e := r.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if e != nil {
		return e
	}
	defer r.Remove(tmp)
	_, e = f.WriteString(s)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	return r.Rename(tmp, p)
}
func Workspace(r Registry, d string) {
	add := func(n, desc string, s Args, risk bool, fn func(context.Context, Args) (string, error)) {
		r.Add(n, Tool{Source: d, Description: desc, Schema: s, Risk: risk, Run: fn})
	}
	add("search", "Literal text search", schema("query:string"), false, func(ctx context.Context, p Args) (string, error) {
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
			s, e := read(d, rel)
			if e != nil || strings.Contains(s, "\x00") {
				return nil
			}
			for j, l := range strings.Split(s, "\n") {
				if strings.Contains(l, p["query"].(string)) {
					fmt.Fprintf(&b, "%s:%d:%s\n", rel, j+1, l)
					if b.Len() > 16000 {
						return fs.SkipAll
					}
				}
			}
			return nil
		})
		return clip(b.String()), e
	})
	add("read_file", "Read numbered lines and full version", schema("path:string start_line?:integer end_line?:integer"), false, func(_ context.Context, p Args) (string, error) {
		s, e := read(d, p["path"].(string))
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
		fmt.Fprintln(&b, "version", hash(s))
		for j := lo; j <= min(hi, len(ls)); j++ {
			fmt.Fprintf(&b, "%d %s\n", j, ls[j-1])
		}
		return clip(b.String()), nil
	})
	edit := func(p Args, write bool) (string, error) {
		path := p["path"].(string)
		s, e := read(d, path)
		if e != nil {
			return "", e
		}
		old, next := p["old"].(string), p["new"].(string)
		if hash(s) != p["version"] || old == "" || strings.Count(s, old) != 1 {
			return "", errors.New("version or match conflict, reread")
		}
		diff := fmt.Sprintf("%q\n- %q\n+ %q", path, old, next)
		if write {
			i, e := os.Stat(filepath.Join(d, path))
			if e != nil {
				return "", e
			}
			return diff, replace(d, path, strings.Replace(s, old, next, 1), i.Mode().Perm())
		}
		return diff, nil
	}
	r.Add("edit_file", Tool{Source: d, Description: "Replace one exact match using read_file version", Schema: schema("path:string version:string old:string new:string"), Risk: true, Preview: func(p Args) (string, error) { return edit(p, false) }, Run: func(_ context.Context, p Args) (string, error) { return edit(p, true) }})
	s := schema("")
	s["properties"] = Args{"argv": Args{"type": "array", "items": Args{"type": "string"}}}
	s["required"] = []any{"argv"}
	add("run_command", "Run argv in workspace", s, true, func(ctx context.Context, p Args) (string, error) {
		var args []string
		for _, v := range p["argv"].([]any) {
			args = append(args, v.(string))
		}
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
		return encode(Args{"exit": cmd.ProcessState.ExitCode(), "stdout": clip(out.String()), "stderr": clip(errout.String())}), nil
	})
}
