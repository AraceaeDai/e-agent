package output

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/AraceaeDai/e-agent/go/sdk/model"
)

// CostLabel keeps sub-cent requests visible without rounding the stored amount.
func CostLabel(c model.Cost) string {
	return costLabel(c, 6, 0.000001)
}

// FooterCost uses a compact dollar amount while retaining small nonzero costs.
func FooterCost(c model.Cost) string {
	return costLabel(c, 3, 0.001)
}

func costLabel(c model.Cost, digits int, minimum float64) string {
	if c.Priced == 0 {
		return ""
	}
	label := fmt.Sprintf("≈$%.*f", digits, c.USD)
	if c.USD > 0 && c.USD < minimum {
		label = fmt.Sprintf("<$%.*f", digits, minimum)
	}
	if c.Subscription > 0 {
		if c.Subscription == c.Priced {
			label += " (订阅折算)"
		} else {
			label += " (含订阅折算)"
		}
	}
	if c.Unpriced > 0 {
		label += " (部分)"
	}
	return label
}

func CostReport(byModel map[string]model.Usage) string {
	if len(byModel) == 0 {
		return "本会话暂无用量记录，无法估算费用。"
	}
	var total model.Usage
	var b strings.Builder
	for _, key := range slices.Sorted(maps.Keys(byModel)) {
		u := byModel[key]
		total.Add(u)
		cost := CostLabel(u.Cost)
		if cost == "" {
			cost = "未计价"
			if strings.HasPrefix(key, "chatgpt/") {
				cost = "订阅用量"
			}
		}
		fmt.Fprintf(&b, "\n%s  %s · %d 次", key, cost, u.Cost.Priced+u.Cost.Unpriced)
		if u.TotalTokens > 0 {
			fmt.Fprintf(&b, " · 共 %d tokens", u.TotalTokens)
		}
		if u.InputTokens > 0 || u.OutputTokens > 0 {
			fmt.Fprintf(&b, " · 输入 %d（缓存命中 %d）· 输出 %d（推理 %d）", u.InputTokens, u.CachedTokens, u.OutputTokens, u.ReasoningTokens)
		}
	}
	label := CostLabel(total.Cost)
	if label == "" {
		label = "无法估算"
	}
	if total.Cost.Unpriced > 0 {
		label += fmt.Sprintf(" · %d 次未计价", total.Cost.Unpriced)
	}
	return "会话预估费用 " + label + "（仅统计已上报用量）" + b.String()
}
