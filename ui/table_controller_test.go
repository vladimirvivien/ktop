package ui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestTableController_Sort(t *testing.T) {
	redrawCount := 0
	table := tview.NewTable()
	tc := NewTableController(table, TableControllerConfig{
		DefaultSortColumn: "NAME",
		DefaultSortAsc:    true,
		ColumnToKey: map[string]rune{
			"NAME": 'n',
			"CPU":  'c',
			"MEM":  'm',
		},
		OnRedraw: func() {
			redrawCount++
		},
	})

	col, asc := tc.GetSortParams()
	if col != "NAME" || !asc {
		t.Fatalf("expected initial sort NAME ▲, got %s %v", col, asc)
	}

	// Toggle same column -> descending
	tc.ToggleSort("NAME")
	col, asc = tc.GetSortParams()
	if col != "NAME" || asc {
		t.Fatalf("expected NAME ▼, got %s %v", col, asc)
	}
	if redrawCount != 1 {
		t.Errorf("expected 1 redraw, got %d", redrawCount)
	}

	// Switch column -> ascending
	tc.ToggleSort("CPU")
	col, asc = tc.GetSortParams()
	if col != "CPU" || !asc {
		t.Fatalf("expected CPU ▲, got %s %v", col, asc)
	}

	// Handle sort key 'm'
	if !tc.HandleSortKey('m') {
		t.Errorf("expected 'm' to be handled")
	}
	col, asc = tc.GetSortParams()
	if col != "MEM" || !asc {
		t.Fatalf("expected MEM ▲, got %s %v", col, asc)
	}

	// Unmapped key 'z'
	if tc.HandleSortKey('z') {
		t.Errorf("expected unmapped key 'z' to return false")
	}

	// Test visible columns restriction
	tc.SetVisibleColumns([]string{"NAME", "CPU"})
	if tc.HandleSortKey('m') {
		t.Errorf("expected 'm' (MEM) to be rejected when not in visible columns")
	}
}

func TestTableController_FormatHeader(t *testing.T) {
	table := tview.NewTable()
	tc := NewTableController(table, TableControllerConfig{
		DefaultSortColumn: "CPU",
		DefaultSortAsc:    true,
		ColumnToKey: map[string]rune{
			"CPU":  'c',
			"NAME": 'n',
		},
	})

	hdrCPU := tc.FormatColumnHeader("CPU")
	if !strings.Contains(hdrCPU, "▲") {
		t.Errorf("expected CPU header to have sort indicator ▲, got %s", hdrCPU)
	}

	hdrName := tc.FormatColumnHeader("NAME")
	if strings.Contains(hdrName, "▲") || strings.Contains(hdrName, "▼") {
		t.Errorf("NAME header should not have sort indicator, got %s", hdrName)
	}

	tc.ToggleSort("CPU")
	hdrCPUDesc := tc.FormatColumnHeader("CPU")
	if !strings.Contains(hdrCPUDesc, "▼") {
		t.Errorf("expected CPU header to have sort indicator ▼, got %s", hdrCPUDesc)
	}
}

func TestTableController_FilterLifecycle(t *testing.T) {
	redrawCount := 0
	table := tview.NewTable()
	tc := NewTableController(table, TableControllerConfig{
		DefaultSortColumn: "NAME",
		DefaultSortAsc:    true,
		ColumnToKey: map[string]rune{
			"NAME": 'n',
		},
		OnRedraw: func() {
			redrawCount++
		},
	})

	// Start filter with '/'
	evSlash := tcell.NewEventKey(tcell.KeyRune, '/', tcell.ModNone)
	if res := tc.HandleInput(evSlash); res != nil {
		t.Errorf("expected '/' to be consumed")
	}
	if !tc.Filter().Editing {
		t.Fatalf("expected filter to be in editing mode")
	}

	// Type 't', 'e', 's', 't'
	for _, r := range "test" {
		ev := tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone)
		tc.HandleInput(ev)
	}
	if tc.Filter().Text != "test" {
		t.Fatalf("expected filter text 'test', got %q", tc.Filter().Text)
	}

	// Backspace
	evBksp := tcell.NewEventKey(tcell.KeyBackspace, 0, tcell.ModNone)
	tc.HandleInput(evBksp)
	if tc.Filter().Text != "tes" {
		t.Fatalf("expected filter text 'tes', got %q", tc.Filter().Text)
	}

	// Confirm Enter
	evEnter := tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone)
	tc.HandleInput(evEnter)
	if tc.Filter().Editing || !tc.Filter().Active {
		t.Fatalf("expected filter active and not editing")
	}

	// Clear Esc
	evEsc := tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone)
	tc.HandleInput(evEsc)
	if tc.Filter().Active || tc.Filter().Text != "" {
		t.Fatalf("expected filter cleared")
	}
}

