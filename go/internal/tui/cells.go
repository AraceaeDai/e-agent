package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/AraceaeDai/e-agent/go/internal/output"
	"github.com/charmbracelet/x/ansi"
)

type cellKind int

const (
	cellMessage cellKind = iota
	cellReasoning
	cellTool
)

type renderOptions struct {
	expanded  bool
	toolView  ToolViewStyle
	iconMode  IconMode
	peekLines int
	tickFrame int
}

type item struct {
	cache                         *renderedItem
	kind                          cellKind
	label, body, args, id, detail string
	parentID                      string
	startedAt                     time.Time
	duration                      time.Duration
	done                          bool
}

type mdState struct {
	inCode   bool
	codeLang string
}

type renderedItem struct {
	width                     int
	expanded, done            bool
	toolView                  ToolViewStyle
	iconMode                  IconMode
	peekLines                 int
	duration                  time.Duration
	kind                      cellKind
	label, body, args, detail string
	parentID                  string
	committedBytes            int
	committedLines            []string
	md                        mdState
	lines                     []string
}

func invalidateItemCaches(items []item) {
	for i := range items {
		items[i].cache = nil
	}
}

func (m *model) currentRenderOptions() renderOptions {
	return renderOptions{
		expanded:  m.expanded,
		toolView:  m.uiCfg.ToolView,
		iconMode:  m.uiCfg.IconMode,
		peekLines: m.uiCfg.ThinkingPeekLines,
		tickFrame: m.tickFrame,
	}
}

// renderTranscriptSlice renders a contiguous slice of items into terminal lines,
// collapsing consecutive successful read-only exploration tool calls when collapsed.
func renderTranscriptSlice(items []item, w int, opts renderOptions) []string {
	var lines []string
	for i := 0; i < len(items); {
		if !opts.expanded && isGroupableReadOnly(items[i]) {
			parent := items[i].parentID
			j := i + 1
			for j < len(items) && isGroupableReadOnly(items[j]) && items[j].parentID == parent {
				j++
			}
			if j-i >= 2 {
				lines = append(lines, renderReadOnlyGroup(items[i:j], w, parent)...)
				i = j
				continue
			}
		}
		lines = append(lines, ensureRendered(&items[i], w, opts)...)
		i++
	}
	return lines
}

func isReadOnlyTool(name string) bool {
	switch name {
	case "read_file", "search", "list_files", "read_skill":
		return true
	default:
		return false
	}
}

func isGroupableReadOnly(it item) bool {
	return it.kind == cellTool && it.id != "" && it.done && isReadOnlyTool(it.body) && !strings.HasPrefix(it.detail, "error:")
}

func renderReadOnlyGroup(group []item, w int, parentID string) []string {
	innerW := w
	if parentID != "" {
		innerW = max(1, w-4)
	}
	var parts []string
	limit := min(3, len(group))
	for i := 0; i < limit; i++ {
		s := single(group[i].body)
		if group[i].args != "" {
			s += " " + single(group[i].args)
		}
		parts = append(parts, s)
	}
	summary := strings.Join(parts, " · ")
	if len(group) > limit {
		summary += fmt.Sprintf(" … +%d", len(group)-limit)
	}
	head := muted.Render("◇") + " " + peach.Render(fmt.Sprintf("已探索 %d 项", len(group)))
	avail := max(1, innerW-ansi.StringWidth(head)-2)
	if summary != "" {
		head += "  " + dim.Render(ansi.Truncate(summary, avail, "…"))
	}
	lines := []string{ansi.Truncate(head, innerW, "…")}
	if parentID != "" {
		return wrapSubagentPrefix(lines)
	}
	return lines
}

