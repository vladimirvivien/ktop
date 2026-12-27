package bt

import (
	"image/color"
	"math"
	"strings"

	"charm.land/lipgloss/v2"
)

// Braille bit masks indexed by [col 0..1][row 0..3] from top to bottom.
var brailleBit = [2][4]rune{
	{0x01, 0x02, 0x04, 0x40},
	{0x08, 0x10, 0x20, 0x80},
}

// OverlaySeries represents an individual line trace rendered when overlay mode is active.
type OverlaySeries struct {
	Label  string
	Values []float64
	Color  color.Color
}

// AreaChartOpts configures a multi-row braille area/overlay chart.
type AreaChartOpts struct {
	Width         int
	Height        int
	MaxValue      float64 // 0 enables auto-scaling from series data
	ColorScaleMax float64 // optional true scale ceiling (e.g. 100) so auto-Y zoom preserves truthful thermal colors
	YTopLabel     string
	YMidLabel     string
	YBotLabel     string
	XStartLabel   string
	XEndLabel     string
	ShowGrid      bool    // renders a faint mid-height reference rule in empty cells
	RefLineValue  float64 // optional horizontal reference value (e.g. scheduled requests %)
	RefLineLabel  string  // optional inline right-aligned tag on the reference line (e.g. "req 38%")
	Overlays      []OverlaySeries
}

