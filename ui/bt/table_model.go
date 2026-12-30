package bt

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

const tableDoubleClickWindow = 450 * time.Millisecond

// ColumnDef describes a configurable column in a stateful TableModel.
type ColumnDef struct {
	ID             string // canonical column ID (e.g. "NAME", "CPU", "MEMORY")
	Title          string // display header label
	Description    string // optional help text shown in '=' column picker
	Width          int
	FlexWeight     int
	AlignRight     bool
	Priority       int    // lower stays visible on narrow terminals; 0 = always shown
	SortHotkey     string // optional single-letter sort key (e.g. "n", "c", "m")
	DefaultVisible bool
}

// TableItem is one logical row tracked by stable identity Key across refreshes.
type TableItem struct {
	Key        string            // stable resource identity (e.g. "ns/name" or "node-1")
	Cells      map[string]string // column ID -> rendered cell text
	SearchText string            // lowercase searchable text for '/' filtering
	CopyText   string            // text copied on 'y' (defaults to Key when empty)
}

// TableAction describes a side-effect returned by TableModel key/mouse handling.
type TableAction uint8

const (
	TableActionNone TableAction = iota
	TableActionSelect
	TableActionYank
	TableActionExpand
	TableActionColumnsChanged
)

// TableModel wraps RenderTable with identity-based selection persistence, column
// sorting, live '/' filtering, '=' column visibility picker, '[x]' expand, and mouse support.
type TableModel struct {
	allCols     []ColumnDef
	visibleCols map[string]bool

	items       []TableItem
	filtered    []TableItem
	selectedIdx int
	selectedKey string

	sortColID string
	sortAsc   bool

	filtering   bool
	filterQuery string

	pickerOpen bool
	pickerIdx  int

	lastClickKey string
	lastClickAt  time.Time
}

// NewTableModel constructs a TableModel with default visible columns and sort order.
func NewTableModel(cols []ColumnDef, defaultSortCol string, defaultSortAsc bool) *TableModel {
	vis := make(map[string]bool, len(cols))
	anyDefault := false
	for _, c := range cols {
		if c.DefaultVisible {
			vis[c.ID] = true
			anyDefault = true
		}
	}
	if !anyDefault {
		for _, c := range cols {
			vis[c.ID] = true
		}
	}
	if defaultSortCol == "" && len(cols) > 0 {
		defaultSortCol = cols[0].ID
	}
	return &TableModel{
		allCols:     cols,
		visibleCols: vis,
		sortColID:   defaultSortCol,
		sortAsc:     defaultSortAsc,
	}
}

// SetVisibleColumns enables exactly the specified column IDs (ignoring unknown IDs).
// If no valid IDs match, existing visibility is kept unchanged.
func (tm *TableModel) SetVisibleColumns(ids []string) {
	if len(ids) == 0 {
		return
	}
	valid := make(map[string]bool, len(tm.allCols))
	for _, c := range tm.allCols {
		valid[c.ID] = true
	}
	next := make(map[string]bool, len(ids))
	for _, id := range ids {
		upper := strings.ToUpper(strings.TrimSpace(id))
		if valid[upper] {
			next[upper] = true
		}
	}
	if len(next) > 0 {
		tm.visibleCols = next
	}
}

// ShowAllColumns enables every defined column.
func (tm *TableModel) ShowAllColumns() {
	for _, c := range tm.allCols {
		tm.visibleCols[c.ID] = true
	}
}

// SetColumnTitle updates the display header label for the column matching id.
func (tm *TableModel) SetColumnTitle(id, title string) {
	for i := range tm.allCols {
		if tm.allCols[i].ID == id {
			tm.allCols[i].Title = title
			return
		}
	}
}

// VisibleColumnIDs returns the currently visible column IDs in canonical order.
func (tm *TableModel) VisibleColumnIDs() []string {
	out := make([]string, 0, len(tm.allCols))
	for _, c := range tm.allCols {
		if tm.visibleCols[c.ID] {
			out = append(out, c.ID)
		}
	}
	return out
}

// SetSort configures the active sort column ID and direction.
func (tm *TableModel) SetSort(colID string, asc bool) {
	upper := strings.ToUpper(strings.TrimSpace(colID))
	for _, c := range tm.allCols {
		if c.ID == upper {
			tm.sortColID = c.ID
			tm.sortAsc = asc
			return
		}
	}
}

// SortState returns the active sort column ID and direction.
func (tm *TableModel) SortState() (colID string, asc bool) {
	return tm.sortColID, tm.sortAsc
}

