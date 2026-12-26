package bt

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// PanelOpts controls the geometry and border-embedded labels of a rounded panel.
type PanelOpts struct {
	Title       string
	RightTitle  string
	FooterLeft  string
	FooterRight string
	Width       int
	Height      int
	Focused     bool
}

// KeyHint represents a single shortcut rendered in the bottom 1-row keybar.
type KeyHint struct {
	Key   string
	Label string
}

// TabItem describes a top-level tab rendered in the 1-row top chrome bar.
type TabItem struct {
	Key        string
	Label      string
	ShortLabel string // optional compact label used when terminal width < 112 cols
}

// TabBound records the horizontal [StartX, EndX) cell span of a rendered tab.
type TabBound struct {
	Index  int
	StartX int
	EndX   int
}

// RenderPanel renders a rounded hairline panel with titles and metadata embedded
// directly into the top and bottom borders, strictly clamped to Width x Height.
func RenderPanel(theme Theme, opts PanelOpts, body string) string {
	w := max(opts.Width, 6)
	h := max(opts.Height, 3)
	innerW := w - 2
	innerH := h - 2

	borderColor := theme.Border
	titleStyle := theme.StyleFG(theme.Title).Bold(true)
	if opts.Focused {
		borderColor = theme.BorderFocus
		titleStyle = theme.StyleFG(theme.TitleFocus).Bold(true)
	}
	borderStyle := theme.StyleFG(borderColor)
	if theme.Monochrome {
		if opts.Focused {
			borderStyle = lipgloss.NewStyle().Bold(true)
			titleStyle = lipgloss.NewStyle().Bold(true).Underline(true)
		} else {
			borderStyle = lipgloss.NewStyle().Faint(true)
			titleStyle = lipgloss.NewStyle().Bold(true)
		}
	}
	metaStyle := theme.StyleFG(theme.Muted)
	if theme.Monochrome {
		metaStyle = lipgloss.NewStyle().Faint(true)
	}

	topLine := buildBorderLine(
		borderStyle,
		"╭", "─", "╮",
		innerW,
		formatBorderSegment(opts.Title, titleStyle),
		formatBorderSegment(opts.RightTitle, metaStyle),
	)
	bottomLine := buildBorderLine(
		borderStyle,
		"╰", "─", "╯",
		innerW,
		formatBorderSegment(opts.FooterLeft, metaStyle),
		formatBorderSegment(opts.FooterRight, metaStyle),
	)

	rawLines := strings.Split(body, "\n")
	if body == "" {
		rawLines = nil
	}

	side := borderStyle.Render("│")
	var out strings.Builder
	out.Grow(w * h * 2)
	out.WriteString(topLine)
	out.WriteByte('\n')

	for i := 0; i < innerH; i++ {
		line := ""
		if i < len(rawLines) {
			line = rawLines[i]
		}
		line = FitLine(line, innerW)
		out.WriteString(side)
		out.WriteString(line)
		out.WriteString(side)
		out.WriteByte('\n')
	}

	out.WriteString(bottomLine)
	return out.String()
}

func formatBorderSegment(raw string, style lipgloss.Style) string {
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "\x1b[") {
		return " " + raw + " "
	}
	return style.Render(" " + raw + " ")
}

func buildBorderLine(borderStyle lipgloss.Style, leftCorner, fill, rightCorner string, innerW int, leftSeg, rightSeg string) string {
	if innerW <= 0 {
		return borderStyle.Render(leftCorner + rightCorner)
	}

	lw := lipgloss.Width(leftSeg)
	rw := lipgloss.Width(rightSeg)

	// Ensure left and right segments never overflow the available inner width.
	if lw+rw > innerW-2 {
		if rw > 0 && innerW-lw-3 >= 6 {
			rightSeg = ansi.Truncate(rightSeg, innerW-lw-3, "…")
			rw = lipgloss.Width(rightSeg)
		} else {
			rightSeg = ""
			rw = 0
		}
		if lw > innerW-2 {
			leftSeg = ansi.Truncate(leftSeg, max(1, innerW-2), "…")
			lw = lipgloss.Width(leftSeg)
		}
	}

	lead := 0
	if lw > 0 {
		lead = 1
	}
	trail := 0
	if rw > 0 {
		trail = 1
	}
	mid := innerW - lead - lw - rw - trail
	if mid < 0 {
		mid = 0
	}

	var b strings.Builder
	b.WriteString(borderStyle.Render(leftCorner))
	if lead > 0 {
		b.WriteString(borderStyle.Render(strings.Repeat(fill, lead)))
	}
	b.WriteString(leftSeg)
	if mid > 0 {
		b.WriteString(borderStyle.Render(strings.Repeat(fill, mid)))
	}
	b.WriteString(rightSeg)
	if trail > 0 {
		b.WriteString(borderStyle.Render(strings.Repeat(fill, trail)))
	}
	b.WriteString(borderStyle.Render(rightCorner))
	return b.String()
}

