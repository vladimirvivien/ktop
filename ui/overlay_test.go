package ui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestOverlayFrame_PreservesUnderlyingChromeInMargins(t *testing.T) {
	ts, err := NewTestScreen(100, 24)
	if err != nil {
		t.Fatalf("NewTestScreen failed: %v", err)
	}
	t.Cleanup(ts.Close)

	bg := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(tview.NewTextView().SetText("HEADER_VISIBLE_ROW"), 3, 0, false).
		AddItem(tview.NewTextView().SetText("TABS_VISIBLE_ROW"), 1, 0, false).
		AddItem(tview.NewBox(), 0, 1, false).
		AddItem(tview.NewTextView().SetText("FOOTER_VISIBLE_ROW"), 3, 0, false)

	modalBody := tview.NewTextView().SetText("FLOATING_POD_MODAL")
	modalBody.SetBorder(true).SetTitle(" Pod Inspector ")

	overlay := NewOverlayFrame(modalBody, 4, 3, 3, 3)

	root := tview.NewPages()
	root.AddPage("main", bg, true, true)
	root.AddPage("modal", overlay, true, true)

	ts.Draw(root)
	text := ts.Text()
	for _, want := range []string{"HEADER_VISIBLE_ROW", "TABS_VISIBLE_ROW", "FLOATING_POD_MODAL", "Pod Inspector", "FOOTER_VISIBLE_ROW"} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected %q visible with OverlayFrame, got:\n%s", want, text)
		}
	}
}

func TestOverlayFrame_DimsHeaderTabsAndBodyWhileKeepingFooterNormal(t *testing.T) {
	t.Cleanup(func() {
		_, _ = ResolveAndApplyTheme("dark", "truecolor")
	})

	for _, tc := range []struct {
		theme string
		mode  string
		mono  bool
	}{
		{"dark", "truecolor", false},
		{"monochrome", "none", true},
	} {
		t.Run(tc.theme, func(t *testing.T) {
			rt, err := ResolveAndApplyTheme(tc.theme, tc.mode)
			if err != nil {
				t.Fatalf("ResolveAndApplyTheme failed: %v", err)
			}

			ts, err := NewTestScreen(100, 24)
			if err != nil {
				t.Fatalf("NewTestScreen failed: %v", err)
			}
			defer ts.Close()

			tabView := tview.NewTextView().SetText("[1] Overview")
			tabView.SetTextColor(rt.Palette.TabActiveFg).SetBackgroundColor(rt.Palette.TabActiveBg)

			hdrTable := tview.NewTable()
			hdrTable.SetCell(0, 0, tview.NewTableCell("BACKGROUND_BODY"))
			hdrTable.SetCell(1, 0, tview.NewTableCell("HDR").SetBackgroundColor(rt.Palette.HeaderBg).SetTextColor(rt.Palette.HeaderFg))
			hdrTable.SetCell(2, 0, tview.NewTableCell("SEL").SetBackgroundColor(rt.Palette.RowSelectedBg).SetTextColor(rt.Palette.RowSelectedFg))

			bg := tview.NewFlex().SetDirection(tview.FlexRow).
				AddItem(tview.NewTextView().SetText("HEADER_ROW"), 3, 0, false).
				AddItem(tabView, 1, 0, false).
				AddItem(hdrTable, 0, 1, false).
				AddItem(tview.NewTextView().SetText("FOOTER_ROW"), 3, 0, false)

			modalBox := NewModalBox(tview.NewTextView().SetText("INNER"), " Centered Modal ")
			overlay := NewCenteredOverlayFrame(modalBox, 50, 10, 4, 3)

			pages := tview.NewPages()
			pages.AddPage("main", bg, true, true)
			pages.AddPage("modal", overlay, true, true)

			ts.Draw(pages)
			cells, w, _ := ts.Screen().GetContents()

			// Only the bottom 3-row footer remains normal (un-dimmed).
			_, _, ftrAttrs := cells[21*w].Style.Decompose()
			if ftrAttrs&tcell.AttrDim != 0 {
				t.Errorf("footer (0,21) expected normal display without AttrDim, got attrs=%v", ftrAttrs)
			}

			// Centered modal occupies ix=25, iy=7, iw=50, ih=10.
			// Header (row 0), tabs (row 3), and body area outside modal (rows 4..20, including colored header/selection) must be dimmed.
			checkDimmed := func(col, row int, label string) {
				fg, bgCol, attrs := cells[row*w+col].Style.Decompose()
				if attrs&tcell.AttrDim == 0 {
					t.Errorf("%s (%d,%d) expected AttrDim, got attrs=%v", label, col, row, attrs)
				}
				if tc.mono {
					if fg != tcell.ColorDefault || bgCol != tcell.ColorDefault {
						t.Errorf("%s (%d,%d) monochrome scrim emitted color fg=%v bg=%v", label, col, row, fg, bgCol)
					}
					if cells[row*w+col].Runes[0] == '░' {
						t.Errorf("%s (%d,%d) unexpected shadow block character", label, col, row)
					}
				} else if fg != rt.Palette.StatusMuted || bgCol != rt.Palette.CanvasBg {
					t.Errorf("%s (%d,%d) scrim style=(%v,%v), want (%v,%v)", label, col, row, fg, bgCol, rt.Palette.StatusMuted, rt.Palette.CanvasBg)
				}
			}

			checkDimmed(0, 0, "header")
			checkDimmed(0, 3, "tab-pill")
			checkDimmed(0, 4, "body-text")
			checkDimmed(0, 5, "colored-table-header")
			checkDimmed(0, 6, "colored-selected-row")
			checkDimmed(75, 8, "no-right-shadow")
			checkDimmed(27, 17, "no-bottom-shadow")
		})
	}
}

