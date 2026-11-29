package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestDetailColumns_NavigationScrollingAndVisualRender(t *testing.T) {
	t.Cleanup(func() {
		_, _ = ResolveAndApplyTheme("dark", "truecolor")
	})
	_, _ = ResolveAndApplyTheme("dark", "truecolor")

	panel := tview.NewFlex().SetDirection(tview.FlexColumn)
	panel.SetBorder(true)

	tbl := tview.NewTable().SetSelectable(false, false)
	for r := 0; r < 20; r++ {
		tbl.SetCell(r, 0, NewDataCell(fmt.Sprintf("RowKey-%02d", r)).SetSelectable(false))
		tbl.SetCell(r, 1, NewDataCell(fmt.Sprintf("RowVal-%02d", r)).SetSelectable(false))
	}

	tv := tview.NewTextView().SetDynamicColors(true).SetScrollable(true)
	var b strings.Builder
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&b, "Label-%02d: val-%02d\n", i, i)
	}
	tv.SetText(b.String())

	panel.AddItem(tbl, 0, 1, false)
	panel.AddItem(tv, 0, 1, false)

	inspected := 0
	expanded := 0
	changed := 0
	dc := NewDetailColumns(panel, "System Detail", []DetailColumn{
		{Title: "System", Primitive: tbl},
		{Title: "Labels", Primitive: tv},
	}, func() { inspected++ }, func() { expanded++ }, func() { changed++ })

	dc.SetFocused(true)
	if !strings.Contains(panel.GetTitle(), "System Detail · 1/2 System") {
		t.Fatalf("unexpected focused title %q", panel.GetTitle())
	}

	ts, err := NewTestScreen(80, 6) // 4 inner rows inside border
	if err != nil {
		t.Fatalf("NewTestScreen failed: %v", err)
	}
	t.Cleanup(ts.Close)

	ts.Draw(panel)
	beforeText := ts.Text()
	if !strings.Contains(beforeText, "RowKey-00") || strings.Contains(beforeText, "RowKey-06") {
		t.Fatalf("expected top rows before scroll, got:\n%s", beforeText)
	}

	// Down arrow & PgDn scroll *tview.Table even when SetSelectable(false, false).
	dc.HandleInput(tcell.NewEventKey(tcell.KeyDown, 0, tcell.ModNone))
	dc.HandleInput(tcell.NewEventKey(tcell.KeyPgDn, 0, tcell.ModNone))
	ts.Draw(panel)
	afterTableScroll := ts.Text()
	if strings.Contains(afterTableScroll, "RowKey-00") || !strings.Contains(afterTableScroll, "RowKey-05") {
		t.Fatalf("expected *tview.Table visual scroll past RowKey-00 to RowKey-05, got:\n%s", afterTableScroll)
	}

	// PreserveScroll keeps table offset across Clear()+repopulate.
	dc.PreserveScroll(func() {
		tbl.Clear()
		for r := 0; r < 20; r++ {
			tbl.SetCell(r, 0, NewDataCell(fmt.Sprintf("RowKey-%02d", r)).SetSelectable(false))
			tbl.SetCell(r, 1, NewDataCell(fmt.Sprintf("RowVal-%02d", r)).SetSelectable(false))
		}
	})
	rowOff, _ := tbl.GetOffset()
	if rowOff == 0 {
		t.Fatal("expected PreserveScroll to keep non-zero table offset")
	}

	// Right arrow switches to TextView column and scrolls it.
	dc.HandleInput(tcell.NewEventKey(tcell.KeyRight, 0, tcell.ModNone))
	if dc.ActiveColumn() != 1 || changed != 1 {
		t.Fatalf("expected ActiveColumn=1 changed=1, got col=%d changed=%d", dc.ActiveColumn(), changed)
	}
	if !strings.Contains(panel.GetTitle(), "System Detail · 2/2 Labels") {
		t.Fatalf("expected updated column title, got %q", panel.GetTitle())
	}

	dc.HandleInput(tcell.NewEventKey(tcell.KeyPgDn, 0, tcell.ModNone))
	ts.Draw(panel)
	afterTextScroll := ts.Text()
	if strings.Contains(afterTextScroll, "Label-00:") || !strings.Contains(afterTextScroll, "Label-04:") {
		t.Fatalf("expected *tview.TextView scroll past Label-00 to Label-04, got:\n%s", afterTextScroll)
	}

	// Home / 'G' scroll TextView top/bottom.
	dc.HandleInput(tcell.NewEventKey(tcell.KeyRune, 'G', tcell.ModNone))
	ts.Draw(panel)
	if !strings.Contains(ts.Text(), "Label-19:") {
		t.Fatalf("expected 'G' to reach Label-19, got:\n%s", ts.Text())
	}
	dc.HandleInput(tcell.NewEventKey(tcell.KeyRune, 'g', tcell.ModNone))
	ts.Draw(panel)
	if !strings.Contains(ts.Text(), "Label-00:") {
		t.Fatalf("expected 'g' to return to Label-00, got:\n%s", ts.Text())
	}

	// Left wraps back to column 0.
	dc.HandleInput(tcell.NewEventKey(tcell.KeyRune, 'h', tcell.ModNone))
	if dc.ActiveColumn() != 0 {
		t.Fatalf("expected 'h' to return to col 0, got %d", dc.ActiveColumn())
	}

	// 'x' expands, Enter/'v' inspects, Tab/Esc pass through.
	dc.HandleInput(tcell.NewEventKey(tcell.KeyRune, 'x', tcell.ModNone))
	dc.SetExpanded(true)
	ts.Draw(panel)
	if expanded != 1 || !ts.ContainsText("[expanded]") {
		t.Fatalf("expected expand trigger and [expanded] title, got expanded=%d screen=\n%s", expanded, ts.Text())
	}
	dc.HandleInput(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone))
	dc.HandleInput(tcell.NewEventKey(tcell.KeyRune, 'v', tcell.ModNone))
	if inspected != 2 {
		t.Fatalf("expected Enter and 'v' to trigger onInspect twice, got %d", inspected)
	}
	if ev := dc.HandleInput(tcell.NewEventKey(tcell.KeyTab, 0, tcell.ModNone)); ev == nil {
		t.Fatal("expected Tab to be returned unhandled")
	}

	// Monochrome section header uses strictly zero color tags.
	_, _ = ResolveAndApplyTheme("monochrome", "truecolor")
	if hdr := dc.SectionHeader(0, "System"); hdr != "[::bu]▸ System[::-]" {
		t.Fatalf("unexpected monochrome active header %q", hdr)
	}
	if hdr := dc.SectionHeader(1, "Labels"); hdr != "[::b]Labels[::-]" {
		t.Fatalf("unexpected monochrome inactive header %q", hdr)
	}

	// Reset clears activeCol and offsets.
	dc.Reset()
	rOff, _ := tbl.GetOffset()
	tvOff, _ := tv.GetScrollOffset()
	if dc.ActiveColumn() != 0 || rOff != 0 || tvOff != 0 {
		t.Fatalf("expected Reset to zero col/offsets, got col=%d tbl=%d tv=%d", dc.ActiveColumn(), rOff, tvOff)
	}
}
