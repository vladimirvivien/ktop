package bt

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// TabBound records the horizontal [StartX, EndX) cell span of a rendered tab.
type TabBound struct {
	Index  int
	StartX int
	EndX   int
}

// TabBounds computes exact horizontal hit-test bounds matching RenderTabs.
func TabBounds(width int, tabs []TabItem) []TabBound {
	if width <= 0 {
		return nil
	}
	usedW := 7 // matches left margin + "ktop" brand width in RenderTabs
	bounds := make([]TabBound, 0, len(tabs))
	for i, tab := range tabs {
		text := fmt.Sprintf(" %s %s ", tab.Key, tab.Label)
		tabW := lipgloss.Width(text) + 2
		if usedW+tabW > width {
			break
		}
		bounds = append(bounds, TabBound{
			Index:  i,
			StartX: usedW,
			EndX:   usedW + tabW,
		})
		usedW += tabW
	}
	return bounds
}

// RenderTabs renders a classic 3-row Charmbracelet / Lip Gloss bordered tab strip
// where the active tab opens seamlessly into the horizontal rule beneath it, with
// optional right-aligned cluster metadata sitting above the rule.
func RenderTabs(theme Theme, width int, tabs []TabItem, activeIdx int, rightMeta string) string {
	if width <= 0 {
		return ""
	}

	activeBorder := theme.StyleFG(theme.BorderFocus)
	activeLabel := theme.StyleFG(theme.TitleFocus).Bold(true)
	inactiveBorder := theme.StyleFG(theme.Border)
	inactiveLabel := theme.StyleFG(theme.Muted)

	if theme.Monochrome {
		activeBorder = lipgloss.NewStyle().Bold(true)
		activeLabel = lipgloss.NewStyle().Bold(true).Underline(true)
		inactiveBorder = lipgloss.NewStyle().Faint(true)
		inactiveLabel = lipgloss.NewStyle().Faint(true)
	}

	var topRow, midRow, botRow strings.Builder

	brand := theme.StyleFG(theme.Accent).Bold(true).Render("ktop")
	if theme.Monochrome {
		brand = lipgloss.NewStyle().Bold(true).Render("ktop")
	}
	// Left margin + brand badge aligned on the middle row.
	topRow.WriteString("       ")
	midRow.WriteString(" " + brand + "  ")
	botRow.WriteString(inactiveBorder.Render("───────"))

	usedW := 7

	for i, tab := range tabs {
		text := fmt.Sprintf(" %s %s ", tab.Key, tab.Label)
		innerW := lipgloss.Width(text)
		tabW := innerW + 2
		if usedW+tabW > width {
			break
		}
		usedW += tabW

		if i == activeIdx {
			topRow.WriteString(activeBorder.Render("╭" + strings.Repeat("─", innerW) + "╮"))
			midRow.WriteString(activeBorder.Render("│") + activeLabel.Render(text) + activeBorder.Render("│"))
			botRow.WriteString(activeBorder.Render("┘") + strings.Repeat(" ", innerW) + activeBorder.Render("└"))
		} else {
			topRow.WriteString(inactiveBorder.Render("╭" + strings.Repeat("─", innerW) + "╮"))
			midRow.WriteString(inactiveBorder.Render("│") + inactiveLabel.Render(text) + inactiveBorder.Render("│"))
			botRow.WriteString(inactiveBorder.Render("┴" + strings.Repeat("─", innerW) + "┴"))
		}
	}

	remW := max(0, width-usedW)

	// Top row pads to full width.
	topLine := topRow.String() + strings.Repeat(" ", remW)

	// Middle row right-aligns cluster metadata in the space beside the tabs.
	midLine := midRow.String()
	if remW > 0 {
		meta := ""
		if rightMeta != "" {
			meta = rightMeta + " "
		}
		mw := lipgloss.Width(meta)
		if mw > remW-1 {
			if remW > 10 {
				meta = ansi.Truncate(meta, remW-1, "…")
				mw = lipgloss.Width(meta)
			} else {
				meta = ""
				mw = 0
			}
		}
		gap := max(0, remW-mw)
		midLine += strings.Repeat(" ", gap) + meta
	}

	// Bottom rule runs cleanly to the right edge.
	botLine := botRow.String() + inactiveBorder.Render(strings.Repeat("─", remW))

	return topLine + "\n" + midLine + "\n" + botLine
}
