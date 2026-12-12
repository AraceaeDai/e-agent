package skill

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/AraceaeDai/e-agent/go/internal/fileio"
	"github.com/AraceaeDai/e-agent/go/sdk/tool"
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
		v, ok := parseSkill(x.Name(), p, raw)
		if !ok {
			if warn != nil {
				warn("invalid skill " + p)
			}
			continue
		}
		fmt.Fprintln(&b, v.Name, v.Description)
		if visit != nil {
			visit(v)
		}
	}
	return b.String()
}

func Lookup(root, name string) (Skill, bool) {
	if !validSkillName(name) {
		return Skill{}, false
	}
	p := filepath.Join(".agents", "skills", name, "SKILL.md")
	raw, err := fileio.Read(root, p)
	if err != nil {
		return Skill{}, false
	}
	return parseSkill(name, p, raw)
}

func RegisterTool(r tool.Registry, root string) {
	if r == nil {
		return
	}
	_ = r.Add("read_skill", tool.Tool{
		Source:      root,
		Description: "Load full instructions of an available skill by name on demand",
		Schema:      tool.Schema("name:string"),
		Risk:        false,
		Run: func(_ context.Context, p tool.Args) (string, error) {
			raw, _ := p["name"].(string)
			name := strings.TrimSpace(raw)
			sk, ok := Lookup(root, name)
			if !ok {
				return "", fmt.Errorf("unknown skill: %s", name)
			}
			return fmt.Sprintf("skill %s (%s)\n%s", sk.Name, sk.Path, strings.TrimSpace(sk.Body)), nil
		},
	})
}

func validSkillName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) {
		return false
	}
	return filepath.IsLocal(name)
}

func parseSkill(dirName, p, raw string) (Skill, bool) {
	parts := strings.SplitN(strings.ReplaceAll(raw, "\r\n", "\n"), "---\n", 3)
	if len(parts) != 3 || parts[0] != "" {
		return Skill{}, false
	}
	meta := map[string]string{}
	for _, l := range strings.Split(parts[1], "\n") {
		k, v, _ := strings.Cut(l, ":")
		meta[k] = strings.Trim(strings.TrimSpace(v), "\"'")
	}
	if meta["name"] != dirName || meta["description"] == "" || strings.TrimSpace(parts[2]) == "" {
		return Skill{}, false
	}
	return Skill{
		Name:        dirName,
		Description: meta["description"],
		Path:        p,
		Version:     fileio.Hash(raw),
		Body:        parts[2],
	}, true
}