func resolveTabLabel(tab TabItem, compact bool) string {
	label := tab.Label
	if compact && tab.ShortLabel != "" {
		label = tab.ShortLabel
	}
	return fmt.Sprintf(" %s %s ", tab.Key, label)
}

// TopBarBounds computes exact horizontal hit-test bounds matching RenderTopBar.
func TopBarBounds(width int, tabs []TabItem) []TabBound {
	if width <= 0 || len(tabs) == 0 {
		return nil
	}
	compact := width < 112
	x := 6 // " ktop "
	bounds := make([]TabBound, 0, len(tabs))
	for i, tab := range tabs {
		x++ // joining space before each tab pill
		w := lipgloss.Width(resolveTabLabel(tab, compact))
		if x+w > width {
			break
		}
		bounds = append(bounds, TabBound{
			Index:  i,
			StartX: x,
			EndX:   x + w,
		})
		x += w
	}
	return bounds
}

// RenderTopBar renders the 1-row borderless top chrome with tab pills and cluster metadata.
func RenderTopBar(theme Theme, width int, tabs []TabItem, activeIdx int, rightMeta string) string {
	if width <= 0 {
		return ""
	}

	compact := width < 112
	var leftParts []string
	brand := theme.StyleFG(theme.Accent).Bold(true).Render("ktop")
	if theme.Monochrome {
		brand = lipgloss.NewStyle().Bold(true).Render("ktop")
	}
	leftParts = append(leftParts, " "+brand+" ")

	usedW := 6 // " ktop "
	for i, tab := range tabs {
		label := resolveTabLabel(tab, compact)
		tw := lipgloss.Width(label)
		if usedW+1+tw > width {
			break
		}
		usedW += 1 + tw
		if i == activeIdx {
			style := lipgloss.NewStyle().Bold(true)
			if theme.Monochrome {
				style = style.Reverse(true)
			} else {
				style = style.Background(theme.PillActiveBg).Foreground(theme.PillActiveFg)
			}
			leftParts = append(leftParts, style.Render(label))
		} else {
			style := theme.StyleFG(theme.Subtle)
			if theme.Monochrome {
				style = lipgloss.NewStyle().Faint(true)
			}
			leftParts = append(leftParts, style.Render(label))
		}
	}
	leftStr := strings.Join(leftParts, " ")

	rightStr := rightMeta
	if rightStr != "" {
		rightStr = rightStr + " "
	}

	lw := lipgloss.Width(leftStr)
	rw := lipgloss.Width(rightStr)
	if lw+rw+1 > width {
		availRight := width - lw - 1
		if availRight > 8 {
			rightStr = ansi.Truncate(rightStr, availRight, "…")
			rw = lipgloss.Width(rightStr)
		} else {
			rightStr = ""
			rw = 0
		}
	}

	gap := width - lw - rw
	if gap < 0 {
		return FitLine(leftStr, width)
	}
	return leftStr + strings.Repeat(" ", gap) + rightStr
}

// RenderKeyBar renders the 1-row borderless bottom shortcut bar.
func RenderKeyBar(theme Theme, width int, hints []KeyHint, rightNote string) string {
	if width <= 0 {
		return ""
	}

	keyStyle := lipgloss.NewStyle().Bold(true)
	labelStyle := theme.StyleFG(theme.Muted)
	if theme.Monochrome {
		keyStyle = keyStyle.Reverse(true)
		labelStyle = lipgloss.NewStyle().Faint(true)
	} else {
		keyStyle = keyStyle.Background(theme.KeyCapBg).Foreground(theme.KeyCapFg)
	}

	var parts []string
	for _, h := range hints {
		parts = append(parts, keyStyle.Render(h.Key)+" "+labelStyle.Render(h.Label))
	}
	left := " " + strings.Join(parts, "  ")
	right := ""
	if rightNote != "" {
		right = labelStyle.Render(rightNote) + " "
	}

	lw := lipgloss.Width(left)
	rw := lipgloss.Width(right)
	if lw+rw+1 > width {
		right = ""
		rw = 0
	}
	gap := width - lw - rw
	if gap < 0 {
		return FitLine(left, width)
	}
	return left + strings.Repeat(" ", gap) + right
}

// FitLine truncates or right-pads an ANSI-styled line to exact visual cell width.
func FitLine(line string, width int) string {
	if width <= 0 {
		return ""
	}
	w := lipgloss.Width(line)
	if w > width {
		return ansi.Truncate(line, width, "…")
	}
	if w < width {
		return line + strings.Repeat(" ", width-w)
	}
	return line
}