// ToggleSort switches to colID (ascending) or reverses direction if already active.
func (tm *TableModel) ToggleSort(colID string) {
	if tm.sortColID == colID {
		tm.sortAsc = !tm.sortAsc
		return
	}
	tm.sortColID = colID
	tm.sortAsc = true
}

// IsEditing reports whether the table is actively capturing text input (filter or column picker).
func (tm *TableModel) IsEditing() bool {
	return tm.filtering || tm.pickerOpen
}

// IsPickerOpen reports whether the '=' column visibility overlay is active.
func (tm *TableModel) IsPickerOpen() bool {
	return tm.pickerOpen
}

// FilterQuery returns the active inline row filter string.
func (tm *TableModel) FilterQuery() string {
	return tm.filterQuery
}

// SetFilter updates the active inline filter and re-applies filtering while preserving selection identity.
func (tm *TableModel) SetFilter(query string) {
	tm.filterQuery = query
	tm.rebuildFiltered()
}

// SetItems updates the table's backing rows while preserving selection by stable resource Key.
func (tm *TableModel) SetItems(items []TableItem) {
	tm.items = items
	tm.rebuildFiltered()
}

func (tm *TableModel) rebuildFiltered() {
	q := strings.ToLower(strings.TrimSpace(tm.filterQuery))
	if q == "" {
		tm.filtered = tm.items
	} else {
		out := make([]TableItem, 0, len(tm.items))
		for _, it := range tm.items {
			hay := it.SearchText
			if hay == "" {
				hay = strings.ToLower(it.Key)
			}
			if strings.Contains(hay, q) {
				out = append(out, it)
			}
		}
		tm.filtered = out
	}

	if len(tm.filtered) == 0 {
		tm.selectedIdx = 0
		return
	}

	// Restore selection by resource identity across refreshes and re-sorts.
	if tm.selectedKey != "" {
		for i, it := range tm.filtered {
			if it.Key == tm.selectedKey {
				tm.selectedIdx = i
				return
			}
		}
	}

	if tm.selectedIdx < 0 {
		tm.selectedIdx = 0
	}
	if tm.selectedIdx >= len(tm.filtered) {
		tm.selectedIdx = len(tm.filtered) - 1
	}
	tm.selectedKey = tm.filtered[tm.selectedIdx].Key
}

// Selected returns the currently selected TableItem, if any.
func (tm *TableModel) Selected() (TableItem, bool) {
	if len(tm.filtered) == 0 || tm.selectedIdx < 0 || tm.selectedIdx >= len(tm.filtered) {
		return TableItem{}, false
	}
	return tm.filtered[tm.selectedIdx], true
}

// SelectedIndex returns the current 0-based selected row index.
func (tm *TableModel) SelectedIndex() int {
	return tm.selectedIdx
}

// Count returns the number of filtered (visible) rows and total backing rows.
func (tm *TableModel) Count() (visible int, total int) {
	return len(tm.filtered), len(tm.items)
}

func (tm *TableModel) setSelectedIdx(idx int) {
	if len(tm.filtered) == 0 {
		tm.selectedIdx = 0
		return
	}
	if idx < 0 {
		idx = 0
	}
	if idx >= len(tm.filtered) {
		idx = len(tm.filtered) - 1
	}
	tm.selectedIdx = idx
	tm.selectedKey = tm.filtered[idx].Key
}

// HandleKey processes table navigation, sorting, '/' filtering, '=' column picker, 'y' yank, and 'x' expand.
func (tm *TableModel) HandleKey(msg tea.KeyPressMsg) (handled bool, action TableAction) {
	if tm.pickerOpen {
		return tm.handlePickerKey(msg)
	}
	if tm.filtering {
		return tm.handleFilterKey(msg)
	}

	k := msg.String()
	switch k {
	case "up", "k":
		tm.setSelectedIdx(tm.selectedIdx - 1)
		return true, TableActionNone
	case "down", "j":
		tm.setSelectedIdx(tm.selectedIdx + 1)
		return true, TableActionNone
	case "pgup", "ctrl+u":
		tm.setSelectedIdx(tm.selectedIdx - 10)
		return true, TableActionNone
	case "pgdown", "ctrl+d":
		tm.setSelectedIdx(tm.selectedIdx + 10)
		return true, TableActionNone
	case "home", "g":
		tm.setSelectedIdx(0)
		return true, TableActionNone
	case "end", "G":
		tm.setSelectedIdx(len(tm.filtered) - 1)
		return true, TableActionNone
	case "/":
		tm.filtering = true
		return true, TableActionNone
	case "esc":
		if tm.filterQuery != "" {
			tm.filterQuery = ""
			tm.rebuildFiltered()
			return true, TableActionNone
		}
		return false, TableActionNone
	case "=":
		if len(tm.allCols) > 1 {
			tm.pickerOpen = true
			tm.pickerIdx = 0
			return true, TableActionNone
		}
		return false, TableActionNone
	case "enter":
		if _, ok := tm.Selected(); ok {
			return true, TableActionSelect
		}
		return true, TableActionNone
	case "y", "Y":
		if _, ok := tm.Selected(); ok {
			return true, TableActionYank
		}
		return true, TableActionNone
	case "x", "X":
		return true, TableActionExpand
	}

	// Column sort hotkeys (single character).
	if len(k) == 1 {
		for _, c := range tm.allCols {
			if c.SortHotkey != "" && c.SortHotkey == k {
				tm.ToggleSort(c.ID)
				return true, TableActionNone
			}
		}
	}

	return false, TableActionNone
}

