package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AraceaeDai/e-agent/go/internal/output"
	"github.com/charmbracelet/x/ansi"
)

type prioritizedSegment struct {
	text        string
	compactText string
	priority    int
	truncate    func(cur string, maxW int, ellipsis string) string
}

type inlineFooterPair struct {
	topLeft     string
	topRight    string
	bottomLeft  string
	bottomRight string
}

func fitSegmentsByPriority(segs []prioritizedSegment, maxW int, ellipsis string, sepW int) []string {
	type fitItem struct {
		text        string
		compactText string
		priority    int
		w           int
		truncate    func(cur string, maxW int, ellipsis string) string
	}
	if len(segs) == 0 {
		return nil
	}
	if maxW <= 0 {
		return make([]string, len(segs))
	}
	items := make([]fitItem, len(segs))
	for i, s := range segs {
		items[i] = fitItem{
			text:        s.text,
			compactText: s.compactText,
			priority:    s.priority,
			w:           ansi.StringWidth(s.text),
			truncate:    s.truncate,
		}
	}
	totalW := func() int {
		sum := 0
		active := 0
		for _, it := range items {
			if it.text == "" {
				continue
			}
			sum += it.w
			active++
		}
		if active > 1 {
			sum += (active - 1) * sepW
		}
		return sum
	}

	if totalW() > maxW {
		for i := range items {
			if items[i].compactText == "" {
				continue
			}
			cw := ansi.StringWidth(items[i].compactText)
			if cw < items[i].w {
				items[i].text = items[i].compactText
				items[i].w = cw
				if totalW() <= maxW {
					break
				}
			}
		}
	}

	lastTotal := totalW() + 1
	ellW := ansi.StringWidth(ellipsis)
	for totalW() > maxW {
		nowTotal := totalW()
		if nowTotal >= lastTotal {
			worst := -1
			for i := range items {
				if items[i].text != "" && (worst == -1 || items[i].priority < items[worst].priority) {
					worst = i
				}
			}
			if worst == -1 {
				break
			}
			items[worst].text = ""
			items[worst].w = 0
			lastTotal = nowTotal
			continue
		}
		lastTotal = nowTotal
		target := -1
		for i := range items {
			if items[i].text != "" && (target == -1 || items[i].priority < items[target].priority) {
				target = i
			}
		}
		if target == -1 {
			break
		}
		avail := maxW - (nowTotal - items[target].w)
		if avail <= ellW {
			items[target].text = ""
			items[target].w = 0
			continue
		}
		if avail < items[target].w {
			var next string
			if items[target].truncate != nil {
				next = items[target].truncate(items[target].text, avail, ellipsis)
			} else {
				next = ansi.Truncate(items[target].text, avail, ellipsis)
			}
			nw := ansi.StringWidth(next)
			if nw >= items[target].w || nw > avail {
				// Prevent livelock when a custom truncator cannot make progress on wide glyphs.
				items[target].text = ""
				items[target].w = 0
			} else {
				items[target].text = next
				items[target].w = nw
			}
		} else {
			break
		}
	}

	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.text
	}
	return out
}

func formatCwd(root string, format CwdFormat) string {
	root = strings.TrimSpace(root)
	if root == "" {
		return ""
	}
	switch format {
	case CwdFormatBasename:
		base := filepath.Base(root)
		if base == "" || base == "." {
			return root
		}
		return base
	case CwdFormatFull:
		return root
	default:
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return root
		}
		absRoot, err1 := filepath.Abs(root)
		absHome, err2 := filepath.Abs(home)
		if err1 != nil || err2 != nil {
			return root
		}
		rel, err := filepath.Rel(absHome, absRoot)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return root
		}
		if rel == "." {
			return "~"
		}
		return "~" + string(filepath.Separator) + rel
	}
}

