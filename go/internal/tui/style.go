package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

var (
	primary     = lipgloss.NewStyle()
	strong      = lipgloss.NewStyle().Bold(true)
	muted       = ink("#A6ADC8")
	dim         = ink("#6C7086")
	accent      = ink("#CBA6F7")
	violet      = ink("#CBA6F7")
	peach       = ink("#FAB387")
	cyan        = ink("#89B4FA")
	mint        = ink("#A6E3A1")
	red         = ink("#F38BA8")
	gold        = ink("#F9E2AF")
	borderIdle  = ink("#45475A")
	borderFocus = ink("#585B70")
	borderPlan  = ink("#F9E2AF")
	borderWarn  = ink("#F9E2AF")
	pillDark    = lipgloss.NewStyle().Foreground(lipgloss.Color("#1E1E2E")).Bold(true)
	selBg       = lipgloss.NewStyle().Background(lipgloss.Color("#313244"))
)

const (
	composerBgR, composerBgG, composerBgB = 41, 42, 60 // #292A3C
	userBgR, userBgG, userBgB             = 36, 37, 55 // #242537
	selBgHex                              = "#313244"
)

func ink(hex string) lipgloss.Style { return lipgloss.NewStyle().Foreground(lipgloss.Color(hex)) }

func brandMark() string {
	return accent.Bold(true).Render(">_")
}

func padRight(s string, w int) string {
	if w <= 0 {
		return ""
	}
	sw := ansi.StringWidth(s)
	if sw > w {
		return ansi.Truncate(s, w, "…")
	}
	if sw < w {
		return s + strings.Repeat(" ", w-sw)
	}
	return s
}

// paintSurfaceLine paints an unbroken truecolor background across exact width w,
// re-applying the background after any inner ANSI resets (e.g. textarea cursor/placeholder).
func paintSurfaceLine(s string, w int, r, g, b int) string {
	if w <= 0 {
		return ""
	}
	padded := padRight(s, w)
	bg := fmt.Sprintf("\x1b[48;2;%d;%d;%dm", r, g, b)
	reapply := fmt.Sprintf("\x1b[0;48;2;%d;%d;%dm", r, g, b)
	painted := strings.ReplaceAll(padded, "\x1b[0m", reapply)
	painted = strings.ReplaceAll(painted, "\x1b[m", reapply)
	return bg + painted + "\x1b[0m"
}

func renderBox(title, rightBadge string, body []string, w int, border lipgloss.Style) []string {
	return renderBoxWithFooter(title, rightBadge, "", body, w, border)
}

func renderBoxWithFooter(title, rightBadge, bottomRight string, body []string, w int, border lipgloss.Style) []string {
	if w < 8 {
		out := make([]string, len(body))
		for i, l := range body {
			out[i] = ansi.Truncate(l, max(1, w), "…")
		}
		return out
	}
	innerW := w - 4

	top := renderBorderLine("╭", "╮", title, rightBadge, w, border)
	lines := make([]string, 0, len(body)+2)
	lines = append(lines, top)
	side := border.Render("│")
	for _, l := range body {
		lines = append(lines, side+" "+padRight(l, innerW)+" "+side)
	}
	bottom := renderBorderLine("╰", "╯", "", bottomRight, w, border)
	lines = append(lines, bottom)
	return lines
}

func renderBorderLine(leftCorner, rightCorner, leftText, rightText string, w int, border lipgloss.Style) string {
	avail := max(0, w-2)
	if leftText == "" && rightText == "" {
		return border.Render(leftCorner + strings.Repeat("─", avail) + rightCorner)
	}

	leftSeg := ""
	leftW := 0
	if leftText != "" {
		maxLeft := avail
		if rightText != "" {
			rw := ansi.StringWidth(rightText) + 3
			maxLeft = max(0, avail-rw-1)
		}
		if maxLeft >= 4 {
			lt := ansi.Truncate(leftText, maxLeft-3, "…")
			leftSeg = border.Render("─") + " " + lt + " "
			leftW = 3 + ansi.StringWidth(lt)
		}
	}

	rightSeg := ""
	rightW := 0
	if rightText != "" {
		maxRight := avail - leftW
		if leftW > 0 {
			maxRight--
		}
		if maxRight >= 4 {
			rt := ansi.Truncate(rightText, maxRight-3, "…")
			rightSeg = " " + rt + " " + border.Render("─")
			rightW = 3 + ansi.StringWidth(rt)
		}
	}

	fill := max(0, avail-leftW-rightW)
	return border.Render(leftCorner) + leftSeg + border.Render(strings.Repeat("─", fill)) + rightSeg + border.Render(rightCorner)
}

