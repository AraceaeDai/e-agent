package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/AraceaeDai/e-agent/go/internal/fileio"
	"github.com/AraceaeDai/e-agent/go/providers/codex"
	"github.com/AraceaeDai/e-agent/go/sdk"
)

// State is shared by both terminal interfaces. Only mutate it between turns.
type State struct {
	prices       prices
	Name, Level  string
	Stream       bool
	Catalog      codex.Catalog
	CatalogErr   error
	codexChecked time.Time
	apiModels    []apiModels
}

func (s *State) LoadCatalog(ctx context.Context) {
	s.Catalog, s.CatalogErr = codex.Discover(ctx)
	s.codexChecked = time.Now()
}

func (s *State) Actual() string {
	if s.Name == "chatgpt/auto" && s.Catalog.AutoModel != "" {
		return "chatgpt/" + s.Catalog.AutoModel
	}
	return s.Name
}

func (s *State) key() string {
	p, id := split(s.Actual())
	return p + "/" + id
}

func (s *State) choices() ([]string, string) {
	p, id := split(s.Actual())
	switch p {
	case "chatgpt":
		for _, m := range s.Catalog.Models {
			if m.ID != id {
				continue
			}
			def := m.Default
			if s.Name == "chatgpt/auto" && slices.Contains(m.Levels, normalize(s.Catalog.AutoEffort)) {
				def = normalize(s.Catalog.AutoEffort)
			}
			return m.Levels, def
		}
	case "anthropic", "gemini":
		return nil, ""
	case "responses":
		return []string{"off", "low", "medium", "high", "xhigh"}, ""
	case "openai":
		base := strings.TrimRight(os.Getenv("OPENAI_BASE_URL"), "/")
		if base == "https://api.deepseek.com" || base == "https://api.deepseek.com/v1" {
			return []string{"off", "enabled"}, "off"
		}
	}
	return []string{"low", "medium", "high"}, ""
}

func (s *State) Levels() []string { levels, _ := s.choices(); return levels }

func normalize(level string) string {
	switch l := strings.ToLower(strings.TrimSpace(level)); l {
	case "disabled", "none", "off":
		return "off"
	case "on", "enabled":
		return "enabled"
	default:
		return l
	}
}

func (s *State) effective(level string, strict bool) (string, error) {
	levels, def := s.choices()
	level = normalize(level)
	if level == "" || level == "auto" {
		return def, nil
	}
	if slices.Contains(levels, "enabled") && slices.Contains([]string{"low", "medium", "high"}, level) {
		level = "enabled"
	}
	// Chat Completions historically accepts off/disabled as "omit reasoning_effort".
	if p, _ := split(s.Name); p == "openai" && level == "off" && !slices.Contains(levels, "off") {
		return "", nil
	}
	if level == "enabled" && slices.Contains(levels, "medium") {
		level = "medium"
	}
	if slices.Contains(levels, level) {
		return level, nil
	}
	if !strict {
		return def, nil
	}
	if len(levels) == 0 {
		return "", errors.New("当前接口不支持调整推理强度")
	}
	return "", fmt.Errorf("当前模型不支持 %q，可选 %s", level, strings.Join(levels, ", "))
}

func (s *State) configure(a *sdk.Agent, name, level string, strict bool) error {
	next := *s
	var err error
	next.prices, err = parsePrices(env("EAGENT_PRICING", ""))
	if err != nil {
		return err
	}
	next.Name = name
	if strings.HasPrefix(name, "chatgpt/") && next.Catalog.Models == nil && next.CatalogErr == nil {
		next.LoadCatalog(context.Background())
	}
	if level == "" {
		defaults, _ := readDefaults()
		level = defaults[next.key()]
		if level == "" {
			level = env("EAGENT_REASONING", "")
		}
		strict = false
	}
	next.Level, err = next.effective(level, strict)
	if err != nil {
		return err
	}
	*s = next
	s.bind(a)
	s.record(a)
	return nil
}

const modelKey = "eagent.model"
const levelKey = "eagent.reasoning"

func (s *State) record(a *sdk.Agent) {
	if s.Name == "" || s.Name == "未配置模型" {
		return
	}
	if a.Metadata == nil {
		a.Metadata = map[string]string{}
	}
	a.Metadata[modelKey] = s.key()
	a.Metadata[levelKey] = s.Level
}

// Start honors explicit flags ahead of a resumed session. Old snapshots without
// a model continue on the current provider.
func (s *State) Start(a *sdk.Agent, flag, name, level string) error {
	saved := a.Metadata[modelKey]
	savedProvider, _ := split(saved)
	if name == "" && saved != "" && (flag == "" || provider(flag) == savedProvider) {
		name = saved
		if level == "" {
			level = a.Metadata[levelKey]
			return s.configureSaved(a, name, level)
		}
	}
	resolved, err := Resolve(flag, s.Name, name)
	if err != nil {
		return err
	}
	return s.configure(a, resolved, level, true)
}

func (s *State) configureSaved(a *sdk.Agent, name, level string) error {
	resolved, err := Resolve("", s.Name, name)
	if err != nil {
		return err
	}
	if level == "" {
		level = "auto"
	}
	return s.configure(a, resolved, level, false)
}

func (s *State) Restore(a *sdk.Agent) error {
	if name := a.Metadata[modelKey]; name != "" {
		return s.configureSaved(a, name, a.Metadata[levelKey])
	}
	s.record(a)
	return nil
}

func (s *State) persist(a *sdk.Agent) error {
	if a.ID == "" || a.Dir == "" {
		return nil
	}
	return a.Session.Save(a.Dir, a.Root)
}

func (s *State) Switch(a *sdk.Agent, name string) error {
	resolved, err := Resolve("", s.Name, name)
	if err != nil {
		return err
	}
	if err = s.configure(a, resolved, "", false); err != nil {
		return err
	}
	return s.persist(a)
}

func (s *State) Set(a *sdk.Agent, level string, save bool) error {
	if s.Name == "" || s.Name == "未配置模型" {
		return errors.New("请先使用 /model 选择模型")
	}
	effective, err := s.effective(level, true)
	if err != nil {
		return err
	}
	if save {
		if level == "" {
			return errors.New("请先选择推理强度")
		}
		defaults, err := readDefaults()
		if err != nil {
			return err
		}
		if effective == "" || level == "auto" {
			delete(defaults, s.key())
		} else {
			defaults[s.key()] = effective
		}
		if err := saveDefaults(defaults); err != nil {
			return err
		}
	}
	s.Level = effective
	s.bind(a)
	s.record(a)
	return s.persist(a)
}

func (s *State) Cycle(a *sdk.Agent) error {
	levels := s.Levels()
	if len(levels) == 0 {
		return errors.New("当前接口不支持调整推理强度")
	}
	return s.Set(a, levels[(slices.Index(levels, s.Level)+1)%len(levels)], false)
}

const defaultsFile = "thinking.json"

func readDefaults() (map[string]string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "eagent", defaultsFile))
	defaults := map[string]string{}
	if errors.Is(err, os.ErrNotExist) {
		return defaults, nil
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(data, &defaults) != nil || defaults == nil {
		return nil, errors.New("thinking.json 格式错误，未覆盖默认设置")
	}
	return defaults, nil
}

func saveDefaults(defaults map[string]string) error {
	dir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	dir = filepath.Join(dir, "eagent")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(defaults, "", "  ")
	if err != nil {
		return err
	}
	return fileio.Replace(dir, defaultsFile, string(data)+"\n", 0600)
}