func truncatePath(value string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	if ansi.StringWidth(value) <= maxW {
		return value
	}
	if maxW <= 1 {
		return ansi.Truncate(value, maxW, "…")
	}
	sep := "/"
	if strings.Contains(value, "\\") && !strings.Contains(value, "/") {
		sep = "\\"
	}
	parts := strings.Split(value, sep)
	if len(parts) <= 1 {
		return ansi.Truncate(value, maxW, "…")
	}
	head := parts[0]
	tailParts := parts[1:]
	if head == "" && len(tailParts) > 0 {
		head = sep + tailParts[0]
		tailParts = tailParts[1:]
	}
	prefix := head + sep + "…" + sep
	prefixW := ansi.StringWidth(prefix)
	if prefixW >= maxW-1 {
		return ansi.Truncate(value, maxW, "…")
	}
	tailBudget := maxW - prefixW
	var kept []string
	keptW := 0
	for i := len(tailParts) - 1; i >= 0; i-- {
		seg := tailParts[i]
		if seg == "" {
			continue
		}
		add := ansi.StringWidth(seg)
		if len(kept) > 0 {
			add += 1
		}
		if keptW+add > tailBudget {
			break
		}
		kept = append([]string{seg}, kept...)
		keptW += add
	}
	if len(kept) == 0 {
		last := tailParts[len(tailParts)-1]
		return ansi.Truncate(prefix+last, maxW, "…")
	}
	return prefix + strings.Join(kept, sep)
}

func truncateBranch(branch string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	return ansi.Truncate(single(branch), maxW, "…")
}

func shortHostName() string {
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	h, _, _ = strings.Cut(h, ".")
	return single(h)
}

func renderContextBarSegment(estimate, window int, maxW int, glyphs iconGlyphs, mode IconMode, showBar bool) (full, compact string) {
	if window <= 0 {
		return "", ""
	}
	pct := float64(estimate) / float64(window) * 100
	if pct < 0 {
		pct = 0
	} else if pct > 999 {
		pct = 999
	}
	st := stressStyle(pct)
	pctText := st.Render(fmt.Sprintf("%.1f%%", pct))
	ratio := primary.Render(formatTokens(estimate)) + dim.Render("/") + primary.Render(formatTokens(window))
	if !showBar {
		return pctText + dim.Render(" · ") + ratio, pctText
	}
	icon := st.Render(glyphs.context)
	compact = icon + " " + pctText
	reserved := ansi.StringWidth(icon) + ansi.StringWidth(pctText) + ansi.StringWidth(ratio) + 7
	barW := max(4, min(12, maxW-reserved))
	filled := int((pct/100)*float64(barW) + 0.5)
	if filled < 0 {
		filled = 0
	} else if filled > barW {
		filled = barW
	}
	fillCh, emptyCh := "█", "░"
	if resolveIconMode(mode) == IconModeASCII {
		fillCh, emptyCh = "#", "-"
	}
	bar := dim.Render("[") + st.Render(strings.Repeat(fillCh, filled)) + dim.Render(strings.Repeat(emptyCh, barW-filled)) + dim.Render("]")
	full = icon + " " + bar + " " + pctText + dim.Render(" · ") + ratio
	return full, compact
}

