package bt

import (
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
	Level      ToastLevel
	Title      string
	Message    string
	Hint       string
	Persistent bool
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

	toastW := min(max(40, width*46/100), min(64, width-4))
	accent, glyph := toastAccentFor(theme, opts.Level)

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
	bodyLines := []string{
		"",
		"  " + theme.StyleFG(accent).Bold(true).Render(glyph) + " " + theme.StyleFG(theme.Text).Bold(true).Render(opts.Message),
	}
	if opts.Hint != "" {
		bodyLines = append(bodyLines, "", "  "+theme.StyleFG(theme.Muted).Render(opts.Hint))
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
