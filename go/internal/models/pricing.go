package models

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strings"
	"time"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

// Standard text rates in USD per million tokens. Match exact model IDs only.
// See go/README.md for sources, limitations and overrides.
type rates struct{ input, cached, output float64 }

var standard = map[string]rates{
	"openai/gpt-4o":                {2.5, 1.25, 10},
	"openai/gpt-4o-mini":           {0.15, 0.075, 0.6},
	"openai/gpt-4.1":               {2, 0.5, 8},
	"openai/gpt-4.1-mini":          {0.4, 0.1, 1.6},
	"openai/gpt-5":                 {1.25, 0.125, 10},
	"openai/gpt-5-mini":            {0.25, 0.025, 2},
	"openai/gpt-5.2":               {1.75, 0.175, 14},
	"openai/gpt-5.3-codex":         {1.75, 0.175, 14},
	"openai/gpt-5.4":               {2.5, 0.25, 15},
	"openai/gpt-5.4-mini":          {0.75, 0.075, 4.5},
	"openai/gpt-5.5":               {5, 0.5, 30},
	"openai/gpt-6.3-astra":         {8, 0.4, 40},
	"openai/o3":                    {2, 0.5, 8},
	"openai/o4-mini":               {1.1, 0.275, 4.4},
	"anthropic/claude-sonnet-4-6":  {3, 0.3, 15},
	"anthropic/claude-opus-4-6":    {5, 0.5, 25},
	"anthropic/claude-sonnet-5-6":  {2, 0.1, 10},
	"anthropic/claude-opus-5-6":    {4, 0.2, 20},
	"gemini/gemini-3.5-flash":      {1.5, 0.15, 9},
	"gemini/gemini-3.5-flash-lite": {0.3, 0.03, 2.5},
	"gemini/gemini-3.1-flash-lite": {0.25, 0.025, 1.5},
}

type prices map[string]rates

func parsePrices(raw string) (prices, error) {
	if raw == "" {
		return nil, nil
	}
	var entries map[string]struct{ Input, Cached, Output *float64 }
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	invalid := errors.New("EAGENT_PRICING 格式错误，请按 服务/模型 设置非负美元单价，例如 {\"openai/demo\":{\"input\":1,\"cached\":0.1,\"output\":2}}")
	if dec.Decode(&entries) != nil || entries == nil || dec.Decode(new(any)) != io.EOF {
		return nil, invalid
	}
	out := prices{}
	for key, v := range entries {
		p, id, ok := strings.Cut(key, "/")
		if !ok || provider(p) != p || p == "" || strings.TrimSpace(id) == "" || v.Input == nil || v.Output == nil {
			return nil, invalid
		}
		if v.Cached == nil {
			v.Cached = v.Input
		}
		if *v.Input < 0 || *v.Cached < 0 || *v.Output < 0 {
			return nil, invalid
		}
		out[key] = rates{*v.Input, *v.Cached, *v.Output}
	}
	return out, nil
}

func (ps prices) lookup(key string, input int, at time.Time) (rates, bool) {
	if r, ok := ps[key]; ok {
		return r, true
	}
	if p, id, _ := strings.Cut(key, "/"); p == "responses" || p == "chatgpt" {
		key = "openai/" + id
	}
	if key == "openai/gpt-6.3-astra" && input > 272000 {
		return rates{16, 0.8, 60}, true
	}
	switch key {
	case "openai/deepseek-flash", "openai/deepseek-v4-flash", "openai/deepseek-v4-pro":
		// Weekday peak hours in UTC. Public holiday exceptions are not tracked.
		t := at.UTC()
		h := t.Hour()
		peak := t.Weekday() >= time.Monday && t.Weekday() <= time.Friday && (h >= 1 && h < 4 || h >= 6 && h < 10)
		if key == "openai/deepseek-v4-pro" {
			if peak {
				return rates{1.32, 0.044, 3.96}, true
			}
			return rates{0.66, 0.022, 1.98}, true
		}
		if peak {
			return rates{0.3, 0.006, 1.2}, true
		}
		return rates{0.15, 0.003, 0.6}, true
	}
	r, ok := standard[key]
	return r, ok
}

func (ps prices) estimate(key string, u model.Usage, at time.Time) model.Cost {
	r, ok := ps.lookup(key, u.InputTokens, at)
	unknown := model.Cost{Unpriced: 1}
	if !ok || u.InputTokens < 0 || u.OutputTokens < 0 || u.CachedTokens < 0 || u.CachedTokens > u.InputTokens || (u.InputTokens == 0 && u.OutputTokens == 0) {
		return unknown
	}
	// Cache hits are part of input. Reasoning is already included in output.
	usd := (float64(u.InputTokens-u.CachedTokens)*r.input + float64(u.CachedTokens)*r.cached + float64(u.OutputTokens)*r.output) / 1e6
	if math.IsInf(usd, 0) {
		return unknown
	}
	c := model.Cost{USD: usd, Priced: 1}
	if strings.HasPrefix(key, "chatgpt/") {
		c.Subscription = 1
	}
	return c
}

// Capture the selected model and rates when binding so subagents, summaries
// and approval checks use the same accounting as ordinary completions.
func (ps prices) wrap(key string, online model.Model, streaming model.Stream) (model.Model, model.Stream) {
	account := func(m model.Message, err error) (model.Message, error) {
		if m.Usage != nil {
			u := *m.Usage
			// Codex resolves auto when starting the request's thread.
			if key != "chatgpt/auto" || u.Model == "" {
				u.Model = key
			}
			u.Cost = ps.estimate(u.Model, u, time.Now())
			m.Usage = &u
		}
		return m, err
	}
	request := func(ctx context.Context, q model.Request) (model.Message, error) {
		return account(online(ctx, q))
	}
	stream := func(ctx context.Context, q model.Request, emit func(model.Delta)) (model.Message, error) {
		return account(streaming(ctx, q, emit))
	}
	return request, stream
}