func ensureRendered(it *item, w int, opts renderOptions) []string {
	liveAnimated := !it.done && (it.kind == cellReasoning || it.kind == cellTool)
	c := it.cache
	if !liveAnimated && c != nil && c.width == w && c.expanded == opts.expanded && c.done == it.done &&
		c.toolView == opts.toolView && c.iconMode == opts.iconMode && c.peekLines == opts.peekLines &&
		c.duration == it.duration && c.kind == it.kind && c.label == it.label && c.body == it.body &&
		c.args == it.args && c.detail == it.detail && c.parentID == it.parentID {
		return c.lines
	}

	if it.kind == cellMessage && it.label == "e-agent" && !it.done {
		innerW := w
		if it.parentID != "" {
			innerW = max(1, w-4)
		}
		bodyW := max(1, innerW-2)
		reuse := c != nil && c.width == w && c.expanded == opts.expanded && !c.done &&
			c.kind == it.kind && c.label == it.label && c.parentID == it.parentID &&
			strings.HasPrefix(it.body, c.body)
		if !reuse {
			c = &renderedItem{
				width:     w,
				expanded:  opts.expanded,
				toolView:  opts.toolView,
				iconMode:  opts.iconMode,
				peekLines: opts.peekLines,
				done:      false,
				kind:      it.kind,
				label:     it.label,
				parentID:  it.parentID,
			}
		}
		if lastNL := strings.LastIndexByte(it.body, '\n'); lastNL >= c.committedBytes {
			chunk := it.body[c.committedBytes:lastNL]
			for _, rawLine := range strings.Split(chunk, "\n") {
				c.committedLines = append(c.committedLines, renderMarkdownLine(rawLine, bodyW, &c.md)...)
			}
			c.committedBytes = lastNL + 1
		}
		tail := it.body[c.committedBytes:]
		tailLines := renderStreamingTail(tail, bodyW, c.md, len(c.committedLines) == 0)
		bodyLines := make([]string, 0, len(c.committedLines)+len(tailLines))
		bodyLines = append(bodyLines, c.committedLines...)
		bodyLines = append(bodyLines, tailLines...)
		lines := assembleMessageCell(it.label, it.parentID, bodyLines)
		c.body = it.body
		c.lines = lines
		it.cache = c
		return c.lines
	}

	lines := it.render(w, opts)
	if !liveAnimated {
		it.cache = &renderedItem{
			width:     w,
			expanded:  opts.expanded,
			done:      it.done,
			toolView:  opts.toolView,
			iconMode:  opts.iconMode,
			peekLines: opts.peekLines,
			duration:  it.duration,
			kind:      it.kind,
			label:     it.label,
			body:      it.body,
			args:      it.args,
			detail:    it.detail,
			parentID:  it.parentID,
			lines:     lines,
		}
	}
	return lines
}

func (it item) render(w int, opts renderOptions) []string {
	innerW := w
	if it.parentID != "" {
		innerW = max(1, w-4)
	}
	var lines []string
	switch {
	case it.kind == cellReasoning:
		lines = it.renderReasoning(innerW, opts)
	case it.kind == cellTool || it.id != "":
		if opts.toolView == ToolViewClassic {
			lines = it.renderToolClassic(innerW, opts.expanded)
		} else {
			lines = it.renderToolCompact(innerW, opts)
		}
	default:
		lines = it.renderMessage(innerW)
	}
	if it.parentID != "" {
		return wrapSubagentPrefix(lines)
	}
	return lines
}

func wrapSubagentPrefix(lines []string) []string {
	if len(lines) == 0 {
		return nil
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		switch {
		case i == 0:
			out[i] = muted.Render("  └ ") + l
		case i == len(lines)-1 && l == "":
			out[i] = ""
		default:
			out[i] = muted.Render("  │ ") + l
		}
	}
	return out
}

func assembleMessageCell(label, parentID string, bodyLines []string) []string {
	lines := make([]string, 0, len(bodyLines)+2)
	if label == "e-agent" {
		if len(bodyLines) == 0 {
			lines = append(lines, violet.Render("• "))
		} else {
			for i, l := range bodyLines {
				prefix := "  "
				if i == 0 {
					prefix = violet.Render("• ")
				}
				lines = append(lines, prefix+l)
			}
		}
	} else {
		tone := messageLabelTone(label)
		lines = append(lines, tone.Bold(true).Render(label))
		lines = append(lines, bodyLines...)
	}
	lines = append(lines, "")
	if parentID != "" {
		return wrapSubagentPrefix(lines)
	}
	return lines
}

func messageLabelTone(label string) lipgloss.Style {
	switch label {
	case "提醒", "未完成", "未发送":
		return red
	case "你":
		return primary
	case "e-agent":
		return primary
	default:
		return muted
	}
}

