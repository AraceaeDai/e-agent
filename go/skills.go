package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Skill struct{ Name, Description, Path, Version, Body string }

func (a *Agent) catalog(visit func(Skill)) string {
	base := filepath.Join(".agents", "skills")
	f, e := os.Open(filepath.Join(a.Root, base))
	if e != nil {
		if !os.IsNotExist(e) {
			fmt.Fprintln(a.Out, e)
		}
		return ""
	}
	defer f.Close()
	xs, e := f.ReadDir(-1)
	if e != nil && !os.IsNotExist(e) {
		fmt.Fprintln(a.Out, e)
	}
	var b strings.Builder
	for _, x := range xs {
		if !x.IsDir() {
			continue
		}
		p := filepath.Join(base, x.Name(), "SKILL.md")
		raw, e := read(a.Root, p)
		if e != nil {
			fmt.Fprintln(a.Out, p, e)
			continue
		}
		parts := strings.SplitN(strings.ReplaceAll(raw, "\r\n", "\n"), "---\n", 3)
		meta := map[string]string{}
		if len(parts) == 3 && parts[0] == "" {
			for _, l := range strings.Split(parts[1], "\n") {
				k, v, _ := strings.Cut(l, ":")
				meta[k] = strings.Trim(strings.TrimSpace(v), "\"'")
			}
		}
		if meta["name"] != x.Name() || meta["description"] == "" || strings.TrimSpace(parts[2]) == "" {
			fmt.Fprintln(a.Out, "invalid skill", p)
			continue
		}
		v := Skill{x.Name(), meta["description"], p, hash(raw), parts[2]}
		fmt.Fprintln(&b, v.Name, v.Description)
		if visit != nil {
			visit(v)
		}
	}
	return b.String()
}