func TestOverlayFrame_ScrubsEmojiFromDimmedScrim(t *testing.T) {
	t.Cleanup(func() {
		_, _ = ResolveAndApplyTheme("dark", "truecolor")
	})

	ts, err := NewTestScreen(100, 24)
	if err != nil {
		t.Fatalf("NewTestScreen failed: %v", err)
	}
	defer ts.Close()

	bodyText := Icons.Factory + " " + Icons.TrafficLight + " " + Icons.Warning + " ┌⣿↑"
	bg := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(tview.NewTextView().SetText("HEADER_ROW"), 3, 0, false).
		AddItem(tview.NewTextView().SetText("TABS_ROW"), 1, 0, false).
		AddItem(tview.NewTextView().SetText(bodyText), 0, 1, false).
		AddItem(tview.NewTextView().SetText("FOOTER_ROW"), 3, 0, false)

	modalBox := NewModalBox(tview.NewTextView().SetText("INNER"), " "+Icons.Package+" Modal Title ")
	overlay := NewCenteredOverlayFrame(modalBox, 50, 10, 4, 3)

	pages := tview.NewPages()
	pages.AddPage("main", bg, true, true)
	pages.AddPage("modal", overlay, true, true)

	ts.Draw(pages)
	lines := ts.Lines()
	marginLine := lines[4]
	for _, unwanted := range []string{Icons.Factory, Icons.TrafficLight, Icons.Warning} {
		if strings.Contains(marginLine, unwanted) {
			t.Fatalf("expected emoji %q scrubbed from dimmed margin, got line %q", unwanted, marginLine)
		}
	}
	for _, kept := range []string{"┌", "⣿", "↑"} {
		if !strings.Contains(marginLine, kept) {
			t.Fatalf("expected dimmable symbol %q preserved in margin, got line %q", kept, marginLine)
		}
	}
	if !strings.Contains(ts.Text(), Icons.Package) {
		t.Fatalf("expected modal icon %q preserved inside modal title, got:\n%s", Icons.Package, ts.Text())
	}
}