func (it item) renderMessage(w int) []string {
	if it.label == "你" {
		innerW := max(1, w-2)
		wrapped := prosePlain(it.body, innerW)
		if len(wrapped) == 0 {
			wrapped = []string{""}
		}
		lines := make([]string, 0, len(wrapped)+1)
		for i, part := range wrapped {
			prefix := "  "
			if i == 0 {
				prefix = accent.Bold(true).Render("› ")
			}
			lines = append(lines, paintSurfaceLine(prefix+primary.Render(part), w, userBgR, userBgG, userBgB))
		}
		return append(lines, "")
	}
	if it.label == "e-agent" {
		bodyLines := prose(it.body, max(1, w-2), true)
		if len(bodyLines) == 0 {
			bodyLines = []string{""}
		}
		lines := make([]string, 0, len(bodyLines)+1)
		for i, part := range bodyLines {
			prefix := "  "
			if i == 0 {
				prefix = violet.Render("• ")
			}
			lines = append(lines, prefix+part)
		}
		return append(lines, "")
	}
	dot := dim.Render("• ")
	tone := muted
	if it.label == "提醒" || it.label == "未完成" || it.label == "未发送" {
		dot = red.Render("• ")
		tone = red
	}
	lines := []string{dot + tone.Bold(true).Render(it.label)}
	for _, part := range prose(it.body, max(1, w-2), false) {
		lines = append(lines, "  "+muted.Render(part))
	}
	return append(lines, "")
}

func prosePlain(body string, w int) []string {
	var out []string
	for _, line := range strings.Split(clean(body), "\n") {
		out = append(out, wrap(line, w)...)
	}
	return out
}

func (it item) renderReasoning(w int, opts renderOptions) []string {
	cleaned := strings.TrimRight(clean(it.body), "\n")
	glyphs := resolveGlyphs(opts.iconMode)
	if opts.expanded {
		lines := []string{muted.Bold(true).Render("思考")}
		if cleaned == "" {
			lines = append(lines, muted.Render("│ "))
		} else {
			for _, rawLine := range strings.Split(cleaned, "\n") {
				for _, part := range wrap(rawLine, max(1, w-2)) {
					lines = append(lines, muted.Render("│ ")+muted.Render(part))
				}
			}
		}
		return append(lines, "")
	}
	if !it.done {
		if opts.peekLines <= 0 {
			return []string{ansi.Truncate(muted.Render(glyphs.thinking+" 思考中…"), w, "…")}
		}
		spin := spinnerFrames[opts.tickFrame%len(spinnerFrames)]
		marker := glyphs.thinking + " 思考中 " + spin
		markerW := ansi.StringWidth(marker) + 1
		contentW := max(1, w-markerW)
		indent := strings.Repeat(" ", markerW)
		var nonEmpty []string
		for _, l := range strings.Split(cleaned, "\n") {
			if t := strings.TrimSpace(l); t != "" {
				nonEmpty = append(nonEmpty, t)
			}
		}
		if len(nonEmpty) == 0 {
			return []string{ansi.Truncate(accent.Render(marker), w, "…")}
		}
		if opts.peekLines == 1 {
			tail := tailClip(nonEmpty[len(nonEmpty)-1], contentW)
			return []string{ansi.Truncate(accent.Render(marker)+" "+muted.Render(tail), w, "…")}
		}
		if len(nonEmpty) >= 2 {
			first := tailClip(nonEmpty[len(nonEmpty)-2], contentW)
			second := tailClip(nonEmpty[len(nonEmpty)-1], contentW)
			return []string{
				ansi.Truncate(accent.Render(marker)+" "+muted.Render(first), w, "…"),
				ansi.Truncate(indent+muted.Render(second), w, "…"),
			}
		}
		wrapped := wrap(nonEmpty[0], contentW)
		if len(wrapped) >= 2 {
			return []string{
				ansi.Truncate(accent.Render(marker)+" "+muted.Render(wrapped[len(wrapped)-2]), w, "…"),
				ansi.Truncate(indent+muted.Render(wrapped[len(wrapped)-1]), w, "…"),
			}
		}
		return []string{ansi.Truncate(accent.Render(marker)+" "+muted.Render(wrapped[0]), w, "…")}
	}
	rawLines := strings.Split(cleaned, "\n")
	first := ""
	for _, l := range rawLines {
		if t := strings.TrimSpace(l); t != "" {
			first = t
			break
		}
	}
	head := mint.Render(glyphs.done) + " " + muted.Render("已思考")
	if first != "" {
		preview := ansi.Truncate(first, max(1, w/2), "…")
		head += dim.Render(" · ") + muted.Render(preview)
	}
	if len(rawLines) > 1 {
		head += dim.Render(fmt.Sprintf(" · 共 %d 行", len(rawLines)))
	}
	return []string{ansi.Truncate(head, w, "…")}
}

