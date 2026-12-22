package native

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

type modelPage struct {
	Data    []struct{ ID string }
	HasMore bool   `json:"has_more"`
	LastID  string `json:"last_id"`
	Models  []struct {
		Name                       string
		SupportedGenerationMethods []string
	}
	NextPageToken string
}

var errCatalog = errors.New("model list unavailable")

// ListModels only sends provider credentials, never conversation data. Chat
// Completions and Responses use the same listing protocol.
func (c Client) ListModels(ctx context.Context) ([]string, error) {
	if strings.TrimSpace(c.Key) == "" {
		return nil, errCatalog
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	headers := http.Header{}
	query := url.Values{}
	switch c.Provider {
	case "openai", "responses":
		headers.Set("Authorization", "Bearer "+c.Key)
	case "anthropic":
		headers.Set("x-api-key", c.Key)
		headers.Set("anthropic-version", "2023-06-01")
		query.Set("limit", "100")
	case "gemini":
		headers.Set("x-goog-api-key", c.Key)
		query.Set("pageSize", "100")
	default:
		return nil, errCatalog
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	seen := map[string]bool{}
	var ids []string
	add := func(id string) {
		// IDs appear directly in the terminal and may be pasted into commands.
		if id == "" || len(id) > 256 || seen[id] || id == c.Key || (len(c.Key) >= 8 && strings.Contains(id, c.Key)) || strings.ContainsFunc(id, func(r rune) bool { return r < '!' || r > '~' }) {
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	for range 20 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.BaseURL, "/")+"/models", nil)
		if err != nil {
			return nil, errCatalog
		}
		req.URL.RawQuery = query.Encode()
		req.Header = headers.Clone()
		page, err := readModelPage(&client, req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errCatalog
		}
		var param, cursor string
		if c.Provider == "gemini" {
			for _, m := range page.Models {
				if m.SupportedGenerationMethods != nil && !slices.Contains(m.SupportedGenerationMethods, "generateContent") && !slices.Contains(m.SupportedGenerationMethods, "streamGenerateContent") {
					continue
				}
				add(strings.TrimPrefix(m.Name, "models/"))
			}
			param, cursor = "pageToken", page.NextPageToken
		} else {
			for _, m := range page.Data {
				add(m.ID)
			}
			if c.Provider == "anthropic" && page.HasMore {
				if page.LastID == "" {
					return nil, errCatalog
				}
				param, cursor = "after_id", page.LastID
			}
		}
		if cursor == "" {
			if len(ids) == 0 {
				return nil, errCatalog
			}
			return ids, nil
		}
		if len(cursor) > 4096 || query.Get(param) == cursor {
			return nil, errCatalog
		}
		query.Set(param, cursor)
	}
	return nil, errCatalog
}

func readModelPage(client *http.Client, req *http.Request) (modelPage, error) {
	var page modelPage
	resp, err := client.Do(req)
	if err != nil {
		return page, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return page, errCatalog
	}
	const limit = 4 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(data) > limit {
		return page, errCatalog
	}
	err = json.Unmarshal(data, &page)
	return page, err
}
