package bt

import (
	"image/color"
	"math"
	"strings"

	"charm.land/lipgloss/v2"
)

var fractionalBlocks = [8]rune{'▏', '▎', '▍', '▌', '▋', '▊', '▉', '█'}

// RenderMeter renders a fractional-block horizontal bar meter of exact visual width.
// When thermal is true, filled cells ramp through the theme's thermal palette across
// the bar's horizontal span; otherwise customColor (or theme.Accent) is used.
func RenderMeter(theme Theme, ratio float64, width int, thermal bool, customColor color.Color) string {
	if width <= 0 {
		return ""
	}
	r := math.Max(0, math.Min(1, ratio))
	filledExact := r * float64(width)
	fullCells := int(math.Floor(filledExact))
	frac := filledExact - float64(fullCells)
	partIdx := int(math.Round(frac * 8))
	if partIdx >= 8 {
		fullCells++
		partIdx = 0
	}
	if fullCells > width {
		fullCells = width
		partIdx = 0
	}

	trackStyle := theme.StyleFG(theme.Track)
	if theme.Monochrome {
		trackStyle = lipgloss.NewStyle().Faint(true)
	}

	var b strings.Builder
	b.Grow(width * 12)

	for i := 0; i < width; i++ {
		if i < fullCells {
			c := customColor
			if thermal {
				posRatio := float64(i+1) / float64(width)
				c = theme.ThermalColor(posRatio)
			} else if c == nil {
				c = theme.Accent
			}
			b.WriteString(theme.StyleFG(c).Render("█"))
		} else if i == fullCells && partIdx > 0 {
			c := customColor
			if thermal {
				posRatio := float64(i+1) / float64(width)
				c = theme.ThermalColor(posRatio)
			} else if c == nil {
				c = theme.Accent
			}
			b.WriteString(theme.StyleFG(c).Render(string(fractionalBlocks[partIdx-1])))
		} else {
			b.WriteString(trackStyle.Render("─"))
		}
	}
	return b.String()
}
