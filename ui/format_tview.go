package ui

import (
	"fmt"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/vladimirvivien/ktop/metrics"
)

// AddDetailRow adds a key-value row with default secondary text color to a detail table.
func AddDetailRow(table *tview.Table, row int, key, value string) {
	AddDetailRowColor(table, row, key, value, ActivePalette().DataSecondary)
}

// AddDetailRowColor adds a key-value row with custom value color to a detail table.
func AddDetailRowColor(table *tview.Table, row int, key, value string, color tcell.Color) {
	p := ActivePalette()
	keyColor := p.StatusMuted
	valColor := color
	if IsMonochrome() {
		keyColor = tcell.ColorDefault
		valColor = tcell.ColorDefault
	}
	paddedKey := fmt.Sprintf("%-10s", key)
	table.SetCell(row, 0, NewDataCell(paddedKey).SetTextColor(keyColor).SetSelectable(false))
	table.SetCell(row, 1, NewDataCell(value).SetTextColor(valColor).SetSelectable(false))
}

// FormatPSIInfo formats PSI pressure stall metrics for display in detail view info bars.
func FormatPSIInfo(psi metrics.PSIMetrics, kernelSupported bool) string {
	p := ActivePalette()
	mono := IsMonochrome()

	if !kernelSupported {
		if mono {
			return "PSI: [::b]⚠ N/A[::-]"
		}
		return fmt.Sprintf("[%s]PSI:[%s] ⚠ N/A[-]", TagFg(p.StatusMuted), TagFg(p.StatusWarning))
	}

	formatVal := func(pct float64) string {
		if mono {
			switch {
			case pct < 0.01:
				return "0%"
			case pct < 1.0:
				return fmt.Sprintf("%.2f%%", pct)
			case pct < 10.0:
				return fmt.Sprintf("%.1f%%", pct)
			case pct >= 25.0:
				return ErrorMarkup(fmt.Sprintf("%.0f%%", pct))
			default:
				return fmt.Sprintf("%.0f%%", pct)
			}
		}
		switch {
		case pct < 0.01:
			return fmt.Sprintf("[%s]0%%[-]", TagFg(p.StatusMuted))
		case pct < 1.0:
			return fmt.Sprintf("[%s]%.2f%%[-]", StallColor(pct), pct)
		case pct < 10.0:
			return fmt.Sprintf("[%s]%.1f%%[-]", StallColor(pct), pct)
		default:
			return fmt.Sprintf("[%s]%.0f%%[-]", StallColor(pct), pct)
		}
	}

	if mono {
		return fmt.Sprintf("PSI: CPU %s MEM %s IO %s",
			formatVal(psi.CPUStallPct),
			formatVal(psi.MemStallPct),
			formatVal(psi.IOStallPct),
		)
	}

	valTag := TagFg(p.DataSecondary)
	return fmt.Sprintf("[%s]PSI:[%s] CPU %s [%s]MEM %s [%s]IO %s",
		TagFg(p.StatusMuted),
		valTag, formatVal(psi.CPUStallPct),
		valTag, formatVal(psi.MemStallPct),
		valTag, formatVal(psi.IOStallPct),
	)
}

// StallColor returns the color tag for a given stall percentage.
func StallColor(pct float64) string {
	p := ActivePalette()
	switch {
	case pct < 2:
		return TagFg(p.GaugeLow)
	case pct < 10:
		return TagFg(p.GaugeMedium)
	case pct < 25:
		return TagFg(p.GaugeElevated)
	default:
		return TagFg(p.GaugeHigh)
	}
}

// FormatThrottleCell formats a CFS CPU throttling percentage for table cells.
func FormatThrottleCell(pct float64) string {
	p := ActivePalette()
	if IsMonochrome() {
		switch {
		case pct < 0.01:
			return "·"
		case pct < 1.0:
			return fmt.Sprintf("%.2f%%", pct)
		case pct < 10.0:
			return fmt.Sprintf("%.1f%%", pct)
		case pct >= 25.0:
			return ErrorMarkup(fmt.Sprintf("%.0f%%", pct))
		default:
			return fmt.Sprintf("%.0f%%", pct)
		}
	}

	switch {
	case pct < 0.01:
		return fmt.Sprintf("[%s]·[-]", TagFg(p.StatusMuted))
	case pct < 1.0:
		return fmt.Sprintf("[%s]%.2f%%[-]", StallColor(pct), pct)
	case pct < 10.0:
		return fmt.Sprintf("[%s]%.1f%%[-]", StallColor(pct), pct)
	default:
		return fmt.Sprintf("[%s]%.0f%%[-]", StallColor(pct), pct)
	}
}

// FormatHealthScore formats the 0-100 cluster health score percentage with
// threshold color coding.
func FormatHealthScore(score int) string {
	p := ActivePalette()
	if IsMonochrome() {
		if score < 50 {
			return ErrorMarkup(fmt.Sprintf("%d%%", score))
		}
		return fmt.Sprintf("%d%%", score)
	}
	c := p.GaugeHigh
	switch {
	case score >= 90:
		c = p.GaugeLow
	case score >= 70:
		c = p.GaugeMedium
	case score >= 50:
		c = p.GaugeElevated
	}
	return fmt.Sprintf("[%s]%d%%[-]", TagFg(c), score)
}

// FormatEfficiencyCell formats a workload resource efficiency percentage using
// capacity-sizing thresholds:
//
//	<25%   -> error (severely over-provisioned)
//	25-50% -> warning (over-provisioned)
//	50-90% -> ok (well-sized)
//	90-100%-> elevated/orange (at-limit risk)
//	>100%  -> error (throttled / OOM risk)
func FormatEfficiencyCell(effPct float64, hasEff bool) string {
	p := ActivePalette()
	if !hasEff {
		if IsMonochrome() {
			return "n/a"
		}
		return fmt.Sprintf("[%s]n/a[-]", TagFg(p.StatusMuted))
	}

	pctText := fmt.Sprintf("%.0f%%", effPct)
	if IsMonochrome() {
		if effPct < 25 || effPct > 100 {
			return ErrorMarkup(pctText)
		}
		if effPct < 50 || effPct >= 90 {
			return "[::b]" + pctText + "[::-]"
		}
		return pctText
	}

	var c tcell.Color
	switch {
	case effPct > 100:
		c = p.StatusError
	case effPct >= 90:
		c = p.GaugeElevated
	case effPct >= 50:
		c = p.StatusOK
	case effPct >= 25:
		c = p.StatusWarning
	default:
		c = p.StatusError
	}
	return fmt.Sprintf("[%s]%s[-]", TagFg(c), pctText)
}
