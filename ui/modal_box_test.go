package ui

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestModalBox_RendersElevatedTitlebarGutterAndBorders(t *testing.T) {
	t.Cleanup(func() {
		_, _ = ResolveAndApplyTheme("dark", "truecolor")
	})

	modes := []struct {
		theme string
		mode  string
		mono  bool
	}{
		{"dark", "truecolor", false},
		{"light", "truecolor", false},
		{"ansi", "16", false},
		{"monochrome", "none", true},
	}

	for _, tc := range modes {
		t.Run(tc.theme, func(t *testing.T) {
			rt, err := ResolveAndApplyTheme(tc.theme, tc.mode)
			if err != nil {
				t.Fatalf("ResolveAndApplyTheme(%q, %q) failed: %v", tc.theme, tc.mode, err)
			}

			inner := tview.NewTextView().SetText("modal body")
			mb := NewModalBox(inner, " Pods > pod-1 > [::b]app[::] ")

			ts, err := NewTestScreen(60, 10)
			if err != nil {
				t.Fatalf("NewTestScreen failed: %v", err)
			}
			defer ts.Close()

			ts.Draw(mb)

			lines := ts.Lines()
			if len(lines) < 10 {
				t.Fatalf("expected 10 rendered lines, got %d", len(lines))
			}

			// Row 0 is a closed heavy outer border; row 1 has heavy side walls + gutter + inset titlebar;
			// row 2..8 has heavy side walls + gutter + content; row 9 is heavy bottom border.
			top := []rune(lines[0])
			row1 := []rune(lines[1])
			row2 := []rune(lines[2])
			bottom := []rune(lines[9])
			if top[0] != HeavyBorderTopLeft || top[len(top)-1] != HeavyBorderTopRight || top[1] != HeavyBorderHorizontal {
				t.Fatalf("expected closed heavy solid top border, got %q", lines[0])
			}
			if row1[0] != HeavyBorderVertical || row1[len(row1)-1] != HeavyBorderVertical {
				t.Fatalf("expected heavy solid vertical walls on titlebar row, got %q", lines[1])
			}
			if row1[1] != ' ' || row1[len(row1)-2] != ' ' {
				t.Fatalf("expected 1-column gutter around inset titlebar, got %q", lines[1])
			}
			if row2[0] != HeavyBorderVertical || row2[len(row2)-1] != HeavyBorderVertical {
				t.Fatalf("expected heavy solid vertical walls on body row, got %q", lines[2])
			}
			if row2[1] != ' ' || row2[len(row2)-2] != ' ' {
				t.Fatalf("expected 1-column inner horizontal breathing gutter on body row, got %q", lines[2])
			}
			bodyByteIdx := strings.Index(lines[2], "modal body")
			if bodyByteIdx < 0 || utf8.RuneCountInString(lines[2][:bodyByteIdx]) != 2 {
				t.Fatalf("expected inner content indented at col 2 on row 2, got %q", lines[2])
			}
			if bottom[0] != HeavyBorderBottomLeft || bottom[len(bottom)-1] != HeavyBorderBottomRight || bottom[1] != HeavyBorderHorizontal {
				t.Fatalf("expected heavy solid bottom border, got %q", lines[9])
			}

			text := ts.Text()
			if !strings.Contains(lines[1], "Pods > pod-1 > app") {
				t.Fatalf("expected centered modal title on row 1 titlebar, got %q", lines[1])
			}
			if !strings.Contains(lines[1], "ESC close") {
				t.Fatalf("expected right-aligned ESC close hint on row 1 titlebar, got %q", lines[1])
			}
			if strings.Contains(text, "[::b]") || strings.Contains(text, "[::]") {
				t.Fatalf("unexpected raw markup tags leaked into modal title:\n%s", text)
			}
			if !strings.Contains(text, "modal body") {
				t.Fatalf("expected wrapped inner content in output:\n%s", text)
			}

			cells, w, _ := ts.Screen().GetContents()
			topFg, topBg, topAttrs := cells[0].Style.Decompose()
			barFg, barBg, barAttrs := cells[w+2].Style.Decompose()
			sideFg, sideBg, sideAttrs := cells[2*w].Style.Decompose()
			titleByteIdx := strings.Index(lines[1], "Pods")
			if titleByteIdx < 0 {
				t.Fatalf("title not found on row 1 %q", lines[1])
			}
			titleCol := utf8.RuneCountInString(lines[1][:titleByteIdx])
			titleFg, titleBg, titleAttrs := cells[w+titleCol].Style.Decompose()

			if tc.mono {
				if topFg != tcell.ColorDefault || topBg != tcell.ColorDefault || topAttrs&tcell.AttrBold == 0 {
					t.Errorf("monochrome top border style fg=%v bg=%v attrs=%v, want ColorDefault+Bold", topFg, topBg, topAttrs)
				}
				if barFg != tcell.ColorDefault || barBg != tcell.ColorDefault || barAttrs&(tcell.AttrReverse|tcell.AttrBold) != (tcell.AttrReverse|tcell.AttrBold) {
					t.Errorf("monochrome titlebar style fg=%v bg=%v attrs=%v, want ColorDefault+Reverse|Bold", barFg, barBg, barAttrs)
				}
				if titleFg != tcell.ColorDefault || titleBg != tcell.ColorDefault || titleAttrs&(tcell.AttrReverse|tcell.AttrBold) != (tcell.AttrReverse|tcell.AttrBold) {
					t.Errorf("monochrome title style fg=%v bg=%v attrs=%v, want ColorDefault+Reverse|Bold", titleFg, titleBg, titleAttrs)
				}
				if sideFg != tcell.ColorDefault || sideBg != tcell.ColorDefault || sideAttrs&tcell.AttrBold == 0 {
					t.Errorf("monochrome side border style fg=%v bg=%v attrs=%v, want ColorDefault+Bold", sideFg, sideBg, sideAttrs)
				}
			} else {
				if topFg != rt.Palette.BorderModal || topBg != rt.Palette.CanvasBg {
					t.Errorf("top border style=(%v,%v), want (%v,%v)", topFg, topBg, rt.Palette.BorderModal, rt.Palette.CanvasBg)
				}
				if barFg != rt.Palette.ModalTitleFg || barBg != rt.Palette.ModalTitleBg || barAttrs&tcell.AttrBold == 0 {
					t.Errorf("color titlebar style=(%v,%v,%v), want (%v,%v,Bold)", barFg, barBg, barAttrs, rt.Palette.ModalTitleFg, rt.Palette.ModalTitleBg)
				}
				if titleFg != rt.Palette.ModalTitleFg || titleBg != rt.Palette.ModalTitleBg || titleAttrs&tcell.AttrBold == 0 {
					t.Errorf("color title style=(%v,%v,%v), want (%v,%v,Bold)", titleFg, titleBg, titleAttrs, rt.Palette.ModalTitleFg, rt.Palette.ModalTitleBg)
				}
				if sideFg != rt.Palette.BorderModal || sideFg != rt.Palette.Accent {
					t.Errorf("side border fg = %v, want BorderModal/Accent (%v)", sideFg, rt.Palette.BorderModal)
				}
				if sideBg != rt.Palette.CanvasBg {
					t.Errorf("side border bg = %v, want CanvasBg (%v)", sideBg, rt.Palette.CanvasBg)
				}
			}
		})
	}
}

func TestModalBox_FocusAndInputCaptureForwarding(t *testing.T) {
	inner := tview.NewTextView().SetText("hello")
	mb := NewModalBox(inner, " Test ")

	var focused tview.Primitive
	mb.Focus(func(p tview.Primitive) {
		focused = p
	})
	if focused != inner {
		t.Fatalf("expected Focus to delegate to inner content, got %v", focused)
	}

	intercepted := false
	mb.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyEscape {
			intercepted = true
			return nil
		}
		return ev
	})
	if h := mb.InputHandler(); h != nil {
		h(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone), nil)
	}
	if !intercepted {
		t.Fatal("expected SetInputCapture on ModalBox to intercept Escape key")
	}
}