func TestTableController_Sparklines(t *testing.T) {
	cache := make(map[string]*Sparkline)
	colors := DefaultColorKeys()

	sp1 := GetSparkline(cache, "node1", 10, colors)
	if sp1 == nil || len(cache) != 1 {
		t.Fatalf("expected sparkline created in cache")
	}

	sp2 := GetSparkline(cache, "node1", 15, colors)
	if sp1 != sp2 {
		t.Errorf("expected cached sparkline to be reused")
	}

	GetSparkline(cache, "node2", 10, colors)
	if len(cache) != 2 {
		t.Fatalf("expected 2 sparklines in cache")
	}

	// Prune node1
	PruneSparklines(cache, map[string]bool{"node2": true})
	if len(cache) != 1 || cache["node2"] == nil {
		t.Fatalf("expected node1 pruned and node2 retained")
	}
}

func TestTableController_ConfigureColumns(t *testing.T) {
	configured := false
	table := tview.NewTable()
	tc := NewTableController(table, TableControllerConfig{
		DefaultSortColumn: "NAME",
		ColumnToKey: map[string]rune{
			"CPU": 'c',
		},
		OnConfigureColumns: func() {
			configured = true
		},
	})

	// Pressing lowercase 'c' should sort by CPU, NOT trigger column configuration
	evLowerC := tcell.NewEventKey(tcell.KeyRune, 'c', tcell.ModNone)
	tc.HandleInput(evLowerC)
	if configured {
		t.Fatalf("lowercase 'c' should not trigger OnConfigureColumns")
	}
	col, _ := tc.GetSortParams()
	if col != "CPU" {
		t.Fatalf("expected sort column CPU, got %s", col)
	}

	// Pressing '=' should trigger OnConfigureColumns
	evEqual := tcell.NewEventKey(tcell.KeyRune, '=', tcell.ModNone)
	tc.HandleInput(evEqual)
	if !configured {
		t.Fatalf("'=' should trigger OnConfigureColumns")
	}

	// In filter edit mode, '=' should be typed into the filter, not trigger configuration
	configured = false
	tc.Filter().StartEditing()
	tc.HandleInput(evEqual)
	if configured {
		t.Fatalf("'=' in filter edit mode should not trigger OnConfigureColumns")
	}
	if tc.Filter().Text != "=" {
		t.Fatalf("expected filter text '=', got '%s'", tc.Filter().Text)
	}
}

func TestTableController_ExpandTriggerAndFilterGuard(t *testing.T) {
	expandCalls := 0
	table := tview.NewTable()
	tc := NewTableController(table, TableControllerConfig{
		DefaultSortColumn: "NAME",
		ColumnToKey: map[string]rune{
			"NAME": 'n',
		},
		OnExpand: func() {
			expandCalls++
		},
	})

	if res := tc.HandleInput(tcell.NewEventKey(tcell.KeyRune, 'x', tcell.ModNone)); res != nil {
		t.Fatalf("expected 'x' to be consumed by OnExpand")
	}
	if res := tc.HandleInput(tcell.NewEventKey(tcell.KeyRune, 'X', tcell.ModNone)); res != nil {
		t.Fatalf("expected 'X' to be consumed by OnExpand")
	}
	if expandCalls != 2 {
		t.Fatalf("expected 2 expand triggers, got %d", expandCalls)
	}

	// While editing filter text, 'x' must go into the filter instead of expanding.
	tc.Filter().StartEditing()
	if res := tc.HandleInput(tcell.NewEventKey(tcell.KeyRune, 'x', tcell.ModNone)); res != nil {
		t.Fatalf("expected 'x' during filter editing to be consumed by filter")
	}
	if expandCalls != 2 {
		t.Fatalf("did not expect 'x' to trigger OnExpand while filter editing")
	}
	if tc.Filter().Text != "x" {
		t.Fatalf("expected filter text 'x', got %q", tc.Filter().Text)
	}
}

