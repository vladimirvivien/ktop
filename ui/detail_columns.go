package ui

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// DetailColumn describes one independently scrollable column inside a multi-column detail panel.
type DetailColumn struct {
	Title     string
	Primitive tview.Primitive // *tview.Table or *tview.TextView
}

// DetailColumns coordinates sub-column selection, vertical scrolling, title status,
// expand toggling, and inspect actions uniformly across detail panels.
type DetailColumns struct {
	panel     *tview.Flex
	baseTitle string
	columns   []DetailColumn
	activeCol int
	focused   bool
	expanded  bool
	onInspect func()
	onExpand  func()
	onChange  func()
}

// NewDetailColumns constructs a DetailColumns controller bound to panel and columns.
func NewDetailColumns(panel *tview.Flex, baseTitle string, cols []DetailColumn, onInspect, onExpand, onChange func()) *DetailColumns {
	dc := &DetailColumns{
		panel:     panel,
		baseTitle: strings.TrimSpace(baseTitle),
		columns:   cols,
		onInspect: onInspect,
		onExpand:  onExpand,
		onChange:  onChange,
	}
	if panel != nil {
		panel.SetTitleAlign(tview.AlignLeft)
	}
	dc.UpdateTitle()
	return dc
}

// SetBaseTitle updates the base panel title (used by Workload Detail per workload kind).
func (dc *DetailColumns) SetBaseTitle(title string) {
	if dc == nil {
		return
	}
	trimmed := strings.TrimSpace(title)
	if dc.baseTitle == trimmed {
		return
	}
	dc.baseTitle = trimmed
	dc.UpdateTitle()
}

// SetFocused updates the focus state, border highlight, and panel title.
func (dc *DetailColumns) SetFocused(focused bool) {
	if dc == nil {
		return
	}
	dc.focused = focused
	SetFlexFocused(dc.panel, focused)
	dc.UpdateTitle()
}

// SetExpanded updates the expanded indicator state and panel title.
func (dc *DetailColumns) SetExpanded(expanded bool) {
	if dc == nil {
		return
	}
	dc.expanded = expanded
	dc.UpdateTitle()
}

// IsExpanded reports whether this detail panel is expanded.
func (dc *DetailColumns) IsExpanded() bool {
	if dc == nil {
		return false
	}
	return dc.expanded
}

// ActiveColumn returns the 0-based index of the active column.
func (dc *DetailColumns) ActiveColumn() int {
	if dc == nil {
		return 0
	}
	return dc.activeCol
}

// Reset resets column selection and scroll offsets across all columns.
func (dc *DetailColumns) Reset() {
	if dc == nil {
		return
	}
	dc.activeCol = 0
	for _, col := range dc.columns {
		switch p := col.Primitive.(type) {
		case *tview.Table:
			p.SetOffset(0, 0)
		case *tview.TextView:
			p.ScrollTo(0, 0)
		}
	}
	dc.UpdateTitle()
}

// UpdateTitle refreshes the Flex panel title to reflect active column and expanded state.
func (dc *DetailColumns) UpdateTitle() {
	if dc == nil || dc.panel == nil {
		return
	}
	if !dc.focused && !dc.expanded {
		dc.panel.SetTitle(fmt.Sprintf(" %s ", dc.baseTitle))
		return
	}
	var activeTitle string
	if dc.activeCol >= 0 && dc.activeCol < len(dc.columns) {
		activeTitle = dc.columns[dc.activeCol].Title
	}
	var suffix string
	if dc.expanded {
		suffix = FormatExpandedSuffix()
	}
	if len(dc.columns) > 0 && activeTitle != "" {
		dc.panel.SetTitle(fmt.Sprintf(" %s · %d/%d %s%s ", dc.baseTitle, dc.activeCol+1, len(dc.columns), activeTitle, suffix))
		return
	}
	dc.panel.SetTitle(fmt.Sprintf(" %s%s ", dc.baseTitle, suffix))
}

// SectionHeader formats a column section heading, highlighting the active column when focused.
func (dc *DetailColumns) SectionHeader(colIdx int, title string) string {
	active := dc != nil && dc.focused && colIdx == dc.activeCol
	if IsMonochrome() {
		if active {
			return "[::bu]▸ " + title + "[::-]"
		}
		return "[::b]" + title + "[::-]"
	}
	pal := ActivePalette()
	if active {
		return fmt.Sprintf("[%s::b]▸ %s[::-]", TagFg(pal.TitleFocused), title)
	}
	return fmt.Sprintf("[%s::b]%s[::-]", TagFg(pal.Accent), title)
}