func renderGitSegment(st gitStatus, glyphs iconGlyphs, cfg FooterSegmentsConfig) (prioritizedSegment, bool) {
	var identity, compactIdentity string
	branchPrefix := cyan.Render(glyphs.git) + " "
	if cfg.GitBranch {
		if st.Branch != "" {
			identity = branchPrefix + cyan.Render(single(st.Branch))
			compactIdentity = branchPrefix + cyan.Render(truncateBranch(st.Branch, 20))
		} else if st.Detached {
			identity = gold.Render(glyphs.git + " HEAD")
			if cfg.GitCommit && st.OID != "" {
				identity += " " + dim.Render(single(st.OID))
			}
			compactIdentity = identity
			if cfg.GitCommit && st.OID != "" && st.Tag != "" {
				identity += " " + dim.Render(single(st.Tag))
			}
		}
	}

	statusContent := ""
	if cfg.GitStatus {
		var flags []string
		addFlag := func(count int, g string, fn func(string) string) {
			if count > 0 {
				flags = append(flags, fn(fmt.Sprintf("%s%d", g, count)))
			}
		}
		addFlag(st.Conflicted, glyphs.conflicted, func(s string) string { return red.Render(s) })
		addFlag(st.Deleted, glyphs.deleted, func(s string) string { return red.Render(s) })
		addFlag(st.Modified, glyphs.modified, func(s string) string { return gold.Render(s) })
		addFlag(st.Renamed, glyphs.renamed, func(s string) string { return gold.Render(s) })
		addFlag(st.Staged, glyphs.staged, func(s string) string { return mint.Render(s) })
		addFlag(st.Untracked, glyphs.untracked, func(s string) string { return muted.Render(s) })
		addFlag(st.Stashed, glyphs.stashed, func(s string) string { return muted.Render(s) })
		switch {
		case st.Ahead > 0 && st.Behind > 0:
			flags = append(flags, gold.Render(fmt.Sprintf("%s%d/%d", glyphs.diverged, st.Ahead, st.Behind)))
		case st.Ahead > 0:
			flags = append(flags, mint.Render(fmt.Sprintf("%s%d", glyphs.ahead, st.Ahead)))
		case st.Behind > 0:
			flags = append(flags, gold.Render(fmt.Sprintf("%s%d", glyphs.behind, st.Behind)))
		}
		statusContent = strings.Join(flags, " ")
	}

	status := ""
	if statusContent != "" {
		status = dim.Render("[") + statusContent + dim.Render("]")
	}
	combine := func(id string) string {
		if id == "" {
			return status
		}
		if status == "" {
			return id
		}
		return id + " " + status
	}
	text := combine(identity)
	if text == "" {
		return prioritizedSegment{}, false
	}
	branch := st.Branch
	return prioritizedSegment{
		text:        text,
		compactText: combine(compactIdentity),
		priority:    1,
		truncate: func(cur string, maxW int, ellipsis string) string {
			budget := min(maxW, ansi.StringWidth(cur))
			if budget <= ansi.StringWidth(ellipsis) {
				return ""
			}
			if status != "" && ansi.StringWidth(status) > budget {
				return dim.Render("[") + ansi.Truncate(statusContent, max(1, budget-2), ellipsis) + dim.Render("]")
			}
			idBudget := budget - ansi.StringWidth(status)
			if status != "" {
				idBudget--
			}
			if compactIdentity != "" && ansi.StringWidth(compactIdentity) <= idBudget {
				return combine(compactIdentity)
			}
			if branch != "" {
				bBudget := idBudget - ansi.StringWidth(branchPrefix)
				if bBudget > ansi.StringWidth(ellipsis) {
					return combine(branchPrefix + cyan.Render(truncateBranch(branch, bBudget)))
				}
			}
			if status != "" {
				return status
			}
			return ansi.Truncate(identity, budget, ellipsis)
		},
	}, true
}

func (m *model) effectiveWindow() int {
	if m.window > 0 {
		return m.window
	}
	if m.agent != nil && m.agent.Window > 0 {
		return m.agent.Window
	}
	return 0
}