func TestTableSelection_IdentityPersistenceAndFallback(t *testing.T) {
	populate := func(tbl *tview.Table, keys []string) {
		tbl.Clear()
		tbl.SetCell(0, 0, tview.NewTableCell("NAME").SetSelectable(false))
		for i, k := range keys {
			tbl.SetCell(i+1, 0, tview.NewTableCell(k))
		}
	}

	tbl := tview.NewTable()
	tbl.SetFixed(1, 0)
	tc := NewTableController(tbl, TableControllerConfig{DefaultSortColumn: "NAME"})

	// Focusing while empty, then receiving rows via EndRedraw, selects row 1.
	tc.BeginRedraw()
	populate(tbl, nil)
	tc.EndRedraw(nil)
	tc.OnFocus()

	tc.BeginRedraw()
	populate(tbl, []string{"alpha", "beta", "gamma"})
	tc.EndRedraw([]string{"alpha", "beta", "gamma"})
	if row, _ := tbl.GetSelection(); row != 1 {
		t.Fatalf("expected initial focus on first arriving row 1, got %d", row)
	}

	// Move to row 2 ("beta"), blur, and reorder rows while unfocused.
	tbl.Select(2, 0)
	tc.OnBlur()
	tc.PreserveAndClear(func() {
		tbl.Clear()
	})
	tc.BeginRedraw()
	populate(tbl, []string{"aardvark", "alpha", "beta", "gamma"})
	tc.EndRedraw([]string{"aardvark", "alpha", "beta", "gamma"})

	tc.OnFocus()
	if row, _ := tbl.GetSelection(); row != 3 {
		t.Fatalf("expected re-focus to restore 'beta' at shifted row 3, got row %d", row)
	}

	// Blur and delete "beta": re-focus must fall back to row 1.
	tc.OnBlur()
	tc.BeginRedraw()
	populate(tbl, []string{"aardvark", "alpha", "gamma"})
	tc.EndRedraw([]string{"aardvark", "alpha", "gamma"})

	tc.OnFocus()
	if row, _ := tbl.GetSelection(); row != 1 {
		t.Fatalf("expected re-focus after deleted item to fall back to row 1, got %d", row)
	}

	// Empty keys fall back to clamped row index.
	tbl2 := tview.NewTable()
	tbl2.SetFixed(1, 0)
	tc2 := NewTableController(tbl2, TableControllerConfig{})
	tc2.BeginRedraw()
	populate(tbl2, []string{"r1", "r2", "r3"})
	tc2.EndRedraw([]string{"", "", ""})
	tc2.OnFocus()
	tbl2.Select(3, 0)
	tc2.OnBlur()
	tc2.BeginRedraw()
	populate(tbl2, []string{"r1", "r2"})
	tc2.EndRedraw([]string{"", ""})
	tc2.OnFocus()
	if row, _ := tbl2.GetSelection(); row != 2 {
		t.Fatalf("expected empty-key row index clamped to 2, got %d", row)
	}

	// ResetSelection clears saved position so next focus returns to row 1.
	tc2.ResetSelection()
	tc2.OnBlur()
	tc2.OnFocus()
	if row, _ := tbl2.GetSelection(); row != 1 {
		t.Fatalf("expected ResetSelection to restore row 1 on next focus, got %d", row)
	}
}