func tailClip(s string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= maxW {
		return s
	}
	runes := []rune(s)
	budget := max(1, maxW-1)
	w := 0
	start := len(runes)
	for i := len(runes) - 1; i >= 0; i-- {
		rw := ansi.StringWidth(string(runes[i]))
		if w+rw > budget {
			break
		}
		w += rw
		start = i
	}
	return "…" + string(runes[start:])
}

func toolDisplayLabel(name string) string {
	switch name {
	case "read_file":
		return "Read"
	case "edit_file":
		return "Edit"
	case "multi_edit":
		return "MultiEdit"
	case "write_file":
		return "Write"
	case "run_command":
		return "Run"
	case "read_output":
		return "ReadOutput"
	case "search":
		return "Search"
	case "list_files":
		return "List"
	case "read_skill":
		return "Skill"
	case "subagent":
		return "Subagent"
	case "batch_map":
		return "BatchMap"
	default:
		return single(name)
	}
}

func countNonEmptyLines(s string) int {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return 0
	}
	return strings.Count(trimmed, "\n") + 1
}

func firstNonEmptyLine(s string) string {
	for _, l := range strings.Split(clean(s), "\n") {
		if t := strings.TrimSpace(l); t != "" {
			return t
		}
	}
	return ""
}

func (it item) renderToolCompact(w int, opts renderOptions) []string {
	glyphs := resolveGlyphs(opts.iconMode)
	isDiffTool := it.body == "edit_file" || it.body == "multi_edit" || it.body == "write_file"
	isError := it.done && strings.HasPrefix(it.detail, "error:")

	var cmdResult struct {
		Exit           *int
		Stdout, Stderr string
	}
	isCmdJSON := it.done && it.body == "run_command" && json.Unmarshal([]byte(it.detail), &cmdResult) == nil && cmdResult.Exit != nil
	if isCmdJSON && *cmdResult.Exit != 0 {
		isError = true
	}

	dotStyle := mint
	titleStyle := dim
	if !it.done {
		if opts.tickFrame%2 == 0 {
			dotStyle = gold
		} else {
			dotStyle = accent
		}
		titleStyle = primary.Bold(true)
	} else if isError {
		dotStyle = red
		titleStyle = red.Bold(true)
	}

	label := toolDisplayLabel(it.body)
	head := dotStyle.Render(glyphs.toolCall) + " " + titleStyle.Render(label)
	if it.args != "" {
		argStyle := dim
		if !it.done || isError {
			argStyle = muted
		}
		head += argStyle.Render("(" + single(it.args) + ")")
	}
	lines := []string{ansi.Truncate(head, w, "…")}

	gutter := "  " + dim.Render(glyphs.toolResult) + "  "
	indent := "  " + strings.Repeat(" ", ansi.StringWidth(glyphs.toolResult)) + "  "
	gutterW := ansi.StringWidth(gutter)
	innerW := max(1, w-gutterW)

	if opts.expanded {
		expGutter := "  " + dim.Render("│") + "  "
		expW := max(1, w-ansi.StringWidth(expGutter))
		if it.detail != "" {
			if (isDiffTool || isUnifiedDiff(it.detail)) && !strings.HasPrefix(it.detail, "error:") {
				for _, l := range renderDiffLines(it.detail, expW) {
					lines = append(lines, expGutter+l)
				}
			} else {
				for _, l := range prose(it.detail, expW, false) {
					lines = append(lines, expGutter+l)
				}
			}
		}
		return lines
	}

	if !it.done {
		var liveLines []string
		if it.detail != "" {
			allLive := prose(strings.TrimRight(it.detail, "\n"), innerW, false)
			const maxLive = 3
			if len(allLive) > maxLive {
				allLive = allLive[len(allLive)-maxLive:]
			}
			liveLines = allLive
		}
		runLabel := "Running…"
		if !it.startedAt.IsZero() {
			if d := time.Since(it.startedAt); d >= 100*time.Millisecond {
				runLabel += " " + formatDurationShort(d)
			}
		}
		if len(liveLines) == 0 {
			lines = append(lines, gutter+gold.Render(runLabel))
		} else {
			for i, l := range liveLines {
				prefix := indent
				if i == 0 {
					prefix = gutter
				}
				lines = append(lines, prefix+muted.Render(l))
			}
			lines = append(lines, indent+gold.Render(runLabel))
		}
		return lines
	}

	durSuffix := ""
	if it.duration >= 10*time.Millisecond {
		durSuffix = " · " + formatDurationShort(it.duration)
	}

	if isCmdJSON {
		combined := strings.TrimSpace(cmdResult.Stdout + "\n" + cmdResult.Stderr)
		if *cmdResult.Exit == 0 {
			n := countNonEmptyLines(combined)
			summary := "no output"
			if n == 1 {
				summary = "1 line"
			} else if n > 1 {
				summary = fmt.Sprintf("%d lines", n)
			}
			lines = append(lines, ansi.Truncate(gutter+dim.Render("Done · "+summary+durSuffix), w, "…"))
		} else {
			errLine := firstNonEmptyLine(cmdResult.Stderr)
			if errLine == "" {
				errLine = firstNonEmptyLine(cmdResult.Stdout)
			}
			msg := fmt.Sprintf("Exit %d", *cmdResult.Exit)
			if errLine != "" {
				msg += " · " + errLine
			}
			lines = append(lines, ansi.Truncate(gutter+red.Render(msg+durSuffix), w, "…"))
		}
		return lines
	}

	if strings.HasPrefix(it.detail, "error:") {
		errMsg := firstNonEmptyLine(strings.TrimPrefix(it.detail, "error:"))
		if errMsg == "" {
			errMsg = "failed"
		}
		lines = append(lines, ansi.Truncate(gutter+red.Render(errMsg+durSuffix), w, "…"))
		return lines
	}

	if isDiffTool && isUnifiedDiff(it.detail) {
		sum := diffSummaryStyled(it.detail)
		if sum == "" {
			sum = dim.Render("updated")
		}
		lines = append(lines, ansi.Truncate(gutter+sum+dim.Render(durSuffix), w, "…"))
		diffLines := renderDiffLines(it.detail, innerW)
		const maxPreview = 8
		limit := min(maxPreview, len(diffLines))
		for i := 0; i < limit; i++ {
			lines = append(lines, indent+diffLines[i])
		}
		if len(diffLines) > maxPreview {
			lines = append(lines, ansi.Truncate(indent+dim.Render(fmt.Sprintf("… +%d 行 (Ctrl+O 展开)", len(diffLines)-maxPreview)), w, "…"))
		}
		return lines
	}

	var summary string
	switch it.body {
	case "read_file":
		n := countNonEmptyLines(it.detail)
		if n == 1 {
			summary = "1 line"
		} else {
			summary = fmt.Sprintf("%d lines", n)
		}
	case "search":
		n := countNonEmptyLines(it.detail)
		if n == 0 {
			summary = "no matches"
		} else if n == 1 {
			summary = "1 match"
		} else {
			summary = fmt.Sprintf("%d matches", n)
		}
	case "list_files":
		n := countNonEmptyLines(it.detail)
		if n == 0 {
			summary = "empty"
		} else if n == 1 {
			summary = "1 entry"
		} else {
			summary = fmt.Sprintf("%d entries", n)
		}
	default:
		first := firstNonEmptyLine(it.detail)
		if first == "" {
			summary = "Done"
		} else {
			summary = ansi.Truncate(first, max(1, min(innerW, w/2)), "…")
		}
	}
	lines = append(lines, ansi.Truncate(gutter+dim.Render(summary+durSuffix), w, "…"))
	return lines
}