func (tm *TableModel) handleFilterKey(msg tea.KeyPressMsg) (bool, TableAction) {
	switch msg.String() {
	case "esc":
		tm.filtering = false
		tm.filterQuery = ""
		tm.rebuildFiltered()
		return true, TableActionNone
	case "enter":
		tm.filtering = false
		return true, TableActionNone
	case "backspace":
		if len(tm.filterQuery) > 0 {
			r := []rune(tm.filterQuery)
			tm.filterQuery = string(r[:len(r)-1])
			tm.rebuildFiltered()
		}
		return true, TableActionNone
	default:
		if msg.Text != "" {
			tm.filterQuery += msg.Text
			tm.rebuildFiltered()
			return true, TableActionNone
		}
	}
	return true, TableActionNone
}

func (tm *TableModel) handlePickerKey(msg tea.KeyPressMsg) (bool, TableAction) {
	switch msg.String() {
	case "esc", "=":
		tm.pickerOpen = false
		return true, TableActionNone
	case "enter":
		tm.pickerOpen = false
		return true, TableActionColumnsChanged
	case "up", "k":
		if tm.pickerIdx > 0 {
			tm.pickerIdx--
		}
		return true, TableActionNone
	case "down", "j":
		if tm.pickerIdx < len(tm.allCols)-1 {
			tm.pickerIdx++
		}
		return true, TableActionNone
	case " ":
		if tm.pickerIdx >= 0 && tm.pickerIdx < len(tm.allCols) {
			id := tm.allCols[tm.pickerIdx].ID
			if tm.visibleCols[id] {
				if len(tm.VisibleColumnIDs()) > 1 {
					delete(tm.visibleCols, id)
				}
			} else {
				tm.visibleCols[id] = true
			}
		}
		return true, TableActionNone
	case "a":
		tm.ShowAllColumns()
		return true, TableActionNone
	case "d":
		tm.visibleCols = make(map[string]bool, len(tm.allCols))
		for _, c := range tm.allCols {
			if c.DefaultVisible {
				tm.visibleCols[c.ID] = true
			}
		}
		if len(tm.visibleCols) == 0 && len(tm.allCols) > 0 {
			tm.visibleCols[tm.allCols[0].ID] = true
		}
		return true, TableActionNone
	}
	return true, TableActionNone
}

// HandleMouseClick selects a row given coordinates relative to the table body
// (where y=0 is the header line and data rows start at y=2, or y=1 if compact).
func (tm *TableModel) HandleMouseClick(relY, tableH int, compactHeader bool) TableAction {
	if len(tm.filtered) == 0 {
		return TableActionNone
	}
	headerLines := 2
	if compactHeader || tableH < 3 {
		headerLines = 1
	}
	if tm.filtering || tm.filterQuery != "" {
		headerLines++ // inline filter strip at top of table body
	}
	rowOffset := relY - headerLines
	bodyH := max(1, tableH-headerLines)
	if rowOffset < 0 || rowOffset >= bodyH {
		return TableActionNone
	}

	start := 0
	if tm.selectedIdx >= bodyH {
		start = tm.selectedIdx - bodyH + 1
	}
	targetIdx := start + rowOffset
	if targetIdx < 0 || targetIdx >= len(tm.filtered) {
		return TableActionNone
	}

	targetKey := tm.filtered[targetIdx].Key
	now := time.Now()
	isDouble := targetKey == tm.lastClickKey && now.Sub(tm.lastClickAt) <= tableDoubleClickWindow
	tm.setSelectedIdx(targetIdx)
	tm.lastClickKey = targetKey
	tm.lastClickAt = now
	if isDouble {
		return TableActionSelect
	}
	return TableActionNone
}

