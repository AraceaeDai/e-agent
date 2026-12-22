package tui

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AraceaeDai/e-agent/go/internal/output"
	"github.com/AraceaeDai/e-agent/go/sdk"
)

const (
	stallThreshold = 3 * time.Second
	liveTPSWindow  = 5 * time.Second
)

type tpsSample struct {
	at     time.Time
	tokens float64
}

type liveTPS struct {
	TPS   float64
	Stale bool
}

type sessionUsage struct {
	HasReply           bool
	Cost               sdk.Cost
	Input              int
	Output             int
	Cached             int
	Reasoning          int
	Total              int
	LatestCacheHitRate float64
	HasLatestCache     bool
}

func (s *sessionUsage) Add(u sdk.Usage) {
	s.HasReply = true
	s.Cost.Add(u.Cost)
	s.Input += u.InputTokens
	s.Output += u.OutputTokens
	s.Cached += u.CachedTokens
	s.Reasoning += u.ReasoningTokens
	s.Total += u.TotalTokens
	if u.InputTokens > 0 && (u.CachedTokens > 0 || s.HasLatestCache) {
		rate := float64(u.CachedTokens) / float64(u.InputTokens) * 100
		if rate < 0 {
			rate = 0
		} else if rate > 100 {
			rate = 100
		}
		s.LatestCacheHitRate = rate
		s.HasLatestCache = true
	}
}

type turnTelemetry struct {
	Cost          sdk.Cost
	TPS           float64
	HasTPS        bool
	TTFT          time.Duration
	HasTTFT       bool
	TotalDuration time.Duration
	Generation    time.Duration
	InputTokens   int
	CachedTokens  int
	OutputTokens  int
	TotalTokens   int
	StallCount    int
	StallDuration time.Duration
}

type telemetryTracker struct {
	cost sdk.Cost
	now  func() time.Time

	active         bool
	runStart       time.Time
	turnStart      time.Time
	lastDeltaAt    time.Time
	inGeneration   bool
	inStall        bool
	hasFirstToken  bool
	ttft           time.Duration
	generationTime time.Duration
	stallCount     int
	stallDuration  time.Duration
	activeTools    int

	estTokens   float64
	samples     []tpsSample
	lastLiveTPS float64
	hasLiveTPS  bool

	inputTokens  int
	cachedTokens int
	outputTokens int
	totalTokens  int
}

func (t *telemetryTracker) currentTime() time.Time {
	if t.now != nil {
		return t.now()
	}
	return time.Now()
}

func (t *telemetryTracker) Reset() {
	nowFn := t.now
	*t = telemetryTracker{now: nowFn}
}

func (t *telemetryTracker) StartRun(at time.Time) {
	if at.IsZero() {
		at = t.currentTime()
	}
	nowFn := t.now
	*t = telemetryTracker{
		now:          nowFn,
		active:       true,
		runStart:     at,
		turnStart:    at,
		inGeneration: true,
	}
}

func estimateDeltaTokens(s string) float64 {
	if s == "" {
		return 0
	}
	n := float64(utf8.RuneCountInString(s)) / 4.0
	if n < 0.25 {
		return 0.25
	}
	return n
}

func (t *telemetryTracker) OnDelta(delta sdk.Delta) {
	if !t.active {
		return
	}
	chunk := delta.Text + delta.Reasoning + delta.Arguments
	if chunk == "" {
		return
	}
	now := t.currentTime()
	if !t.inGeneration {
		t.turnStart = now
		t.lastDeltaAt = time.Time{}
		t.inStall = false
		t.inGeneration = true
		t.samples = t.samples[:0]
	}

	t.estTokens += estimateDeltaTokens(chunk)
	t.samples = append(t.samples, tpsSample{at: now, tokens: t.estTokens})
	cutoff := now.Add(-liveTPSWindow)
	for len(t.samples) > 2 && !t.samples[1].at.After(cutoff) {
		t.samples = t.samples[1:]
	}

	if !t.hasFirstToken {
		t.hasFirstToken = true
		if now.After(t.turnStart) {
			t.ttft = now.Sub(t.turnStart)
		}
		t.lastDeltaAt = now
		return
	}

	if !t.lastDeltaAt.IsZero() {
		gap := now.Sub(t.lastDeltaAt)
		if gap >= stallThreshold {
			if !t.inStall {
				t.stallCount++
			}
			t.inStall = true
			t.stallDuration += gap
		} else {
			t.inStall = false
		}
	}
	t.lastDeltaAt = now
}

func (t *telemetryTracker) OnToolStart() {
	if !t.active {
		return
	}
	now := t.currentTime()
	if t.inGeneration {
		if now.After(t.turnStart) {
			t.generationTime += now.Sub(t.turnStart)
		}
		if w, ok := t.windowTPS(now); ok {
			t.lastLiveTPS = w
			t.hasLiveTPS = true
		}
		t.inGeneration = false
		t.inStall = false
		t.lastDeltaAt = time.Time{}
		t.samples = t.samples[:0]
	}
	t.activeTools++
}

func (t *telemetryTracker) OnToolEnd() {
	if !t.active {
		return
	}
	if t.activeTools > 0 {
		t.activeTools--
	}
	if t.activeTools == 0 && !t.inGeneration {
		t.turnStart = t.currentTime()
		t.inGeneration = true
		t.inStall = false
		t.lastDeltaAt = time.Time{}
	}
}

func (t *telemetryTracker) OnUsage(u sdk.Usage) {
	if !t.active {
		return
	}
	t.inputTokens += u.InputTokens
	t.cachedTokens += u.CachedTokens
	t.outputTokens += u.OutputTokens
	t.totalTokens += u.TotalTokens
	t.cost.Add(u.Cost)
}