func (it item) renderToolClassic(w int, expanded bool) []string {
	mark := gold.Render("●")
	if it.done {
		mark = muted.Render("◇")
	}
	detail := it.detail
	diffBadge := ""
	isDiffTool := it.body == "edit_file" || it.body == "multi_edit" || it.body == "write_file"
	if it.done && it.body == "run_command" {
		var result struct {
			Exit           *int
			Stdout, Stderr string
		}
		if json.Unmarshal([]byte(detail), &result) == nil && result.Exit != nil {
			mark = mint.Render("✓")
			if *result.Exit != 0 {
				mark = red.Render("×")
			}
			detail = fmt.Sprintf("退出码 %d   %s", *result.Exit, strings.TrimSpace(result.Stdout+" "+result.Stderr))
		}
	}
	if it.done && strings.HasPrefix(detail, "error:") {
		mark = red.Render("×")
	} else if it.done && isDiffTool {
		mark = mint.Render("✓")
		if sum := diffSummaryStyled(detail); sum != "" {
			diffBadge = sum
		}
	}

	head := mark + " " + cyan.Render(single(it.body))
	if it.args != "" {
		head += " " + muted.Render(single(it.args))
	}
	if it.done {
		if diffBadge != "" {
			head += "  " + diffBadge
		} else if preview := ansi.Truncate(single(detail), max(1, w/2), "…"); preview != "" {
			head += "  " + dim.Render(preview)
		}
	}
	lines := []string{head}
	gutter := dim.Render("│ ")
	if expanded {
		if it.detail != "" {
			innerW := max(1, w-2)
			if (isDiffTool || isUnifiedDiff(it.detail)) && !strings.HasPrefix(it.detail, "error:") {
				for _, l := range renderDiffLines(it.detail, innerW) {
					lines = append(lines, gutter+l)
				}
			} else {
				for _, l := range prose(it.detail, innerW, false) {
					lines = append(lines, gutter+l)
				}
			}
		}
	} else if !it.done && it.detail != "" {
		liveLines := prose(strings.TrimRight(it.detail, "\n"), max(1, w-2), false)
		const maxLiveLines = 4
		if len(liveLines) > maxLiveLines {
			liveLines = liveLines[len(liveLines)-maxLiveLines:]
		}
		for _, l := range liveLines {
			lines = append(lines, gutter+muted.Render(l))
		}
	}
	return lines
}

