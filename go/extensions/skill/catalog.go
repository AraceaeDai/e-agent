package skill

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/AraceaeDai/e-agent/go/internal/fileio"
)

type Skill struct{ Name, Description, Path, Version, Body string }

func Catalog(root string, visit func(Skill), warn func(string)) string {
	base := filepath.Join(".agents", "skills")
	f, e := os.Open(filepath.Join(root, base))
	if e != nil {
		if !os.IsNotExist(e) {
			if warn != nil {
				warn(e.Error())
			}
		}
		return ""
	}
	defer f.Close()
	xs, e := f.ReadDir(-1)
	if e != nil && !os.IsNotExist(e) {
		if warn != nil {
			warn(e.Error())
		}
	}
	var b strings.Builder
	for _, x := range xs {
		if !x.IsDir() {
			continue
		}
		p := filepath.Join(base, x.Name(), "SKILL.md")
		raw, e := fileio.Read(root, p)
		if e != nil {
			if warn != nil {
				warn(p + " " + e.Error())
			}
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
			if warn != nil {
				warn("invalid skill " + p)
			}
			continue
		}
		v := Skill{x.Name(), meta["description"], p, fileio.Hash(raw), parts[2]}
		fmt.Fprintln(&b, v.Name, v.Description)
		if visit != nil {
			visit(v)
		}
	}
	return b.String()
}
