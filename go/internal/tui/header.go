package tui

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

const (
	headerMinLeftW  = 28
	headerMinRightW = 16
	headerMaxRightW = 28
	headerColGap    = 3
)

var brandLogoRows = []string{
	" ███████    ",
	"███   ███   ",
	"█████████   ",
	"███         ",
	" ███████  ██",
}

func renderBrandLogo(modeGold bool) []string {
	dotStyle := mint
	if modeGold {
		dotStyle = gold
	}
	out := make([]string, len(brandLogoRows))
	for i, row := range brandLogoRows {
		if i == len(brandLogoRows)-1 {
			const ePart = " ███████  "
			const dotPart = "██"
			out[i] = accent.Render(ePart) + dotStyle.Render(dotPart)
			continue
		}
		out[i] = accent.Render(row)
	}
	return out
}

func headerColumnWidths(innerW int) (leftW, rightW int, useTwoCol bool) {
	if innerW < headerMinLeftW+headerColGap+headerMinRightW {
		return innerW, 0, false
	}
	rightW = min(headerMaxRightW, max(headerMinRightW, (innerW*28+50)/100))
	leftW = innerW - headerColGap - rightW
	if leftW < headerMinLeftW {
		leftW = headerMinLeftW
		rightW = innerW - headerColGap - leftW
	}
	if rightW < headerMinRightW || leftW < headerMinLeftW {
		return innerW, 0, false
	}
	return leftW, rightW, true
}

func (m *model) headerCommands() []string {
	cmds := []string{"/ui", "/model", "/sessions", "/plan", "/help"}
	return cmds
}

func (m *model) headerVersionLabel() string {
	v := strings.TrimSpace(m.version)
	if v == "" {
		v = "dev"
	}
	if !strings.HasPrefix(v, "v") && v != "dev" {
		v = "v" + v
	}
	return v
}

func (m *model) renderHeaderBox(w, h int, inlineMode bool) []string {
	border := accent
	modeTag := mint.Render("● build")
	if m.planMode {
		border = borderPlan
		modeTag = gold.Bold(true).Render("● [Plan 只读]")
	} else if inlineMode {
		modeTag = cyan.Render("● inline")
	}

	ver := m.headerVersionLabel()
	if w < 32 || (!inlineMode && h < 12) {
		return []string{
			ansi.Truncate(brandMark()+" "+strong.Render("e-agent")+" "+dim.Render(ver)+"  "+modeTag, max(1, w), "…"),
			ansi.Truncate(accent.Render(single(m.name)), max(1, w), "…"),
		}
	}

	innerW := w - 4
	leftW, rightW, useTwoCol := headerColumnWidths(innerW)

	metaParts := []string{single(m.name)}
	if m.planMode {
		metaParts = append(metaParts, "[Plan 只读]")
	} else if inlineMode {
		metaParts = append(metaParts, "inline")
	} else {
		metaParts = append(metaParts, "build")
	}
	if r := strings.TrimSpace(m.reasoningMode); r != "" && r != "disabled" && r != "off" {
		metaParts = append(metaParts, r)
	}
	metaLine := muted.Render(strings.Join(metaParts, " · "))
	cwdLine := dim.Render(truncatePath(formatCwd(m.root, CwdFormatRelative), max(1, leftW)))

	logo := renderBrandLogo(m.planMode)
	leftLines := make([]string, 0, 9)
	for _, r := range logo {
		leftLines = append(leftLines, centerText(r, leftW))
	}
	leftLines = append(leftLines,
		centerText("", leftW),
		centerText(strong.Render("Let's build something great"), leftW),
		centerText(metaLine, leftW),
		centerText(cwdLine, leftW),
	)

	cmds := m.headerCommands()
	divLen := max(8, min(rightW, 22))
	rightLines := []string{
		accent.Bold(true).Render("Welcome"),
		muted.Render("Ask e-agent anything"),
		border.Render(strings.Repeat("─", divLen)),
		accent.Bold(true).Render("Commands"),
		muted.Render(cmds[0]),
		muted.Render(cmds[1]),
		muted.Render(cmds[2]),
		muted.Render(cmds[3]),
		muted.Render(cmds[4]),
	}

	body := make([]string, 0, len(leftLines))
	for i := range leftLines {
		if useTwoCol {
			l := padRight(leftLines[i], leftW)
			r := padRight(rightLines[i], rightW)
			body = append(body, l+" "+border.Render("│")+" "+r)
		} else {
			body = append(body, padRight(leftLines[i], innerW))
		}
	}

	title := brandMark() + " " + strong.Render("e-agent") + " " + dim.Render(ver)
	return renderBox(title, "", body, w, border)
}
