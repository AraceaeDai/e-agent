package plugin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/AraceaeDai/e-agent/go/internal/fileio"
)

const defaultCommandDescription = "项目命令模板"

type CommandTemplate struct {
	Name        string // always starts with "/", e.g. "/review"
	Description string
	Body        string
	Path        string
}

func LoadCommandTemplates(root string, warn func(string)) []CommandTemplate {
	if strings.TrimSpace(root) == "" {
		return nil
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) && warn != nil {
			warn(err.Error())
		}
		return nil
	}
	defer r.Close()

	base := filepath.Join(".agents", "commands")
	dir, err := r.Open(base)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) && warn != nil {
			warn(err.Error())
		}
		return nil
	}
	defer dir.Close()

	entries, err := dir.ReadDir(-1)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) && warn != nil {
			warn(err.Error())
		}
		return nil
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})

	reserved := builtinCommandNames()
	var templates []CommandTemplate
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		relPath := filepath.Join(base, entry.Name())
		stem := strings.TrimSuffix(entry.Name(), ".md")
		name := "/" + stem
		if stem == "" || strings.TrimSpace(stem) == "" || strings.ContainsAny(name, " \t\r\n") || strings.ContainsAny(stem, `/\`) {
			if warn != nil {
				warn(fmt.Sprintf("invalid command template name %q (%s)", name, relPath))
			}
			continue
		}
		if reserved[name] {
			if warn != nil {
				warn(fmt.Sprintf("command template %s collides with builtin command (%s)", name, relPath))
			}
			continue
		}

		raw, err := fileio.Read(root, relPath)
		if err != nil {
			if warn != nil {
				warn(relPath + ": " + err.Error())
			}
			continue
		}

		desc, body := parseCommandTemplate(raw)
		if strings.TrimSpace(body) == "" {
			if warn != nil {
				warn("empty command template " + relPath)
			}
			continue
		}
		if desc == "" {
			desc = defaultCommandDescription
		}
		reserved[name] = true
		templates = append(templates, CommandTemplate{
			Name:        name,
			Description: desc,
			Body:        body,
			Path:        relPath,
		})
	}
	return templates
}

func parseCommandTemplate(raw string) (description, body string) {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return "", normalized
	}
	rest := normalized[len("---\n"):]
	var fm string
	switch {
	case rest == "---":
		fm, body = "", ""
	case strings.HasPrefix(rest, "---\n"):
		fm, body = "", rest[len("---\n"):]
	default:
		if idx := strings.Index(rest, "\n---\n"); idx >= 0 {
			fm = rest[:idx]
			body = rest[idx+len("\n---\n"):]
		} else if strings.HasSuffix(rest, "\n---") {
			fm = rest[:len(rest)-len("\n---")]
			body = ""
		} else {
			return "", normalized
		}
	}
	for _, line := range strings.Split(fm, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(k), "description") {
			description = strings.Trim(strings.TrimSpace(v), "\"'")
		}
	}
	return description, body
}

func (t CommandTemplate) Expand(args string) string {
	trimmedArgs := strings.TrimSpace(args)
	body := strings.TrimSpace(t.Body)
	if strings.Contains(body, "$ARGUMENTS") {
		return strings.TrimSpace(strings.ReplaceAll(body, "$ARGUMENTS", trimmedArgs))
	}
	if trimmedArgs != "" {
		return body + "\n\n" + trimmedArgs
	}
	return body
}
