package bt

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// CompositeModal floats a rendered modal box centered over a softly dimmed copy
// of base using Lip Gloss v2's Canvas and Layer compositor.
func CompositeModal(theme Theme, base, modal string, width, height int) string {
	if width <= 0 || height <= 0 {
		return modal
	}

	dimmedBase := dimBackdrop(theme, base, width, height)
	mw := lipgloss.Width(modal)
	mh := lipgloss.Height(modal)
	x := max(0, (width-mw)/2)
	y := max(0, (height-mh)/2)

	comp := lipgloss.NewCompositor(
		lipgloss.NewLayer(dimmedBase).X(0).Y(0).Z(0),
		lipgloss.NewLayer(modal).X(x).Y(y).Z(1),
	)
	canvas := lipgloss.NewCanvas(width, height)
	return canvas.Compose(comp).Render()
}

func dimBackdrop(theme Theme, base string, width, height int) string {
	dimStyle := lipgloss.NewStyle().Faint(true)
	if !theme.Monochrome {
		dimStyle = dimStyle.Foreground(theme.Subtle)
	}

	lines := strings.Split(base, "\n")
	out := make([]string, height)
	for i := 0; i < height; i++ {
		plain := ""
		if i < len(lines) {
			plain = ansi.Strip(lines[i])
		}
		plain = FitLine(plain, width)
		out[i] = dimStyle.Render(plain)
	}
	return strings.Join(out, "\n")
}