// RenderAreaChart renders a high-resolution 2x4 sub-cell braille area graph with
// vertical thermal coloring, Y-axis labels, and optional per-node overlay traces.
func RenderAreaChart(theme Theme, values []float64, opts AreaChartOpts) string {
	w := max(opts.Width, 10)
	h := max(opts.Height, 2)

	axisW := 6 // e.g. "100% ┤"
	showAxis := w >= 22 && h >= 3
	if !showAxis {
		axisW = 0
	}

	hasXAxis := h >= 4
	plotH := h
	if hasXAxis {
		plotH = h - 1
	}
	plotW := max(1, w-axisW)

	maxVal := opts.MaxValue
	if maxVal <= 0 {
		maxVal = maxSeriesValue(values, opts.Overlays)
		if maxVal <= 0 {
			maxVal = 100
		}
	}

	subCols := plotW * 2
	subRows := plotH * 4

	var lines []string
	axisStyle := theme.StyleFG(theme.Subtle)
	if theme.Monochrome {
		axisStyle = lipgloss.NewStyle().Faint(true)
	}

	if len(opts.Overlays) > 0 {
		// Multi-series line overlay mode (per-node curves).
		cellMasks := make([][]rune, plotH)
		cellColors := make([][]color.Color, plotH)
		for r := 0; r < plotH; r++ {
			cellMasks[r] = make([]rune, plotW)
			cellColors[r] = make([]color.Color, plotW)
		}

		for sIdx, ov := range opts.Overlays {
			resampled := resampleSeries(ov.Values, subCols)
			colColor := ov.Color
			if colColor == nil {
				colColor = theme.NodePalette[sIdx%len(theme.NodePalette)]
			}
			prevY := -1
			for sx := 0; sx < subCols; sx++ {
				v := math.Max(0, math.Min(maxVal, resampled[sx]))
				sy := subRows - 1 - int(math.Round((v/maxVal)*float64(subRows-1)))
				sy = clampInt(sy, 0, subRows-1)
				setBrailleDot(cellMasks, cellColors, sx, sy, colColor)
				if prevY >= 0 && prevY != sy {
					step := 1
					if prevY > sy {
						step = -1
					}
					for y := prevY + step; y != sy; y += step {
						setBrailleDot(cellMasks, cellColors, sx, y, colColor)
					}
				}
				prevY = sy
			}
		}

		for r := 0; r < plotH; r++ {
			var row strings.Builder
			if showAxis {
				row.WriteString(renderAxisPrefix(axisStyle, r, plotH, opts.YTopLabel, opts.YMidLabel, opts.YBotLabel))
			}
			for c := 0; c < plotW; c++ {
				mask := cellMasks[r][c]
				if mask == 0 {
					row.WriteByte(' ')
				} else {
					row.WriteString(theme.StyleFG(cellColors[r][c]).Render(string(0x2800 | mask)))
				}
			}
			lines = append(lines, row.String())
		}
	} else {
		// Filled thermal braille mountain chart (btop style).
		resampled := resampleSeries(values, subCols)
		grid := make([][]rune, plotH)
		for r := 0; r < plotH; r++ {
			grid[r] = make([]rune, plotW)
		}

		for sx := 0; sx < subCols; sx++ {
			v := math.Max(0, math.Min(maxVal, resampled[sx]))
			if v <= 0 {
				continue
			}
			fillDots := int(math.Round((v / maxVal) * float64(subRows)))
			if fillDots == 0 && v > 0 {
				fillDots = 1
			}
			topSY := clampInt(subRows-fillDots, 0, subRows-1)
			for sy := topSY; sy < subRows; sy++ {
				cr := sy / 4
				cc := sx / 2
				grid[cr][cc] |= brailleBit[sx%2][sy%4]
			}
		}

		gridStyle := theme.StyleFG(theme.Track)
		refStyle := theme.StyleFG(theme.Warn)
		if theme.Monochrome {
			gridStyle = lipgloss.NewStyle().Faint(true)
			refStyle = lipgloss.NewStyle().Faint(true)
		}

		refRow := -1
		if opts.RefLineValue > 0 && opts.RefLineValue <= maxVal && plotH >= 2 {
			refSY := subRows - 1 - int(math.Round((opts.RefLineValue/maxVal)*float64(subRows-1)))
			candidate := clampInt(refSY/4, 0, plotH-1)
			// Omit reference line when it lands directly on the bottom 0% x-axis row.
			if candidate < plotH-1 {
				refRow = candidate
			}
		}
		midRow := -1
		if opts.ShowGrid && plotH >= 4 {
			midRow = plotH / 2
		}

		refTag := ""
		refTagStart := plotW
		if refRow >= 0 && opts.RefLineLabel != "" {
			tag := " " + opts.RefLineLabel + " "
			if tw := len(tag); tw+4 < plotW {
				refTag = tag
				refTagStart = plotW - tw
			}
		}

		for r := 0; r < plotH; r++ {
			var row strings.Builder
			if showAxis {
				row.WriteString(renderAxisPrefix(axisStyle, r, plotH, opts.YTopLabel, opts.YMidLabel, opts.YBotLabel))
			}
			heightRatio := 1.0 - float64(r)/float64(max(1, plotH-1))
			if plotH == 1 {
				heightRatio = 0.5
			}
			colorRatio := heightRatio
			if opts.ColorScaleMax > 0 {
				colorRatio = (heightRatio * maxVal) / opts.ColorScaleMax
			}
			rowStyle := theme.StyleFG(theme.ThermalColor(colorRatio))
			for c := 0; c < plotW; c++ {
				if r == refRow && refTag != "" && c == refTagStart {
					allEmpty := true
					for j := refTagStart; j < plotW; j++ {
						if grid[r][j] != 0 {
							allEmpty = false
							break
						}
					}
					if allEmpty {
						row.WriteString(refStyle.Render(refTag))
						break
					}
				}
				if r == refRow && refTag != "" && c >= refTagStart && grid[r][c] == 0 {
					row.WriteString(refStyle.Render(string(refTag[c-refTagStart])))
				} else if grid[r][c] != 0 {
					row.WriteString(rowStyle.Render(string(0x2800 | grid[r][c])))
				} else if r == refRow {
					row.WriteString(refStyle.Render("┄"))
				} else if r == midRow && c%2 == 0 {
					row.WriteString(gridStyle.Render("·"))
				} else {
					row.WriteByte(' ')
				}
			}
			lines = append(lines, row.String())
		}
	}

	if hasXAxis {
		lines = append(lines, renderXAxisLine(theme, axisStyle, showAxis, axisW, plotW, opts.XStartLabel, opts.XEndLabel, opts.Overlays))
	}

	return strings.Join(lines, "\n")
}

// MirrorChartOpts configures a btop-style mirrored dual-series braille chart
// where topSeries grows upward and bottomSeries grows downward from a shared center axis.
type MirrorChartOpts struct {
	Width            int
	Height           int
	TopColor         color.Color
	BottomColor      color.Color
	TopLabel         string
	BottomLabel      string
	ShowCenterline   bool
	TopScaleLabel    string  // compact peak scale for top half (e.g. "2.3K/s")
	BottomScaleLabel string  // compact peak scale for bottom half (e.g. "28.3K/s")
	MinScale         float64 // optional minimum Y ceiling per half to prevent noise blowup
}