func (m *model) renderFooterRows(w int, inlineMode bool) (row1, row2 string, embedded inlineFooterPair) {
	cfg := m.uiCfg
	seg := cfg.FooterSegments
	glyphs := resolveGlyphs(cfg.IconMode)
	spacing := seg.NerdIconSpacing

	var leftSegs []prioritizedSegment
	var topEmbeddedLeft, topEmbeddedRight []prioritizedSegment

	if seg.Cwd && strings.TrimSpace(m.root) != "" {
		fullCwd := formatCwd(m.root, cfg.FooterCwdFormat)
		baseCwd := formatCwd(m.root, CwdFormatBasename)
		prefix := cyan.Render(spaceNerdIcon(glyphs.cwd, spacing)) + " "
		cwdSeg := prioritizedSegment{
			text:        prefix + accent.Render(fullCwd),
			compactText: prefix + accent.Render(baseCwd),
			priority:    4,
			truncate: func(cur string, maxW int, ellipsis string) string {
				pw := maxW - ansi.StringWidth(prefix)
				if pw <= ansi.StringWidth(ellipsis) {
					return ansi.Truncate(prefix+accent.Render(baseCwd), maxW, ellipsis)
				}
				return prefix + accent.Render(truncatePath(fullCwd, pw))
			},
		}
		leftSegs = append(leftSegs, cwdSeg)
		topEmbeddedRight = append(topEmbeddedRight, cwdSeg)
	}

	if seg.Hostname {
		if h := shortHostName(); h != "" {
			hs := prioritizedSegment{
				text:     dim.Render(spaceNerdIcon(glyphs.host, spacing)) + " " + accent.Render(h),
				priority: 3,
			}
			leftSegs = append(leftSegs, hs)
			topEmbeddedRight = append(topEmbeddedRight, hs)
		}
	}

	sid := m.runningSessionID
	if !m.busy && m.agent != nil {
		sid = m.agent.ID
	}
	if seg.SessionID && sid != "" {
		if len(sid) > 12 {
			sid = sid[:12]
		}
		ss := prioritizedSegment{
			text:     dim.Render(spaceNerdIcon(glyphs.session, spacing)) + " " + muted.Render(sid),
			priority: 2,
		}
		leftSegs = append(leftSegs, ss)
		topEmbeddedLeft = append(topEmbeddedLeft, ss)
	}

	if gSeg, ok := renderGitSegment(m.gitState, glyphs, seg); ok {
		leftSegs = append(leftSegs, gSeg)
		topEmbeddedLeft = append(topEmbeddedLeft, gSeg)
	}

	if seg.Runtime && m.runtimeInfo != nil {
		sym := spaceNerdIcon(runtimeSymbol(m.runtimeInfo.Name, cfg.IconMode), spacing)
		rt := mint.Render(sym)
		if m.runtimeInfo.Version != "" {
			rt += " " + muted.Render(single(m.runtimeInfo.Version))
		}
		rs := prioritizedSegment{text: rt, priority: 0}
		leftSegs = append(leftSegs, rs)
		topEmbeddedRight = append(topEmbeddedRight, rs)
	}

	if m.busy && !m.busySince.IsZero() {
		elapsed := formatDurationShort(time.Since(m.busySince))
		base := accent.Render(spaceNerdIcon(glyphs.working, spacing)) + " " + dim.Render("working") + " " + accent.Render(elapsed)
		text := base
		var compact string
		if seg.LiveTPS {
			if lt, ok := m.telemetry.LiveTPS(); ok {
				speedStyle := accent
				if lt.Stale {
					speedStyle = dim
				}
				text = base + dim.Render(" · ") + speedStyle.Render(fmt.Sprintf("%s ~%d tok/s", glyphs.speed, int(lt.TPS+0.5)))
				compact = base
			}
		}
		ts := prioritizedSegment{text: text, compactText: compact, priority: 3}
		leftSegs = append(leftSegs, ts)
		topEmbeddedRight = append(topEmbeddedRight, ts)
	} else if m.lastDoneDuration > 0 {
		doneText := mint.Render(spaceNerdIcon(glyphs.done, spacing)+" done") + " " + primary.Render(formatDurationShort(m.lastDoneDuration))
		ds := prioritizedSegment{text: doneText, priority: 3}
		leftSegs = append(leftSegs, ds)
		topEmbeddedRight = append(topEmbeddedRight, ds)
	}

	hasContext := false
	if seg.Context {
		if ctxFull, ctxCompact := renderContextBarSegment(m.estimate, m.effectiveWindow(), w, glyphs, cfg.IconMode, seg.ContextBar); ctxFull != "" {
			hasContext = true
			cs := prioritizedSegment{text: ctxFull, compactText: ctxCompact, priority: 0}
			leftSegs = append(leftSegs, cs)
			topEmbeddedRight = append(topEmbeddedRight, cs)
		}
	}

	fitted := fitSegmentsByPriority(leftSegs, w, "…", 2)
	ctxStr := ""
	if hasContext && len(fitted) > 0 {
		ctxStr = fitted[len(fitted)-1]
		fitted = fitted[:len(fitted)-1]
	}
	var keptLeft []string
	for _, s := range fitted {
		if s != "" {
			keptLeft = append(keptLeft, s)
		}
	}
	leftRow1 := strings.Join(keptLeft, "  ")
	if ctxStr != "" {
		row1 = pair(leftRow1, ctxStr, w)
		if ansi.StringWidth(leftRow1)+ansi.StringWidth(ctxStr)+2 > w {
			if ansi.StringWidth(ctxStr) <= w {
				row1 = ctxStr
			}
		}
	} else {
		row1 = ansi.Truncate(leftRow1, w, "…")
	}

	// Build Row 2 left (model + mode + reasoning + AI review badge).
	modelParts := []string{cyan.Render(spaceNerdIcon(glyphs.model, spacing)) + " " + accent.Render(single(m.name))}
	switch {
	case m.planMode:
		modelParts = append(modelParts, gold.Render("● [Plan 只读]"))
	case inlineMode:
		modelParts = append(modelParts, cyan.Render("● inline"))
	default:
		modelParts = append(modelParts, mint.Render("● build"))
	}
	if r := strings.TrimSpace(m.reasoningMode); r != "" {
		modelParts = append(modelParts, effortStyle(r).Render(spaceNerdIcon(glyphs.thinking, spacing)+" "+r))
	}
	if m.project.Enabled() {
		modelParts = append(modelParts, cyan.Render("[AI 审批]"))
	}
	modelBlock := strings.Join(modelParts, dim.Render(" · "))

	// Keep the session estimate visible even with token details disabled.
	cost := output.FooterCost(m.sessionUsage.Cost)
	if cost == "" {
		switch {
		case m.sessionUsage.Cost.Unpriced > 0:
			cost = "费用未计价"
		case m.sessionUsage.HasReply:
			cost = "费用 —"
		default:
			cost = "$0.000"
		}
		if strings.HasPrefix(m.name, "chatgpt/") {
			cost += " (订阅)"
		}
	}
	rightBlock := gold.Render(cost)
	showUsage := seg.Tokens && (m.sessionUsage.Total > 0 || m.sessionUsage.Input > 0 || m.sessionUsage.Output > 0 || m.tokens > 0)
	if showUsage {
		statParts := []string{rightBlock}
		if m.sessionUsage.Input > 0 || m.sessionUsage.Output > 0 {
			statParts = append(statParts, accent.Render(fmt.Sprintf("%s %s", glyphs.input, formatInputBreakdown(m.sessionUsage.Input, m.sessionUsage.Cached))))
			statParts = append(statParts, mint.Render(fmt.Sprintf("%s %s", glyphs.output, formatTokens(m.sessionUsage.Output))))
		} else {
			statParts = append(statParts, accent.Render(fmt.Sprintf("%s%s %s", glyphs.input, glyphs.output, formatTokens(max(m.sessionUsage.Total, m.tokens)))))
		}
		if m.sessionUsage.HasLatestCache {
			cs := cacheHitStyle(m.sessionUsage.LatestCacheHitRate)
			statParts = append(statParts, cs.Render(fmt.Sprintf("%s %.1f%%", glyphs.cacheHit, m.sessionUsage.LatestCacheHitRate)))
		}
		if m.reasoning > 0 {
			statParts = append(statParts, muted.Render(fmt.Sprintf("%s %s", glyphs.thinking, formatTokens(m.reasoning))))
		}
		rightBlock = strings.Join(statParts, dim.Render(" | "))
	} else if hint := m.footerHint(inlineMode); ansi.StringWidth(modelBlock)+ansi.StringWidth(rightBlock)+ansi.StringWidth(hint)+5 <= w {
		rightBlock += dim.Render(" | " + hint)
	}

	if ansi.StringWidth(modelBlock)+ansi.StringWidth(rightBlock)+2 > w {
		availLeft := w - ansi.StringWidth(rightBlock) - 2
		if availLeft >= 10 {
			row2 = pair(ansi.Truncate(modelBlock, availLeft, "…"), rightBlock, w)
		} else {
			row2 = ansi.Truncate(rightBlock, w, "…")
		}
	} else {
		row2 = pair(modelBlock, rightBlock, w)
	}

	// Build compact top/bottom segments for embedded border mode.
	embBudget := max(1, w-8)
	embAll := append(append([]prioritizedSegment{}, topEmbeddedLeft...), topEmbeddedRight...)
	embFitted := fitSegmentsByPriority(embAll, embBudget, "…", 3)
	var elParts, erParts []string
	for i, s := range embFitted {
		if s == "" {
			continue
		}
		if i < len(topEmbeddedLeft) {
			elParts = append(elParts, s)
		} else {
			erParts = append(erParts, s)
		}
	}
	embedded = inlineFooterPair{
		topLeft:     strings.Join(elParts, dim.Render(" · ")),
		topRight:    strings.Join(erParts, dim.Render(" · ")),
		bottomLeft:  modelBlock,
		bottomRight: rightBlock,
	}
	return row1, row2, embedded
}
