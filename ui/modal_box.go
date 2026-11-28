package ui

import (
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// ModalBox wraps modal content inside a solid titlebar, heavy side/bottom borders,
// and an inner horizontal breathing gutter styled with active theme tokens.
type ModalBox struct {
	*tview.Box
	content tview.Primitive
	title   string
}

// NewModalBox constructs a modal frame with a solid titlebar around content.
func NewModalBox(content tview.Primitive, title string) *ModalBox {
	m := &ModalBox{
		Box:     tview.NewBox(),
		content: content,
		title:   title,
	}
	m.Box.SetTitle(title)
	return m
}

// SetTitle updates the centered title rendered along the modal titlebar.
func (m *ModalBox) SetTitle(title string) *ModalBox {
	m.title = title
	m.Box.SetTitle(title)
	return m
}

// GetTitle returns the current modal title.
func (m *ModalBox) GetTitle() string {
	return m.title
}

// Draw renders an opaque canvas backdrop, closed heavy solid outer frame,
// an inset solid titlebar on row y+1, and the inner content with a 1-column
// horizontal breathing gutter.
func (m *ModalBox) Draw(screen tcell.Screen) {
	x, y, w, h := m.GetRect()
	if w <= 0 || h <= 0 {
		return
	}

	mono := IsMonochrome()
	pal := ActivePalette()

	bg := pal.CanvasBg
	borderFg := pal.BorderModal
	titleBg := pal.ModalTitleBg
	titleFg := pal.ModalTitleFg
	if mono {
		bg = tcell.ColorDefault
		borderFg = tcell.ColorDefault
		titleBg = tcell.ColorDefault
		titleFg = tcell.ColorDefault
	}

	bgStyle := tcell.StyleDefault.Background(bg)
	for row := y; row < y+h; row++ {
		for col := x; col < x+w; col++ {
			screen.SetContent(col, row, ' ', nil, bgStyle)
		}
	}

	if w >= 2 && h >= 2 {
		borderStyle := tcell.StyleDefault.Foreground(borderFg).Background(bg)
		if mono {
			borderStyle = borderStyle.Bold(true)
		}

		screen.SetContent(x, y, HeavyBorderTopLeft, nil, borderStyle)
		screen.SetContent(x+w-1, y, HeavyBorderTopRight, nil, borderStyle)
		screen.SetContent(x, y+h-1, HeavyBorderBottomLeft, nil, borderStyle)
		screen.SetContent(x+w-1, y+h-1, HeavyBorderBottomRight, nil, borderStyle)

		for col := x + 1; col < x+w-1; col++ {
			screen.SetContent(col, y, HeavyBorderHorizontal, nil, borderStyle)
			screen.SetContent(col, y+h-1, HeavyBorderHorizontal, nil, borderStyle)
		}
		for row := y + 1; row < y+h-1; row++ {
			screen.SetContent(x, row, HeavyBorderVertical, nil, borderStyle)
			screen.SetContent(x+w-1, row, HeavyBorderVertical, nil, borderStyle)
		}
	}

	if h >= 3 && w > 2 {
		titleRow := y + 1
		barX, barW := x+1, w-2
		if w > 4 {
			barX, barW = x+2, w-4
		}

		titleBarStyle := tcell.StyleDefault.Foreground(titleFg).Background(titleBg).Bold(true)
		hintStyle := tcell.StyleDefault.Foreground(titleFg).Background(titleBg)
		if mono {
			titleBarStyle = tcell.StyleDefault.Foreground(tcell.ColorDefault).Background(tcell.ColorDefault).Reverse(true).Bold(true)
			hintStyle = tcell.StyleDefault.Foreground(tcell.ColorDefault).Background(tcell.ColorDefault).Reverse(true)
		}
		for col := barX; col < barX+barW; col++ {
			screen.SetContent(col, titleRow, ' ', nil, titleBarStyle)
		}

		if m.title != "" && barW > 2 {
			tview.Print(screen, m.title, barX+1, titleRow, barW-2, tview.AlignCenter, titleFg)
			for col := barX + 1; col < barX+barW-1; col++ {
				mainc, combc, style, _ := screen.GetContent(col, titleRow)
				if mainc == 0 {
					continue
				}
				if mono {
					screen.SetContent(col, titleRow, mainc, combc, titleBarStyle)
				} else {
					_, _, attrs := style.Decompose()
					screen.SetContent(col, titleRow, mainc, combc, tcell.StyleDefault.Foreground(titleFg).Background(titleBg).Attributes(attrs).Bold(true))
				}
			}
		}

		const hint = "ESC close"
		if barW >= 44 {
			titleEnd := barX + 1 + (barW-2+tview.TaggedStringWidth(m.title))/2
			hintX := barX + barW - len(hint) - 1
			if hintX > titleEnd+2 {
				for i, r := range hint {
					screen.SetContent(hintX+i, titleRow, r, nil, hintStyle)
				}
			}
		}
	}

	if m.content != nil && w > 4 && h > 3 {
		m.content.SetRect(x+2, y+2, w-4, h-3)
		m.content.Draw(screen)
	} else if m.content != nil && w > 2 && h > 3 {
		m.content.SetRect(x+1, y+2, w-2, h-3)
		m.content.Draw(screen)
	}
}

// Focus delegates keyboard focus to the wrapped content primitive.
func (m *ModalBox) Focus(delegate func(p tview.Primitive)) {
	if m.content != nil {
		delegate(m.content)
		return
	}
	m.Box.Focus(delegate)
}

// HasFocus reports whether this modal box or its content currently holds focus.
func (m *ModalBox) HasFocus() bool {
	if m.content != nil && m.content.HasFocus() {
		return true
	}
	return m.Box.HasFocus()
}

// InputHandler wraps content input handling so SetInputCapture on the ModalBox runs.
func (m *ModalBox) InputHandler() func(event *tcell.EventKey, setFocus func(p tview.Primitive)) {
	return m.WrapInputHandler(func(event *tcell.EventKey, setFocus func(p tview.Primitive)) {
		if m.content != nil {
			if handler := m.content.InputHandler(); handler != nil {
				handler(event, setFocus)
			}
		}
	})
}

// MouseHandler forwards mouse events within bounds to the wrapped content primitive.
func (m *ModalBox) MouseHandler() func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
	return m.WrapMouseHandler(func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
		if !m.InRect(event.Position()) {
			return false, nil
		}
		if m.content != nil {
			if handler := m.content.MouseHandler(); handler != nil {
				return handler(action, event, setFocus)
			}
		}
		return false, nil
	})
}
