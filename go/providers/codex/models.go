package codex

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

type ModelInfo struct {
	ID      string
	Levels  []string
	Default string
}

type Catalog struct {
	Models                []ModelInfo
	AutoModel, AutoEffort string
}

// Discover reads the signed-in account's catalog. An empty, isolated thread
// resolves local Codex defaults without starting a turn or sending project data.
func Discover(ctx context.Context) (Catalog, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var catalog Catalog
	err := withServer(ctx, func(r *rpc) error {
		if err := r.initialize(); err != nil {
			return err
		}
		var err error
		catalog, err = readCatalog(r)
		if err != nil {
			return err
		}
		thread, err := (Client{}).startThread(r, "No tasks.", []model.Args{})
		if err == nil && validID(thread.Model) {
			catalog.AutoModel = thread.Model
			catalog.AutoEffort = thread.ReasoningEffort
		}
		return nil
	})
	if len(catalog.Models) > 0 {
		return catalog, nil
	}
	return Catalog{}, err
}

func validID(id string) bool {
	return id != "" && len(id) <= 200 && !strings.ContainsFunc(id, func(c rune) bool { return c < '!' || c > '~' })
}

func readCatalog(r *rpc) (Catalog, error) {
	var catalog Catalog
	seen := map[string]bool{}
	params := model.Args{"limit": 100, "includeHidden": false}
	for page := 0; page < 20; page++ {
		var result struct {
			Data []struct {
				Model, DefaultReasoningEffort string
				Hidden, IsDefault             bool
				SupportedReasoningEfforts     []struct{ ReasoningEffort string }
			}
			NextCursor string
		}
		if err := r.call("model/list", params, &result); err != nil {
			return Catalog{}, err
		}
		for _, item := range result.Data {
			if item.Hidden || !validID(item.Model) || seen[item.Model] {
				continue
			}
			seen[item.Model] = true
			info := ModelInfo{ID: item.Model}
			for _, v := range item.SupportedReasoningEfforts {
				level := v.ReasoningEffort
				switch level {
				case "none":
					level = "off"
				case "minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent":
				default:
					continue
				}
				if !slices.Contains(info.Levels, level) {
					info.Levels = append(info.Levels, level)
				}
			}
			def := item.DefaultReasoningEffort
			if def == "none" {
				def = "off"
			}
			if slices.Contains(info.Levels, def) {
				info.Default = def
			}
			if item.IsDefault {
				catalog.AutoModel = info.ID
				catalog.AutoEffort = info.Default
			}
			catalog.Models = append(catalog.Models, info)
		}
		if result.NextCursor == "" {
			if len(catalog.Models) == 0 {
				return Catalog{}, errors.New("Codex 没有返回可用模型")
			}
			return catalog, nil
		}
		if params["cursor"] == result.NextCursor {
			break
		}
		params["cursor"] = result.NextCursor
	}
	return Catalog{}, errors.New("Codex 模型列表分页异常")
}