func prose(body string, w int, markdown bool) []string {
	var out []string
	var st mdState
	for _, line := range strings.Split(clean(body), "\n") {
		if markdown {
			out = append(out, renderMarkdownLine(line, w, &st)...)
			continue
		}
		for _, part := range wrap(line, w) {
			out = append(out, lipgloss.NewStyle().Render(part))
		}
	}
	return out
}

func renderCodeBoxRow(text string, w int) string {
	innerW := max(1, w-4)
	side := borderFocus.Render("│")
	return side + " " + padRight(cyan.Render(text), innerW) + " " + side
}

func renderMarkdownLine(rawLine string, w int, st *mdState) []string {
	line := clean(strings.TrimSuffix(rawLine, "\r"))
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(line, "\x60\x60\x60") {
		if !st.inCode {
			st.inCode = true
			st.codeLang = strings.TrimSpace(strings.TrimPrefix(line, "\x60\x60\x60"))
			if w >= 12 {
				title := ""
				if st.codeLang != "" {
					title = muted.Render(st.codeLang)
				}
				return []string{renderFramedBorderLine("╭", "╮", title, "", w, borderFocus)}
			}
			header := "─ " + st.codeLang
			var out []string
			for _, part := range wrap(header, w) {
				out = append(out, muted.Render(part))
			}
			return out
		}
		st.inCode = false
		st.codeLang = ""
		if w >= 12 {
			return []string{renderFramedBorderLine("╰", "╯", "", "", w, borderFocus)}
		}
		return []string{muted.Render(strings.Repeat("─", min(max(1, w), 12)))}
	}
	if st.inCode {
		if w >= 12 {
			var out []string
			for _, part := range wrap(line, max(1, w-4)) {
				out = append(out, renderCodeBoxRow(part, w))
			}
			return out
		}
		line = "│ " + line
		var out []string
		for _, part := range wrap(line, w) {
			out = append(out, cyan.Render(part))
		}
		return out
	}
	if strings.HasPrefix(line, "#") && strings.HasPrefix(strings.TrimLeft(line, "#"), " ") {
		text := strings.TrimLeft(line, "# ")
		var out []string
		for _, part := range wrap(text, w) {
			out = append(out, cyan.Bold(true).Render(part))
		}
		return out
	}
	if isMarkdownRule(trimmed) {
		return []string{muted.Render(strings.Repeat("─", min(max(1, w), 32)))}
	}
	if strings.HasPrefix(line, "> ") || line == ">" {
		rest := strings.TrimPrefix(strings.TrimPrefix(line, ">"), " ")
		formatted := formatInlineMarkdown(rest)
		var out []string
		for _, part := range wrap(formatted, max(1, w-2)) {
			out = append(out, muted.Render("▎ ")+muted.Render(part))
		}
		return out
	}
	if strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") {
		line = "• " + line[2:]
	}
	formatted := formatInlineMarkdown(line)
	return wrap(formatted, w)
}

