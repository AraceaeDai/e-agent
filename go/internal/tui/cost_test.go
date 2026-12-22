package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/AraceaeDai/e-agent/go/sdk"
	"github.com/charmbracelet/x/ansi"
)

func TestTurnAndSessionCost(t *testing.T) {
	isolateConfigDir(t)
	a := sdk.NewAt(t.TempDir())
	u := sdk.Usage{InputTokens: 20, OutputTokens: 5, TotalTokens: 25, Cost: sdk.Cost{USD: 0.012, Priced: 1}}
	a.UsageByModel = map[string]sdk.Usage{"openai/demo": u}
	m := newModel(a, nil)
	defer m.close()
	m.telemetry.StartRun(time.Now())
	m.receive(sdk.Event{Kind: sdk.UsageReported, Usage: u})
	summary, ok := m.telemetry.FinishRun()
	if !ok || !strings.Contains(formatTurnTelemetry(summary, defaultUIConfig().Telemetry, resolveGlyphs(IconModeUnicode)), "≈$0.012000") {
		t.Fatal(summary)
	}
	_, footer, inline := m.renderFooterRows(100, true)
	if !strings.Contains(ansi.Strip(footer), "≈$0.024 |") || !strings.Contains(ansi.Strip(inline.bottomRight), "≈$0.024 |") {
		t.Fatal(footer, inline)
	}
	m.restore()
	if m.sessionUsage.Cost != u.Cost {
		t.Fatal(m.sessionUsage)
	}
	a.UsageByModel = nil
	m.restore()
	if m.sessionUsage.Cost.Priced != 0 {
		t.Fatal(m.sessionUsage)
	}
}

func TestCostAlwaysVisibleInDefaultUI(t *testing.T) {
	isolateConfigDir(t)
	for _, inline := range []bool{false, true} {
		a := sdk.NewAt(t.TempDir())
		m := newModelWithOptions(a, nil, Options{Model: "gpt-5.4", Inline: inline})
		defer m.close()
		check := func(want string) {
			t.Helper()
			for _, width := range []int{44, 80, 130} {
				m.resize(width, 30)
				view := ansi.Strip(m.View().Content)
				if !strings.Contains(view, want) {
					t.Fatalf("inline=%t width=%d missing %s in %s", inline, width, want, view)
				}
			}
		}
		check("$0.000")
		m.receive(sdk.Event{Kind: sdk.UsageReported, Usage: sdk.Usage{TotalTokens: 10, Cost: sdk.Cost{Priced: 1, USD: 0.000001}}})
		check("<$0.001")
		m.uiCfg.FooterSegments.Tokens = false
		m.receive(sdk.Event{Kind: sdk.UsageReported, Usage: sdk.Usage{TotalTokens: 100, Cost: sdk.Cost{Priced: 1, USD: 0.023, Subscription: 1}}})
		check("≈$0.023 (含订阅折算)")
		m.restore()
		m.receive(sdk.Event{Kind: sdk.UsageReported, Usage: sdk.Usage{TotalTokens: 100, Cost: sdk.Cost{Unpriced: 1}}})
		check("费用未计价")
	}
}
