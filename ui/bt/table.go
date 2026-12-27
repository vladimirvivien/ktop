package bt

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// TableColumn describes a column in a reusable Lip Gloss DataTable.
type TableColumn struct {
	Title      string
	Width      int
	FlexWeight int // >0 expands proportionally to claim spare horizontal space
	AlignRight bool
	Priority   int // lower priority stays visible on narrower terminals; 0 = always shown
}

// TableRow holds pre-styled cell strings matching a table's columns.
type TableRow struct {
	Cells []string
}

// TableOpts controls visual rendering of a DataTable inside a panel body.
type TableOpts struct {
	Width         int
	Height        int
	Selected      int
	Focused       bool
	SortCol       int // -1 for none
	SortAsc       bool
	CompactHeader bool // omits the horizontal divider line below headers for dense panels
	EmptyText     string
	FilterQuery   string
}

// RenderTable renders a responsive, scrollable, sortable data table sized strictly
// to Width x Height, automatically dropping lower-priority columns on narrow viewports.
func RenderTable(theme Theme, cols []TableColumn, rows []TableRow, opts TableOpts) string {
	w := max(opts.Width, 16)
	h := max(opts.Height, 2)

	visible := selectVisibleColumns(cols, w)
	widths := computeColumnWidths(visible, cols, w)

	headerStyle := theme.StyleFG(theme.Muted).Bold(true)
	sepStyle := theme.StyleFG(theme.Border)
	if theme.Monochrome {
		headerStyle = lipgloss.NewStyle().Bold(true)
		sepStyle = lipgloss.NewStyle().Faint(true)
	}

	// Build header line.
	var hdrParts []string
	for vi, colIdx := range visible {
		col := cols[colIdx]
		title := col.Title
		if colIdx == opts.SortCol {
			if opts.SortAsc {
				title += " ▲"
			} else {
				title += " ▼"
			}
		}
		cell := alignPlain(title, widths[vi], col.AlignRight)
		if colIdx == opts.SortCol && !theme.Monochrome {
			hdrParts = append(hdrParts, theme.StyleFG(theme.Accent).Bold(true).Render(cell))
		} else {
			hdrParts = append(hdrParts, headerStyle.Render(cell))
		}
	}
	headerLine := "  " + strings.Join(hdrParts, "  ")
	headerLine = FitLine(headerLine, w)
	dividerLine := sepStyle.Render(strings.Repeat("─", w))

	lines := make([]string, 0, h)
	lines = append(lines, headerLine)
	if h >= 3 && !opts.CompactHeader {
		lines = append(lines, dividerLine)
	}

	bodyH := max(0, h-len(lines))
	if bodyH == 0 {
		return strings.Join(lines, "\n")
	}

	if len(rows) == 0 {
		empty := opts.EmptyText
		if empty == "" {
			empty = "No matching resources"
		}
		lines = append(lines, FitLine(" "+theme.StyleFG(theme.Muted).Render(empty), w))
		for len(lines) < h {
			lines = append(lines, strings.Repeat(" ", w))
		}
		return strings.Join(lines, "\n")
	}

	sel := opts.Selected
	if sel < 0 {
		sel = 0
	}
	if sel >= len(rows) {
		sel = len(rows) - 1
	}

	// Viewport scroll window keeping selected row visible.
	start := 0
	if sel >= bodyH {
		start = sel - bodyH + 1
	}
	end := min(len(rows), start+bodyH)

	for r := start; r < end; r++ {
		isSelected := r == sel && opts.Focused
		var parts []string
		for vi, colIdx := range visible {
			raw := ""
			if colIdx < len(rows[r].Cells) {
				raw = rows[r].Cells[colIdx]
			}
			if isSelected {
				raw = ansi.Strip(raw)
			}
			parts = append(parts, alignStyled(raw, widths[vi], cols[colIdx].AlignRight))
		}

		prefix := "  "
		if isSelected {
			prefix = "▸ "
		}
		line := prefix + strings.Join(parts, "  ")
		line = FitLine(line, w)
		if isSelected {
			selStyle := lipgloss.NewStyle().Bold(true)
			if theme.Monochrome {
				selStyle = selStyle.Reverse(true)
			} else {
				selStyle = selStyle.Background(theme.SelectBg).Foreground(theme.SelectFg)
			}
			line = selStyle.Render(line)
		}
		lines = append(lines, line)
	}

	for len(lines) < h {
		lines = append(lines, strings.Repeat(" ", w))
	}

	return strings.Join(lines, "\n")
}

func selectVisibleColumns(cols []TableColumn, totalW int) []int {
	if len(cols) == 0 {
		return nil
	}
	maxPrio := 0
	for _, c := range cols {
		if c.Priority > maxPrio {
			maxPrio = c.Priority
		}
	}

	// Include columns up to the highest priority tier whose minimum widths fit.
	for tier := maxPrio; tier >= 0; tier-- {
		var indices []int
		minSum := 2 // leading selection gutter ("▸ " / "  ")
		for i, c := range cols {
			if c.Priority <= tier {
				if len(indices) > 0 {
					minSum += 2 // inter-column gap
				}
				minSum += max(2, c.Width)
				indices = append(indices, i)
			}
		}
		if minSum <= totalW || tier == 0 {
			return indices
		}
	}
	return []int{0}
}

func computeColumnWidths(visible []int, cols []TableColumn, totalW int) []int {
	widths := make([]int, len(visible))
	used := 2 // leading gutter ("▸ " / "  ")
	totalFlex := 0
	for vi, colIdx := range visible {
		if vi > 0 {
			used += 2
		}
		widths[vi] = max(2, cols[colIdx].Width)
		used += widths[vi]
		totalFlex += cols[colIdx].FlexWeight
	}

	spare := totalW - used - 1
	if spare > 0 && totalFlex > 0 {
		distributed := 0
		for vi, colIdx := range visible {
			fw := cols[colIdx].FlexWeight
			if fw > 0 {
				add := (spare * fw) / totalFlex
				widths[vi] += add
				distributed += add
			}
		}
		// Give remainder to the first flex column.
		rem := spare - distributed
		for vi, colIdx := range visible {
			if rem <= 0 {
				break
			}
			if cols[colIdx].FlexWeight > 0 {
				widths[vi] += rem
				break
			}
		}
	}
	return widths
}

func alignPlain(s string, width int, right bool) string {
	w := lipgloss.Width(s)
	if w > width {
		return ansi.Truncate(s, width, "…")
	}
	pad := width - w
	if right {
		return strings.Repeat(" ", pad) + s
	}
	return s + strings.Repeat(" ", pad)
}

func alignStyled(s string, width int, right bool) string {
	w := lipgloss.Width(s)
	if w > width {
		return ansi.Truncate(s, width, "…")
	}
	pad := width - w
	if right {
		return strings.Repeat(" ", pad) + s
	}
	return s + strings.Repeat(" ", pad)
}
