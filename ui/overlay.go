package ui

import (
	"slices"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// OverlayFrame positions a modal child above existing page chrome, dimming the
// top header, tab strip, and body area outside the modal while keeping only the
// bottom footer in normal display.
type OverlayFrame struct {
	*tview.Box
	content                  tview.Primitive
	top, bottom, left, right int
	fixedWidth, fixedHeight  int
}

// NewOverlayFrame wraps content inside margin-based bounds over the body area.
func NewOverlayFrame(content tview.Primitive, top, bottom, left, right int) *OverlayFrame {
	return &OverlayFrame{
		Box:     tview.NewBox(),
		content: content,
		top:     top,
		bottom:  bottom,
		left:    left,
		right:   right,
	}
}

// NewCenteredOverlayFrame wraps fixed-size content centered inside the body area
// between top and bottom chrome rows.
func NewCenteredOverlayFrame(content tview.Primitive, width, height, top, bottom int) *OverlayFrame {
	return &OverlayFrame{
		Box:         tview.NewBox(),
		content:     content,
		top:         top,
		bottom:      bottom,
		fixedWidth:  width,
		fixedHeight: height,
	}
}

// SetContent replaces the primitive rendered inside the overlay frame.
func (f *OverlayFrame) SetContent(content tview.Primitive) {
	f.content = content
}

func (f *OverlayFrame) effectiveVerticalMargins(rh int) (top, bottom int) {
	top, bottom = f.top, f.bottom
	if f.fixedWidth > 0 || f.fixedHeight > 0 {
		if rh < top+bottom+10 {
			return 0, 0
		}
		return top, bottom
	}
	if rh < top+bottom+12 {
		return 0, 0
	}
	return top, bottom
}

// innerBounds computes the child rectangle, collapsing margins when the terminal is very small.
func (f *OverlayFrame) innerBounds() (x, y, w, h int) {
	rx, ry, rw, rh := f.GetRect()
	t, b := f.effectiveVerticalMargins(rh)
	if f.fixedWidth > 0 || f.fixedHeight > 0 {
		availTop := ry + t
		availH := max(rh-t-b, 0)
		availW := rw
		if rw >= 44 {
			availW = rw - 4
		}
		iw := availW
		if f.fixedWidth > 0 && f.fixedWidth < iw {
			iw = f.fixedWidth
		}
		ih := availH
		if f.fixedHeight > 0 && f.fixedHeight < ih {
			ih = f.fixedHeight
		}
		return rx + (rw-iw)/2, availTop + (availH-ih)/2, iw, ih
	}

	l, r := f.left, f.right
	if rw < l+r+40 {
		l, r = 0, 0
	}
	return rx + l, ry + t, max(rw-l-r, 0), max(rh-t-b, 0)
}

// Draw dims everything above the bottom footer (header, tab strip, and body)
// outside the modal bounds while keeping the bottom footer normal, then draws
// the modal on top.
func (f *OverlayFrame) Draw(screen tcell.Screen) {
	if f.content == nil {
		return
	}
	rx, ry, rw, rh := f.GetRect()
	ix, iy, iw, ih := f.innerBounds()
	if iw <= 0 || ih <= 0 {
		return
	}

	_, vb := f.effectiveVerticalMargins(rh)
	scrimBottom := ry + rh - vb
	if scrimBottom <= ry {
		scrimBottom = ry + rh
	}

	mono := IsMonochrome()
	pal := ActivePalette()
	dimStyle := tcell.StyleDefault.Foreground(pal.StatusMuted).Background(pal.CanvasBg).Dim(true)
	if mono {
		dimStyle = tcell.StyleDefault.Foreground(tcell.ColorDefault).Background(tcell.ColorDefault).Dim(true)
	}

	for row := ry; row < scrimBottom; row++ {
		for col := rx; col < rx+rw; col++ {
			if col >= ix && col < ix+iw && row >= iy && row < iy+ih {
				continue
			}
			mainc, combc, _, width := screen.GetContent(col, row)
			if mainc == 0 {
				continue
			}
			if isScrimScrubbedEmoji(mainc, combc) {
				span := max(width, 1)
				for off := 0; off < span && col+off < rx+rw; off++ {
					cx := col + off
					if cx >= ix && cx < ix+iw && row >= iy && row < iy+ih {
						break
					}
					screen.SetContent(cx, row, ' ', nil, dimStyle)
				}
				continue
			}
			screen.SetContent(col, row, mainc, combc, dimStyle)
		}
	}

	f.content.SetRect(ix, iy, iw, ih)
	f.content.Draw(screen)
}

func isScrimScrubbedEmoji(mainc rune, combc []rune) bool {
	if slices.Contains(combc, '\uFE0F') {
		return true
	}
	return (mainc >= 0x1F000 && mainc <= 0x1FAFF) ||
		(mainc >= 0x2600 && mainc <= 0x27BF) ||
		(mainc >= 0x23E9 && mainc <= 0x23FA) ||
		mainc == 0x24C2
}

// Focus delegates focus to the wrapped content primitive.
func (f *OverlayFrame) Focus(delegate func(p tview.Primitive)) {
	if f.content != nil {
		delegate(f.content)
		return
	}
	f.Box.Focus(delegate)
}

// Blur delegates blur to the wrapped content primitive.
func (f *OverlayFrame) Blur() {
	if f.content != nil {
		f.content.Blur()
	}
	f.Box.Blur()
}

// HasFocus reports whether the wrapped content primitive has focus.
func (f *OverlayFrame) HasFocus() bool {
	if f.content != nil && f.content.HasFocus() {
		return true
	}
	return f.Box.HasFocus()
}

// InputHandler delegates keyboard input to the wrapped content primitive.
func (f *OverlayFrame) InputHandler() func(event *tcell.EventKey, setFocus func(p tview.Primitive)) {
	return f.WrapInputHandler(func(event *tcell.EventKey, setFocus func(p tview.Primitive)) {
		if f.content != nil {
			if handler := f.content.InputHandler(); handler != nil {
				handler(event, setFocus)
			}
		}
	})
}

// MouseHandler delegates mouse events inside the overlay to the wrapped content primitive.
func (f *OverlayFrame) MouseHandler() func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
	return f.WrapMouseHandler(func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
		if !f.InRect(event.Position()) {
			return false, nil
		}
		if f.content != nil {
			if handler := f.content.MouseHandler(); handler != nil {
				return handler(action, event, setFocus)
			}
		}
		return false, nil
	})
}