// HandleMouseWheel moves the table selection up or down by one row.
func (tm *TableModel) HandleMouseWheel(up bool) {
	if up {
		tm.setSelectedIdx(tm.selectedIdx - 1)
	} else {
		tm.setSelectedIdx(tm.selectedIdx + 1)
	}
}

// View renders the table (including inline filter strip when active) into width x height.
func (tm *TableModel) View(theme Theme, width, height int, focused bool, compactHeader bool, emptyText string) string {
	w := max(width, 16)
	h := max(height, 2)

	var prefix string
	tableH := h
	if tm.filtering || tm.filterQuery != "" {
		cursor := ""
		if tm.filtering {
			cursor = "█"
		}
		lbl := theme.StyleFG(theme.Accent).Bold(true).Render(" / ")
		qText := theme.StyleFG(theme.Text).Render(tm.filterQuery + cursor)
		hint := theme.StyleFG(theme.Muted).Render(fmt.Sprintf("  (%d/%d · esc clear)", len(tm.filtered), len(tm.items)))
		prefix = FitLine(lbl+qText+hint, w) + "\n"
		tableH = max(2, h-1)
	}

	activeCols := make([]ColumnDef, 0, len(tm.allCols))
	renderCols := make([]TableColumn, 0, len(tm.allCols))
	sortIdx := -1
	for _, c := range tm.allCols {
		if !tm.visibleCols[c.ID] {
			continue
		}
		if c.ID == tm.sortColID {
			sortIdx = len(renderCols)
		}
		activeCols = append(activeCols, c)
		renderCols = append(renderCols, TableColumn{
			Title:      c.Title,
			Width:      c.Width,
			FlexWeight: c.FlexWeight,
			AlignRight: c.AlignRight,
			Priority:   c.Priority,
		})
	}

	rows := make([]TableRow, len(tm.filtered))
	for i, it := range tm.filtered {
		cells := make([]string, len(activeCols))
		for ci, c := range activeCols {
			cells[ci] = it.Cells[c.ID]
		}
		rows[i] = TableRow{Cells: cells}
	}

	rendered := RenderTable(theme, renderCols, rows, TableOpts{
		Width:         w,
		Height:        tableH,
		Selected:      tm.selectedIdx,
		Focused:       focused,
		SortCol:       sortIdx,
		SortAsc:       tm.sortAsc,
		CompactHeader: compactHeader,
		EmptyText:     emptyText,
		FilterQuery:   tm.filterQuery,
	})
	return prefix + rendered
}

// RenderColumnPicker renders the centered '=' column selection overlay panel.
func (tm *TableModel) RenderColumnPicker(theme Theme, title string, screenW, screenH int) string {
	pw := min(max(44, screenW/2), min(68, max(44, screenW-6)))
	ph := min(len(tm.allCols)+5, max(10, screenH-6))
	innerW := max(16, pw-2)
	bodyH := max(3, ph-2)

	start := 0
	if tm.pickerIdx >= bodyH {
		start = tm.pickerIdx - bodyH + 1
	}
	end := min(len(tm.allCols), start+bodyH)

	lines := make([]string, 0, bodyH)
	for i := start; i < end; i++ {
		c := tm.allCols[i]
		checked := "[ ]"
		if tm.visibleCols[c.ID] {
			checked = "[✓]"
		}
		selected := i == tm.pickerIdx
		desc := c.Description
		if desc == "" {
			desc = c.Title
		}
		raw := fmt.Sprintf(" %s %-11s %s", checked, c.ID, desc)
		if selected {
			st := lipgloss.NewStyle().Bold(true)
			if theme.Monochrome {
				st = st.Reverse(true)
			} else {
				st = st.Background(theme.SelectBg).Foreground(theme.SelectFg)
			}
			lines = append(lines, st.Render(FitLine("▸"+raw, innerW)))
		} else {
			boxStyle := theme.StyleFG(theme.Muted)
			if tm.visibleCols[c.ID] {
				boxStyle = theme.StyleFG(theme.OK).Bold(true)
			}
			line := fmt.Sprintf("  %s %s %s",
				boxStyle.Render(checked),
				theme.StyleFG(theme.Text).Render(fmt.Sprintf("%-11s", c.ID)),
				theme.StyleFG(theme.Muted).Render(desc),
			)
			lines = append(lines, FitLine(line, innerW))
		}
	}

	return RenderPanel(theme, PanelOpts{
		Title:      title + " Columns",
		RightTitle: "✕",
		Width:      pw,
		Height:     ph,
		Focused:    true,
	}, strings.Join(lines, "\n"))
}