func stressStyle(pct float64) lipgloss.Style {
	switch {
	case pct >= 90:
		return red
	case pct >= 70:
		return gold
	default:
		return accent
	}
}

func cacheHitStyle(pct float64) lipgloss.Style {
	switch {
	case pct < 30:
		return red
	case pct < 70:
		return gold
	default:
		return mint
	}
}

func effortStyle(level string) lipgloss.Style {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "low":
		return cyan
	case "medium":
		return gold
	case "high", "xhigh", "max", "ultra", "persistent":
		return peach
	case "enabled", "on":
		return accent
	default:
		return muted
	}
}

func centerText(s string, w int) string {
	if w <= 0 {
		return ""
	}
	sw := ansi.StringWidth(s)
	if sw >= w {
		return ansi.Truncate(s, w, "…")
	}
	left := (w - sw) / 2
	right := w - sw - left
	return strings.Repeat(" ", left) + s + strings.Repeat(" ", right)
}

func renderFramedBorderLine(leftCorner, rightCorner, leftText, rightText string, w int, border lipgloss.Style) string {
	if w < 2 {
		return border.Render(ansi.Truncate(leftCorner+rightCorner, max(0, w), ""))
	}
	return renderBorderLine(leftCorner, rightCorner, leftText, rightText, w, border)
}

func renderAlignedChoices(opts []choice, selected, innerW, maxRows int) []string {
	if len(opts) == 0 || maxRows <= 0 {
		return nil
	}
	cmdW := 0
	for _, c := range opts {
		if cw := ansi.StringWidth(single(c.cmd)); cw > cmdW {
			cmdW = cw
		}
	}
	if cmdW < 10 {
		cmdW = 10
	}
	if cmdW > 22 {
		cmdW = 22
	}
	sel := min(max(0, selected), len(opts)-1)
	start := max(0, sel-maxRows+1)
	end := min(len(opts), start+maxRows)
	rows := make([]string, 0, end-start)
	bg := lipgloss.Color(selBgHex)
	for i := start; i < end; i++ {
		c := opts[i]
		cmdText := ansi.Truncate(single(c.cmd), cmdW, "…")
		hintText := single(c.hint)
		isSel := i == sel
		prefix := "  "
		cmdStyle := primary
		hintStyle := dim
		if isSel {
			prefix = lipgloss.NewStyle().Foreground(lipgloss.Color("#CBA6F7")).Background(bg).Bold(true).Render("› ")
			cmdStyle = lipgloss.NewStyle().Background(bg).Bold(true)
			hintStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#BAC2DE")).Background(bg)
		}
		var line string
		usedW := 2
		if hintText == "" {
			t := ansi.Truncate(cmdText, max(1, innerW-2), "…")
			line = prefix + cmdStyle.Render(t)
			usedW += ansi.StringWidth(t)
		} else {
			col := ansi.Truncate(cmdText, cmdW, "…")
			colPad := max(0, cmdW-ansi.StringWidth(col))
			rem := max(0, innerW-2-cmdW-2)
			if rem > 0 {
				ht := ansi.Truncate(hintText, rem, "…")
				spacer := strings.Repeat(" ", colPad+2)
				if isSel {
					spacer = selBg.Render(spacer)
				}
				line = prefix + cmdStyle.Render(col) + spacer + hintStyle.Render(ht)
				usedW += ansi.StringWidth(col) + colPad + 2 + ansi.StringWidth(ht)
			} else {
				t := ansi.Truncate(cmdText, max(1, innerW-2), "…")
				line = prefix + cmdStyle.Render(t)
				usedW += ansi.StringWidth(t)
			}
		}
		if isSel && usedW < innerW {
			line += selBg.Render(strings.Repeat(" ", innerW-usedW))
		}
		rows = append(rows, line)
	}
	return rows
}