func (t *telemetryTracker) windowTPS(now time.Time) (float64, bool) {
	if len(t.samples) < 2 {
		return 0, false
	}
	first := t.samples[0]
	last := t.samples[len(t.samples)-1]
	if now.Sub(last.at) >= liveTPSWindow {
		return 0, true
	}
	elapsed := now.Sub(first.at).Seconds()
	if elapsed <= 0 {
		return 0, false
	}
	tps := (last.tokens - first.tokens) / elapsed
	if tps < 0 {
		tps = 0
	}
	return math.Round(tps*10) / 10, true
}

func (t *telemetryTracker) LiveTPS() (liveTPS, bool) {
	if !t.active || !t.inGeneration {
		if t.hasLiveTPS {
			return liveTPS{TPS: t.lastLiveTPS, Stale: true}, true
		}
		return liveTPS{}, false
	}
	now := t.currentTime()
	if w, ok := t.windowTPS(now); ok {
		return liveTPS{TPS: w, Stale: false}, true
	}
	if t.hasLiveTPS {
		return liveTPS{TPS: t.lastLiveTPS, Stale: true}, true
	}
	return liveTPS{}, false
}

func (t *telemetryTracker) FinishRun() (turnTelemetry, bool) {
	if !t.active {
		return turnTelemetry{}, false
	}
	now := t.currentTime()
	if t.inGeneration && now.After(t.turnStart) {
		t.generationTime += now.Sub(t.turnStart)
	}
	total := time.Duration(0)
	if now.After(t.runStart) {
		total = now.Sub(t.runStart)
	}
	res := turnTelemetry{
		Cost:          t.cost,
		TTFT:          t.ttft,
		HasTTFT:       t.hasFirstToken,
		TotalDuration: total,
		Generation:    t.generationTime,
		InputTokens:   t.inputTokens,
		CachedTokens:  t.cachedTokens,
		OutputTokens:  t.outputTokens,
		TotalTokens:   t.totalTokens,
		StallCount:    t.stallCount,
		StallDuration: t.stallDuration,
	}
	if res.OutputTokens > 0 && res.Generation > 0 {
		res.TPS = math.Round((float64(res.OutputTokens)/res.Generation.Seconds())*10) / 10
		res.HasTPS = true
	}
	hasData := res.HasTTFT || res.TotalTokens > 0 || res.InputTokens > 0 || res.OutputTokens > 0 || res.TotalDuration >= 100*time.Millisecond
	t.Reset()
	return res, hasData
}

func formatTokens(n int) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("%d", n)
	case n < 10_000:
		return fmt.Sprintf("%.1fk", float64(n)/1000.0)
	case n < 1_000_000:
		return fmt.Sprintf("%dk", int(math.Round(float64(n)/1000.0)))
	case n < 10_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000.0)
	default:
		return fmt.Sprintf("%dM", int(math.Round(float64(n)/1_000_000.0)))
	}
}

func formatInputBreakdown(totalInput, cached int) string {
	if cached > 0 {
		uncached := max(0, totalInput-cached)
		return fmt.Sprintf("%s (U %s + R %s)", formatTokens(totalInput), formatTokens(uncached), formatTokens(cached))
	}
	return formatTokens(totalInput)
}

func formatDurationShort(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < time.Minute {
		secs := d.Seconds()
		if secs < 10 {
			return fmt.Sprintf("%.1fs", secs)
		}
		return fmt.Sprintf("%ds", int(secs))
	}
	totalSecs := int(d.Seconds())
	m := totalSecs / 60
	s := totalSecs % 60
	if m < 60 {
		return fmt.Sprintf("%dm %ds", m, s)
	}
	h := m / 60
	m %= 60
	return fmt.Sprintf("%dh %dm %ds", h, m, s)
}

func formatTurnTelemetry(t turnTelemetry, cfg TelemetryConfig, glyphs iconGlyphs) string {
	if !cfg.Enabled {
		return ""
	}
	var parts []string
	if cfg.TPS {
		if t.HasTPS {
			parts = append(parts, accent.Render(fmt.Sprintf("%s TPS %.1f tok/s", glyphs.speed, t.TPS)))
		} else {
			parts = append(parts, muted.Render(fmt.Sprintf("%s TPS —", glyphs.speed)))
		}
	}
	if cfg.TTFT && t.HasTTFT {
		parts = append(parts, primary.Render(fmt.Sprintf("%s TTFT %s", glyphs.latency, formatDurationShort(t.TTFT))))
	}
	if cfg.Duration && t.TotalDuration > 0 {
		parts = append(parts, mint.Render(fmt.Sprintf("%s %s", glyphs.done, formatDurationShort(t.TotalDuration))))
	}
	if cfg.Tokens && (t.InputTokens > 0 || t.OutputTokens > 0 || t.TotalTokens > 0) {
		if label := output.CostLabel(t.Cost); label != "" {
			parts = append(parts, gold.Render(label))
		}
		if t.InputTokens > 0 || t.OutputTokens > 0 {
			parts = append(parts, accent.Render(fmt.Sprintf("%s %s", glyphs.input, formatInputBreakdown(t.InputTokens, t.CachedTokens))))
			parts = append(parts, mint.Render(fmt.Sprintf("%s %s", glyphs.output, formatTokens(t.OutputTokens))))
		} else {
			parts = append(parts, accent.Render(fmt.Sprintf("%s%s %s", glyphs.input, glyphs.output, formatTokens(t.TotalTokens))))
		}
	}
	if cfg.Stalls && t.StallDuration > 0 && t.StallCount > 0 {
		parts = append(parts, gold.Render(fmt.Sprintf("%s stall %dx / %s", glyphs.stall, t.StallCount, formatDurationShort(t.StallDuration))))
	}
	return strings.Join(parts, dim.Render(" | "))
}