// RenderMirrorChart renders two complementary rates (e.g., Network RX/TX or Disk Read/Write)
// mirrored vertically across a subtle centerline with independent per-half scaling so
// asymmetric traffic (e.g. small RX vs large TX) remains clearly visible.
func RenderMirrorChart(theme Theme, topSeries, bottomSeries []float64, opts MirrorChartOpts) string {
	w := max(opts.Width, 10)
	h := max(opts.Height, 2)

	hasCenter := opts.ShowCenterline && h >= 3
	plotRows := h
	if hasCenter {
		plotRows = h - 1
	}
	// Give the top half (RX/RD) the extra row on odd plotRows so it is never shortchanged.
	topH := (plotRows + 1) / 2
	botH := plotRows - topH
	if topH == 0 {
		topH = 1
		botH = 0
	}

	labelW := 4 // "RX │" or "RD │"
	showLabels := w >= 18
	if !showLabels {
		labelW = 0
	}
	plotW := max(1, w-labelW)
	subCols := plotW * 2

	minFloor := opts.MinScale
	if minFloor <= 0 {
		minFloor = 1
	}
	topMax := math.Max(maxFloat(topSeries), minFloor)
	botMax := math.Max(maxFloat(bottomSeries), minFloor)

	topResampled := resampleSeries(topSeries, subCols)
	botResampled := resampleSeries(bottomSeries, subCols)

	topStyle := theme.StyleFG(opts.TopColor)
	botStyle := theme.StyleFG(opts.BottomColor)
	axisStyle := theme.StyleFG(theme.Subtle)
	centerStyle := theme.StyleFG(theme.Border)
	if theme.Monochrome {
		axisStyle = lipgloss.NewStyle().Faint(true)
		centerStyle = lipgloss.NewStyle().Faint(true)
	}

	var lines []string

	// Top half: grows upward from the bottom of topH using its own scale.
	topSubRows := topH * 4
	topGrid := make([][]rune, topH)
	for r := 0; r < topH; r++ {
		topGrid[r] = make([]rune, plotW)
	}
	for sx := 0; sx < subCols; sx++ {
		v := math.Max(0, topResampled[sx])
		if v <= 0 {
			continue
		}
		dots := int(math.Round((v / topMax) * float64(topSubRows)))
		if dots == 0 {
			dots = 1
		}
		startSY := clampInt(topSubRows-dots, 0, topSubRows-1)
		for sy := startSY; sy < topSubRows; sy++ {
			topGrid[sy/4][sx/2] |= brailleBit[sx%2][sy%4]
		}
	}
	for r := 0; r < topH; r++ {
		var row strings.Builder
		if showLabels {
			if r == 0 {
				row.WriteString(topStyle.Bold(true).Render(padLeft(opts.TopLabel, 2)) + axisStyle.Render(" ┤"))
			} else {
				row.WriteString(axisStyle.Render("   │"))
			}
		}
		var cells strings.Builder
		for c := 0; c < plotW; c++ {
			if topGrid[r][c] == 0 {
				cells.WriteByte(' ')
			} else {
				cells.WriteRune(0x2800 | topGrid[r][c])
			}
		}
		row.WriteString(topStyle.Render(cells.String()))
		lines = append(lines, row.String())
	}

	if hasCenter {
		var center strings.Builder
		if showLabels {
			center.WriteString(axisStyle.Render("   ┼"))
		}
		topTag := opts.TopLabel
		if topTag == "" {
			topTag = "TOP"
		}
		botTag := opts.BottomLabel
		if botTag == "" {
			botTag = "BOT"
		}
		var noteParts []string
		if opts.TopScaleLabel != "" {
			noteParts = append(noteParts, topStyle.Render(topTag)+" "+axisStyle.Render(opts.TopScaleLabel))
		}
		if opts.BottomScaleLabel != "" {
			noteParts = append(noteParts, botStyle.Render(botTag)+" "+axisStyle.Render(opts.BottomScaleLabel))
		}
		rightNote := ""
		if len(noteParts) > 0 {
			rightNote = " " + strings.Join(noteParts, axisStyle.Render(" · ")) + " "
		}
		rw := lipgloss.Width(rightNote)
		if rw > plotW-2 {
			rightNote = ""
			rw = 0
		}
		mid := max(0, plotW-rw)
		center.WriteString(centerStyle.Render(strings.Repeat("─", mid)))
		if rw > 0 {
			center.WriteString(rightNote)
		}
		lines = append(lines, center.String())
	}

	// Bottom half: grows downward from the top of botH using its own scale.
	if botH > 0 {
		botSubRows := botH * 4
		botGrid := make([][]rune, botH)
		for r := 0; r < botH; r++ {
			botGrid[r] = make([]rune, plotW)
		}
		for sx := 0; sx < subCols; sx++ {
			v := math.Max(0, botResampled[sx])
			if v <= 0 {
				continue
			}
			dots := int(math.Round((v / botMax) * float64(botSubRows)))
			if dots == 0 {
				dots = 1
			}
			endSY := clampInt(dots, 1, botSubRows)
			for sy := 0; sy < endSY; sy++ {
				botGrid[sy/4][sx/2] |= brailleBit[sx%2][sy%4]
			}
		}
		for r := 0; r < botH; r++ {
			var row strings.Builder
			if showLabels {
				if r == botH-1 {
					row.WriteString(botStyle.Bold(true).Render(padLeft(opts.BottomLabel, 2)) + axisStyle.Render(" ┤"))
				} else {
					row.WriteString(axisStyle.Render("   │"))
				}
			}
			var cells strings.Builder
			for c := 0; c < plotW; c++ {
				if botGrid[r][c] == 0 {
					cells.WriteByte(' ')
				} else {
					cells.WriteRune(0x2800 | botGrid[r][c])
				}
			}
			row.WriteString(botStyle.Render(cells.String()))
			lines = append(lines, row.String())
		}
	}

	return strings.Join(lines, "\n")
}

