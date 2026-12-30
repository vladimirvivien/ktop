package bt

import (
	"fmt"
	"image/color"
	"strings"
)

// ToastLevel controls the semantic accent of a toast modal.
type ToastLevel uint8

const (
	ToastInfo ToastLevel = iota
	ToastSuccess
	ToastWarning
	ToastError
)

// ToastOpts configures a centered toast overlay modal.
type ToastOpts struct {
	Level        ToastLevel
	Title        string
	Message      string
	Hint         string
	Spinner      string  // optional animated spinner glyph rendered instead of static level icon
	ShowProgress bool    // optional progress bar rendered under Message (e.g. --prefill)
	Progress     float64 // 0.0..1.0 progress ratio when ShowProgress is true
	Persistent   bool
}

// IsBlocking reports whether this toast requires explicit dismissal (warning,
// error, or persistent alert) rather than auto-dismissing on any key or timeout.
func (o ToastOpts) IsBlocking() bool {
	return o.Persistent || o.Level == ToastWarning || o.Level == ToastError
}

// CompositeToast renders a centered, dimmed overlay modal (matching the visual
// style of detail/help modals) to draw clear user attention.
func CompositeToast(theme Theme, base string, opts ToastOpts, width, height int) string {
	if width < 24 || height < 8 || strings.TrimSpace(opts.Message) == "" {
		return base
	}

	toastW := min(max(44, width*48/100), min(68, width-4))
	accent, glyph := toastAccentFor(theme, opts.Level)
	if opts.Spinner != "" {
		glyph = opts.Spinner
	}

	title := opts.Title
	if title == "" {
		switch opts.Level {
		case ToastSuccess:
			title = "Success"
		case ToastWarning:
			title = "Warning"
		case ToastError:
			title = "Error"
		default:
			title = "Notice"
		}
	}

	innerW := max(16, toastW-2)
	msgAvail := max(12, innerW-4) // 2 leading spaces + glyph + space
	wrapped := wrapToastText(opts.Message, msgAvail)
	bodyLines := []string{""}
	for i, line := range wrapped {
		prefix := "    "
		if i == 0 {
			prefix = "  " + theme.StyleFG(accent).Bold(true).Render(glyph) + " "
		}
		bodyLines = append(bodyLines, prefix+theme.StyleFG(theme.Text).Bold(i == 0).Render(line))
	}
	if opts.ShowProgress {
		ratio := opts.Progress
		if ratio < 0 {
			ratio = 0
		}
		if ratio > 1 {
			ratio = 1
		}
		barW := max(10, min(36, innerW-12))
		bodyLines = append(bodyLines, "",
			"  "+RenderMeter(theme, ratio, barW, false, accent)+
				" "+theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%3.0f%%", ratio*100)),
		)
	}
	if opts.Hint != "" {
		bodyLines = append(bodyLines, "")
		for _, hl := range wrapToastText(opts.Hint, max(12, innerW-2)) {
			bodyLines = append(bodyLines, "  "+theme.StyleFG(theme.Muted).Render(hl))
		}
	}
	bodyLines = append(bodyLines, "")

	// Ensure lines never exceed inner width.
	for i, l := range bodyLines {
		bodyLines[i] = FitLine(l, innerW)
	}

	toastH := min(len(bodyLines)+2, max(6, height-4))
	modalTheme := theme
	if !theme.Monochrome {
		modalTheme.BorderFocus = accent
		modalTheme.TitleFocus = accent
	}

	panel := RenderPanel(modalTheme, PanelOpts{
		Title:      title,
		RightTitle: "✕",
		Width:      toastW,
		Height:     toastH,
		Focused:    true,
	}, strings.Join(bodyLines, "\n"))

	return CompositeModal(theme, base, panel, width, height)
}

func wrapToastText(text string, maxW int) []string {
	text = strings.TrimSpace(text)
	if text == "" || maxW <= 0 {
		return nil
	}
	words := strings.Fields(text)
	if len(words) == 0 {
		return nil
	}
	var lines []string
	cur := words[0]
	for _, w := range words[1:] {
		if len([]rune(cur))+1+len([]rune(w)) <= maxW {
			cur += " " + w
		} else {
			lines = append(lines, cur)
			cur = w
		}
	}
	lines = append(lines, cur)
	return lines
}

func toastAccentFor(theme Theme, level ToastLevel) (color.Color, string) {
	switch level {
	case ToastSuccess:
		return theme.OK, "●"
	case ToastWarning:
		return theme.Warn, "▲"
	case ToastError:
		return theme.Crit, "✕"
	default:
		return theme.Accent, "ℹ"
	}
}
