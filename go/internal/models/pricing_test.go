package models

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

func TestNoReportedUsageHasNoEstimate(t *testing.T) {
	request, _ := prices(nil).wrap("openai/gpt-5", func(context.Context, model.Request) (model.Message, error) {
		return model.Message{Role: "assistant", Text: "ok"}, nil
	}, nil)
	m, err := request(t.Context(), model.Request{})
	if err != nil || m.Usage != nil {
		t.Fatal(m, err)
	}
}

func TestEstimateCost(t *testing.T) {
	ps, err := parsePrices(`{"openai/gpt-5.4":{"input":1,"cached":0,"output":3},"openai/custom":{"input":2,"output":1}}`)
	if err != nil {
		t.Fatal(err)
	}
	u := model.Usage{InputTokens: 1000, CachedTokens: 800, OutputTokens: 100, ReasoningTokens: 75}
	monday := time.Date(2026, 12, 21, 1, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		key  string
		at   time.Time
		want float64
	}{
		{"openai/gpt-5.4", monday, 0.0005},
		{"responses/gpt-5.4", monday, 0.0022},
		{"openai/custom", monday, 0.0021},
		{"openai/deepseek-v4-flash", monday, 0.0001848},
		{"openai/deepseek-v4-flash", monday.Add(3 * time.Hour), 0.0000924},
	} {
		if got := ps.estimate(tc.key, u, tc.at); got.Priced != 1 || got.Unpriced != 0 || math.Abs(got.USD-tc.want) > 1e-12 {
			t.Errorf("%s: %+v want %v", tc.key, got, tc.want)
		}
	}
	for _, key := range []string{"chatgpt/auto", "openai/gpt-5.4-unknown", "openai/unknown"} {
		if got := ps.estimate(key, u, monday); got != (model.Cost{Unpriced: 1}) {
			t.Errorf("%s: %+v", key, got)
		}
	}
	for _, u := range []model.Usage{{TotalTokens: 200}, {InputTokens: 10, CachedTokens: 11}, {OutputTokens: -1}} {
		if ps.estimate("openai/gpt-5", u, monday).Unpriced != 1 {
			t.Errorf("priced invalid usage %+v", u)
		}
	}
}

func TestSubscriptionEstimatesUsePublicRates(t *testing.T) {
	var ps prices
	for _, tc := range []struct {
		key   string
		input int
		want  float64
	}{
		{"chatgpt/gpt-5.4", 1000, 0.0025},
		{"chatgpt/gpt-6.3-astra", 272000, 2.176},
		{"chatgpt/gpt-6.3-astra", 272001, 4.352016},
	} {
		got := ps.estimate(tc.key, model.Usage{InputTokens: tc.input}, time.Time{})
		if got.Subscription != 1 || got.Priced != 1 || math.Abs(got.USD-tc.want) > 1e-12 {
			t.Fatal(tc, got)
		}
	}
}

func TestInvalidPrices(t *testing.T) {
	for _, s := range []string{`null`, `{} {}`, `{"openai/m":{"input":-1,"output":2}}`, `{"m":{"input":1,"output":2}}`, `{"openai/m":{"input":0}}`, `{"openai/m":{"input":1,"cache":0,"output":1}}`} {
		if _, err := parsePrices(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}
