package models

import (
	"context"
	"crypto/sha256"
	"strings"
	"sync"
	"time"

	"github.com/AraceaeDai/e-agent/go/sdk"
)

const catalogTTL = 5 * time.Minute

type apiModels struct {
	provider string
	source   [32]byte
	ids      []string
	checked  time.Time
	failed   bool
}

func fresh(checked time.Time, failed bool) bool {
	ttl := catalogTTL
	if failed {
		ttl = 30 * time.Second
	}
	return time.Since(checked) < ttl
}

// Discover works on a copy. The TUI only applies the result if the picker is
// still open. Cached slices are immutable and credentials never enter the cache.
func (s State) Discover(ctx context.Context, force bool) State {
	var wg sync.WaitGroup
	if force || !fresh(s.codexChecked, s.CatalogErr != nil) {
		wg.Go(func() {
			previous := s.Catalog
			s.LoadCatalog(ctx)
			if s.CatalogErr != nil {
				s.Catalog = previous
			}
		})
	}
	targets := make(map[string]*apiModels)
	shared := map[[32]byte]*apiModels{}
	for _, p := range apiProviders {
		c := apiClient(p)
		if strings.TrimSpace(c.Key) == "" {
			continue
		}
		c.BaseURL = strings.TrimRight(c.BaseURL, "/")
		protocol := p
		if p == "responses" {
			protocol = "openai"
		}
		source := sha256.Sum256([]byte(protocol + "\x00" + c.BaseURL + "\x00" + c.Key))
		group := shared[source]
		if group == nil {
			group = &apiModels{source: source}
			for _, old := range s.apiModels {
				if old.source == source {
					*group = old
					break
				}
			}
			shared[source] = group
			if force || !fresh(group.checked, group.failed) {
				wg.Go(func() {
					ids, err := c.ListModels(ctx)
					if err == nil {
						group.ids = ids
					}
					group.checked, group.failed = time.Now(), err != nil
				})
			}
		}
		targets[p] = group
	}
	wg.Wait()
	s.apiModels = nil
	for _, p := range apiProviders {
		if g := targets[p]; g != nil {
			result := *g
			result.provider = p
			s.apiModels = append(s.apiModels, result)
		}
	}
	return s
}

// ApplyCatalog preserves the active model and reasoning settings.
func (s *State) ApplyCatalog(a *sdk.Agent, next State) error {
	previous := s.Catalog.AutoModel
	s.apiModels = next.apiModels
	s.Catalog, s.CatalogErr, s.codexChecked = next.Catalog, next.CatalogErr, next.codexChecked
	if s.Name == "chatgpt/auto" && previous != s.Catalog.AutoModel {
		return s.configure(a, s.Name, s.Level, false)
	}
	return nil
}

var apiProviders = []string{"openai", "responses", "anthropic", "gemini"}

var compatibleDefaults = []string{
	"gpt-5", "gpt-5-mini", "gpt-4.1", "gpt-4o", "o3", "o4-mini",
	"claude-sonnet-4", "deepseek-chat", "deepseek-reasoner", "qwen3-coder", "kimi-k2", "glm-4.5",
}

func (s *State) APIChoices() []string {
	var names []string
	entries := s.apiModels
	if len(entries) == 0 && len(s.Catalog.Models) == 0 {
		// Keep offline suggestions when no account is configured. While the
		// first API lookup is pending, don't offer unverified presets.
		for _, p := range apiProviders {
			if strings.TrimSpace(apiClient(p).Key) != "" {
				return nil
			}
			entries = append(entries, apiModels{provider: p})
		}
	}
	for _, entry := range entries {
		p := entry.provider
		ids := entry.ids
		if len(ids) == 0 {
			if p == "openai" {
				ids = compatibleDefaults
				if id := env("OPENAI_MODEL", ""); id != "" {
					ids = append([]string{id}, ids...)
				}
			} else {
				name, _ := Resolve(p, "", "")
				names = append(names, name)
				continue
			}
		}
		for _, id := range ids {
			if p == "openai" && !Qualified(s.Name) && !Qualified(id) {
				names = append(names, id)
			} else {
				names = append(names, p+"/"+id)
			}
		}
	}
	return names
}

func (s *State) CatalogNotice() string {
	var failed []string
	for _, entry := range s.apiModels {
		if entry.failed {
			label := "预设"
			if len(entry.ids) > 0 {
				label = "缓存"
			}
			failed = append(failed, entry.provider+"（"+label+"）")
		}
	}
	if s.CatalogErr != nil && strings.HasPrefix(s.Name, "chatgpt/") {
		failed = append(failed, "chatgpt")
	}
	if len(failed) > 0 {
		return "模型列表获取失败：" + strings.Join(failed, "、") + "，可手动输入模型名"
	}
	return ""
}