func renderStreamingTail(tail string, w int, st mdState, allowEmpty bool) []string {
	tail = strings.TrimSuffix(tail, "\r")
	if tail == "" {
		if allowEmpty {
			return []string{""}
		}
		return nil
	}
	cleaned := clean(tail)
	if st.inCode {
		if w >= 12 {
			var out []string
			for _, part := range wrap(cleaned, max(1, w-4)) {
				out = append(out, renderCodeBoxRow(part, w))
			}
			return out
		}
		var out []string
		for _, part := range wrap("│ "+cleaned, w) {
			out = append(out, cyan.Render(part))
		}
		return out
	}
	return wrap(cleaned, w)
}

func isMarkdownRule(trimmed string) bool {
	if len(trimmed) < 3 {
		return false
	}
	ch := trimmed[0]
	if ch != '-' && ch != '*' && ch != '_' {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != ch {
			return false
		}
	}
	return true
}

func formatInlineMarkdown(s string) string {
	if !strings.ContainsAny(s, "`*") {
		return s
	}
	var out strings.Builder
	boldStyle := lipgloss.NewStyle().Bold(true)
	for i := 0; i < len(s); {
		if s[i] == '`' {
			if end := strings.IndexByte(s[i+1:], '`'); end > 0 {
				codeText := s[i+1 : i+1+end]
				out.WriteString(cyan.Render(codeText))
				i += end + 2
				continue
			}
		}
		if i+1 < len(s) && s[i] == '*' && s[i+1] == '*' {
			if end := strings.Index(s[i+2:], "**"); end > 0 {
				inner := s[i+2 : i+2+end]
				out.WriteString(boldStyle.Render(inner))
				i += end + 4
				continue
			}
		}
		out.WriteByte(s[i])
		i++
	}
	return out.String()
}

func isUnifiedDiff(s string) bool {
	var hasOld, hasNew bool
	for _, line := range strings.Split(s, "\n") {
		if strings.HasPrefix(line, "@@ ") {
			return true
		}
		if strings.HasPrefix(line, "--- ") {
			hasOld = true
		} else if strings.HasPrefix(line, "+++ ") {
			hasNew = true
		}
		if hasOld && hasNew {
			return true
		}
	}
	return false
}

func diffSummary(s string) string {
	added, removed := countDiffLines(s)
	if added == 0 && removed == 0 {
		return ""
	}
	return fmt.Sprintf("+%d -%d", added, removed)
}

func diffSummaryStyled(s string) string {
	added, removed := countDiffLines(s)
	if added == 0 && removed == 0 {
		return ""
	}
	return mint.Render(fmt.Sprintf("+%d", added)) + " " + red.Render(fmt.Sprintf("-%d", removed))
}

func countDiffLines(s string) (added, removed int) {
	for _, line := range strings.Split(s, "\n") {
		switch {
		case strings.HasPrefix(line, "+++ "), strings.HasPrefix(line, "--- "):
			continue
		case strings.HasPrefix(line, "+"):
			added++
		case strings.HasPrefix(line, "-"):
			removed++
		}
	}
	return added, removed
}

func renderDiffLines(s string, w int) []string {
	var out []string
	for _, line := range strings.Split(clean(s), "\n") {
		var style lipgloss.Style
		switch {
		case strings.HasPrefix(line, "+++ "), strings.HasPrefix(line, "--- "):
			style = gold.Bold(true)
		case strings.HasPrefix(line, "@@ "):
			style = cyan
		case strings.HasPrefix(line, "+"):
			style = mint
		case strings.HasPrefix(line, "-"):
			style = red
		case strings.HasPrefix(line, "version "):
			style = muted
		}
		for _, part := range wrap(line, w) {
			out = append(out, style.Render(part))
		}
	}
	return out
}

func wrapLines(s string, w int) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		out = append(out, wrap(l, w)...)
	}
	return out
}

// formatToolArgsSummary is a thin helper alias keeping output formatting consistent.
func formatToolArgsSummary(toolName, rawArgs string) string {
	return output.FormatToolArgs(toolName, rawArgs)
}