// HandleInput handles column switching, vertical scrolling, expand ('x'), and inspect (Enter/'v').
// Unhandled keys are returned unchanged.
func (dc *DetailColumns) HandleInput(event *tcell.EventKey) *tcell.EventKey {
	if dc == nil || event == nil {
		return event
	}

	switch event.Key() {
	case tcell.KeyLeft:
		dc.cycleCol(-1)
		return nil
	case tcell.KeyRight:
		dc.cycleCol(1)
		return nil
	case tcell.KeyUp:
		dc.scrollActive(-1)
		return nil
	case tcell.KeyDown:
		dc.scrollActive(1)
		return nil
	case tcell.KeyPgUp:
		dc.scrollActive(-dc.pageStep())
		return nil
	case tcell.KeyPgDn:
		dc.scrollActive(dc.pageStep())
		return nil
	case tcell.KeyHome:
		dc.scrollActiveToTop()
		return nil
	case tcell.KeyEnd:
		dc.scrollActiveToBottom()
		return nil
	case tcell.KeyEnter:
		if dc.onInspect != nil {
			dc.onInspect()
			return nil
		}
	case tcell.KeyRune:
		switch event.Rune() {
		case 'h':
			dc.cycleCol(-1)
			return nil
		case 'l':
			dc.cycleCol(1)
			return nil
		case 'k':
			dc.scrollActive(-1)
			return nil
		case 'j':
			dc.scrollActive(1)
			return nil
		case 'g':
			dc.scrollActiveToTop()
			return nil
		case 'G':
			dc.scrollActiveToBottom()
			return nil
		case 'x', 'X':
			if dc.onExpand != nil {
				dc.onExpand()
				return nil
			}
		case 'v', 'V':
			if dc.onInspect != nil {
				dc.onInspect()
				return nil
			}
		}
	}

	return event
}

type colScrollOffset struct {
	row int
	col int
}

// PreserveScroll saves per-column scroll offsets, executes redraw, and restores clamped offsets.
func (dc *DetailColumns) PreserveScroll(redraw func()) {
	if dc == nil {
		if redraw != nil {
			redraw()
		}
		return
	}
	offsets := make([]colScrollOffset, len(dc.columns))
	for i, col := range dc.columns {
		switch p := col.Primitive.(type) {
		case *tview.Table:
			offsets[i].row, offsets[i].col = p.GetOffset()
		case *tview.TextView:
			offsets[i].row, offsets[i].col = p.GetScrollOffset()
		}
	}

	if redraw != nil {
		redraw()
	}

	for i, col := range dc.columns {
		switch p := col.Primitive.(type) {
		case *tview.Table:
			row := clampTableOffset(p, offsets[i].row)
			p.SetOffset(row, offsets[i].col)
		case *tview.TextView:
			row := clampTextViewOffset(p, offsets[i].row)
			p.ScrollTo(row, offsets[i].col)
		}
	}
}

func (dc *DetailColumns) cycleCol(delta int) {
	if len(dc.columns) == 0 {
		return
	}
	dc.activeCol = (dc.activeCol + delta + len(dc.columns)) % len(dc.columns)
	dc.UpdateTitle()
	if dc.onChange != nil {
		dc.onChange()
	}
}

func (dc *DetailColumns) activePrimitive() tview.Primitive {
	if dc.activeCol < 0 || dc.activeCol >= len(dc.columns) {
		return nil
	}
	return dc.columns[dc.activeCol].Primitive
}

func (dc *DetailColumns) pageStep() int {
	prim := dc.activePrimitive()
	if rect, ok := prim.(interface{ GetInnerRect() (int, int, int, int) }); ok {
		_, _, _, h := rect.GetInnerRect()
		if h > 1 {
			return h - 1
		}
	}
	return 5
}

func (dc *DetailColumns) scrollActive(delta int) {
	switch p := dc.activePrimitive().(type) {
	case *tview.Table:
		rowOff, colOff := p.GetOffset()
		next := clampTableOffset(p, rowOff+delta)
		p.SetOffset(next, colOff)
	case *tview.TextView:
		rowOff, colOff := p.GetScrollOffset()
		next := clampTextViewOffset(p, rowOff+delta)
		p.ScrollTo(next, colOff)
	}
}

func (dc *DetailColumns) scrollActiveToTop() {
	switch p := dc.activePrimitive().(type) {
	case *tview.Table:
		_, colOff := p.GetOffset()
		p.SetOffset(0, colOff)
	case *tview.TextView:
		p.ScrollToBeginning()
	}
}

func (dc *DetailColumns) scrollActiveToBottom() {
	switch p := dc.activePrimitive().(type) {
	case *tview.Table:
		_, colOff := p.GetOffset()
		p.SetOffset(tableMaxOffset(p), colOff)
	case *tview.TextView:
		p.ScrollToEnd()
	}
}

func tableMaxOffset(tbl *tview.Table) int {
	if tbl == nil {
		return 0
	}
	rows := tbl.GetRowCount()
	if rows <= 0 {
		return 0
	}
	_, _, _, h := tbl.GetInnerRect()
	visible := 1
	if h > 0 {
		visible = h
	}
	return max(0, rows-visible)
}

func clampTableOffset(tbl *tview.Table, target int) int {
	if target < 0 {
		return 0
	}
	maxOff := tableMaxOffset(tbl)
	if target > maxOff {
		return maxOff
	}
	return target
}

func clampTextViewOffset(tv *tview.TextView, target int) int {
	if tv == nil || target <= 0 {
		return 0
	}
	text := tv.GetText(false)
	lines := strings.Count(text, "\n") + 1
	if strings.HasSuffix(text, "\n") {
		lines = strings.Count(text, "\n")
	}
	if lines <= 0 {
		return 0
	}
	_, _, _, h := tv.GetInnerRect()
	visible := 1
	if h > 0 {
		visible = h
	}
	// Wrapped lines can exceed newline count; avoid clamping below line count when wrapping.
	maxOff := max(0, lines-visible)
	if target > maxOff {
		return maxOff
	}
	return target
}