func renderAxisPrefix(style lipgloss.Style, row, plotH int, topLbl, midLbl, botLbl string) string {
	switch {
	case row == 0:
		return style.Render(padLeft(topLbl, 4) + " ┤")
	case row == plotH-1:
		return style.Render(padLeft(botLbl, 4) + " ┤")
	case plotH >= 4 && row == plotH/2:
		return style.Render(padLeft(midLbl, 4) + " ┤")
	default:
		return style.Render("     │")
	}
}

func renderXAxisLine(theme Theme, axisStyle lipgloss.Style, showAxis bool, axisW, plotW int, startLbl, endLbl string, overlays []OverlaySeries) string {
	var b strings.Builder
	if showAxis {
		b.WriteString(axisStyle.Render("     └"))
	}

	if len(overlays) > 0 {
		var legendParts []string
		for i, ov := range overlays {
			c := ov.Color
			if c == nil {
				c = theme.NodePalette[i%len(theme.NodePalette)]
			}
			legendParts = append(legendParts, theme.StyleFG(c).Render("● "+ov.Label))
		}
		legend := " " + strings.Join(legendParts, "  ")
		b.WriteString(FitLine(legend, plotW))
		return b.String()
	}

	if startLbl == "" && endLbl == "" {
		b.WriteString(axisStyle.Render(strings.Repeat("─", plotW)))
		return b.String()
	}

	leftSeg := ""
	if startLbl != "" {
		leftSeg = " " + startLbl + " "
	}
	rightSeg := ""
	if endLbl != "" {
		rightSeg = " " + endLbl
	}
	rem := plotW - len(leftSeg) - len(rightSeg)
	if rem < 1 {
		b.WriteString(axisStyle.Render(strings.Repeat("─", plotW)))
		return b.String()
	}
	b.WriteString(axisStyle.Render(leftSeg + strings.Repeat("─", rem) + rightSeg))
	return b.String()
}

func setBrailleDot(masks [][]rune, colors [][]color.Color, sx, sy int, c color.Color) {
	cr := sy / 4
	cc := sx / 2
	if cr < 0 || cr >= len(masks) || cc < 0 || cc >= len(masks[cr]) {
		return
	}
	masks[cr][cc] |= brailleBit[sx%2][sy%4]
	colors[cr][cc] = c
}

func resampleSeries(src []float64, targetLen int) []float64 {
	out := make([]float64, targetLen)
	if len(src) == 0 || targetLen <= 0 {
		return out
	}
	if len(src) == 1 {
		// Right-align single sample so live stream flows right-to-left.
		out[targetLen-1] = src[0]
		return out
	}
	if len(src) < targetLen {
		// Right-align partial buffer while warming up, interpolating smoothly across filled portion.
		offset := targetLen - len(src)
		copy(out[offset:], src)
		return out
	}
	// Linear interpolation across the full window.
	scale := float64(len(src)-1) / float64(targetLen-1)
	for i := 0; i < targetLen; i++ {
		pos := float64(i) * scale
		lo := int(math.Floor(pos))
		hi := min(lo+1, len(src)-1)
		frac := pos - float64(lo)
		out[i] = src[lo]*(1-frac) + src[hi]*frac
	}
	return out
}

func maxSeriesValue(values []float64, overlays []OverlaySeries) float64 {
	m := maxFloat(values)
	for _, ov := range overlays {
		if om := maxFloat(ov.Values); om > m {
			m = om
		}
	}
	return m
}

func maxFloat(vals []float64) float64 {
	var m float64
	for _, v := range vals {
		if v > m {
			m = v
		}
	}
	return m
}

func padLeft(s string, width int) string {
	if len(s) >= width {
		return s[:width]
	}
	return strings.Repeat(" ", width-len(s)) + s
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
