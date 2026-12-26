package bt

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestTableModel_IdentitySelectionFilterSortAndPicker(t *testing.T) {
	cols := []ColumnDef{
		{ID: "NAME", Title: "NAME", Width: 14, FlexWeight: 2, Priority: 0, SortHotkey: "n", DefaultVisible: true},
		{ID: "CPU", Title: "CPU", Width: 8, AlignRight: true, Priority: 0, SortHotkey: "c", DefaultVisible: true},
		{ID: "IP", Title: "IP", Width: 12, Priority: 1, DefaultVisible: false},
	}
	tm := NewTableModel(cols, "NAME", true)
	items := []TableItem{
		{Key: "node-a", Cells: map[string]string{"NAME": "node-a", "CPU": "10%", "IP": "10.0.0.1"}, SearchText: "node-a 10.0.0.1"},
		{Key: "node-b", Cells: map[string]string{"NAME": "node-b", "CPU": "60%", "IP": "10.0.0.2"}, SearchText: "node-b 10.0.0.2"},
		{Key: "node-c", Cells: map[string]string{"NAME": "node-c", "CPU": "30%", "IP": "10.0.0.3"}, SearchText: "node-c 10.0.0.3"},
	}
	tm.SetItems(items)

	// Move down to node-b.
	tm.HandleKey(tea.KeyPressMsg{Code: tea.KeyDown})
	sel, ok := tm.Selected()
	if !ok || sel.Key != "node-b" {
		t.Fatalf("selected = %q, want node-b", sel.Key)
	}

	// Reorder backing items (simulating background refresh re-sort); selection must follow node-b.
	tm.SetItems([]TableItem{items[2], items[0], items[1]})
	sel, _ = tm.Selected()
	if sel.Key != "node-b" || tm.SelectedIndex() != 2 {
		t.Fatalf("identity selection failed after reorder: key=%q idx=%d", sel.Key, tm.SelectedIndex())
	}

	// Sort hotkey 'c' switches to CPU ascending; pressing again flips to descending.
	tm.HandleKey(tea.KeyPressMsg{Text: "c"})
	col, asc := tm.SortState()
	if col != "CPU" || !asc {
		t.Fatalf("sort state = (%q, %v), want (CPU, true)", col, asc)
	}
	tm.HandleKey(tea.KeyPressMsg{Text: "c"})
	col, asc = tm.SortState()
	if col != "CPU" || asc {
		t.Fatalf("sort state after second press = (%q, %v), want (CPU, false)", col, asc)
	}

	// Filter mode '/' narrows rows and Esc clears.
	tm.HandleKey(tea.KeyPressMsg{Text: "/"})
	if !tm.IsEditing() {
		t.Fatal("expected IsEditing() true after '/'")
	}
	tm.HandleKey(tea.KeyPressMsg{Text: "node-a"})
	vis, tot := tm.Count()
	if vis != 1 || tot != 3 {
		t.Fatalf("Count() = (%d, %d), want (1, 3)", vis, tot)
	}
	tm.HandleKey(tea.KeyPressMsg{Code: tea.KeyEsc})
	vis, _ = tm.Count()
	if tm.IsEditing() || vis != 3 {
		t.Fatalf("expected Esc to clear filter and restore 3 rows, got editing=%v vis=%d", tm.IsEditing(), vis)
	}

	// Column picker '=' toggles IP visibility and emits TableActionColumnsChanged on Enter.
	tm.HandleKey(tea.KeyPressMsg{Text: "="})
	if !tm.IsPickerOpen() {
		t.Fatal("expected column picker open")
	}
	tm.HandleKey(tea.KeyPressMsg{Text: "a"}) // show all
	_, act := tm.HandleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if act != TableActionColumnsChanged {
		t.Fatalf("expected TableActionColumnsChanged, got %v", act)
	}
	if len(tm.VisibleColumnIDs()) != 3 {
		t.Fatalf("expected 3 visible columns after 'a', got %v", tm.VisibleColumnIDs())
	}

	theme := ResolveTheme(ThemeDark, true)
	rendered := tm.View(theme, 64, 8, true, false, "none")
	for i, line := range strings.Split(rendered, "\n") {
		if w := lipgloss.Width(line); w != 64 {
			t.Fatalf("TableModel line %d width = %d, want 64", i, w)
		}
	}
}

func TestYAMLViewAndLogView(t *testing.T) {
	theme := ResolveTheme(ThemeDark, true)

	yv := NewYAMLView("apiVersion: v1\nkind: Pod\nmetadata:\n  name: api-1\n  secret: <redacted>\n")
	yv.HandleKey(tea.KeyPressMsg{Text: "/"}, 6)
	yv.HandleKey(tea.KeyPressMsg{Text: "api-1"}, 6)
	yv.HandleKey(tea.KeyPressMsg{Code: tea.KeyEnter}, 6)
	renderedYAML := ansi.Strip(yv.View(theme, 50, 6))
	if !strings.Contains(renderedYAML, "api-1") || !strings.Contains(renderedYAML, "1 matches") {
		t.Fatalf("expected YAML search match output, got:\n%s", renderedYAML)
	}

	lv := NewLogView(5)
	batch := make([]string, 8)
	for i := range batch {
		batch[i] = fmt.Sprintf("INFO line-%d", i)
	}
	lv.AppendLines(batch)
	vis, tot := lv.LineCount()
	if vis != 5 || tot != 5 {
		t.Fatalf("ring buffer cap failed: got (%d, %d), want (5, 5)", vis, tot)
	}
	if !lv.Follow() {
		t.Fatal("expected follow enabled by default")
	}
	lv.HandleKey(tea.KeyPressMsg{Code: tea.KeyUp}, 4)
	if lv.Follow() {
		t.Fatal("expected scrolling up to pause follow")
	}
	lv.HandleKey(tea.KeyPressMsg{Text: "w"}, 4)
	if !lv.Wrap() {
		t.Fatal("expected 'w' to enable wrap")
	}
	renderedLogs := ansi.Strip(lv.View(theme, 60, 6))
	if !strings.Contains(renderedLogs, "line-7") {
		t.Fatalf("expected newest log line in viewport, got:\n%s", renderedLogs)
	}
}
