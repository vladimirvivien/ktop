package bt

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
)

// ToastLevel controls the semantic accent of a toast banner.
type ToastLevel uint8

const (
	ToastInfo ToastLevel = iota
	ToastSuccess
	ToastWarning
	ToastError
)

// ToastOpts configures a non-blocking toast notification overlaid on the workspace.
type ToastOpts struct {
	Level      ToastLevel
	Title      string
	Message    string
	Hint       string
	Persistent bool
}

// CompositeToast overlays a compact toast banner in the top-right corner of base
// without dimming the underlying telemetry workspace.
func CompositeToast(theme Theme, base string, opts ToastOpts, width, height int) string {
	if width < 24 || height < 6 || strings.TrimSpace(opts.Message) == "" {
		return base
	}

	toastW := min(max(32, width/3), min(58, width-4))
	bg, glyph := toastStyleFor(theme, opts.Level)

	title := opts.Title
	if title == "" {
		switch opts.Level {
		case ToastSuccess:
			title = "Connected"
		case ToastWarning:
			title = "Warning"
		case ToastError:
			title = "Error"
		default:
			title = "Status"
		}
	}

	var lines []string
	lines = append(lines, glyph+" "+opts.Message)
	if opts.Hint != "" {
		lines = append(lines, opts.Hint)
	}

	innerW := max(10, toastW-4)
	formatted := make([]string, 0, len(lines))
	for _, l := range lines {
		formatted = append(formatted, FitLine(l, innerW))
	}

	boxStyle := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Padding(0, 1).
		Width(toastW)

	if theme.Monochrome {
		boxStyle = boxStyle.Reverse(true).Bold(true)
	} else {
		boxStyle = boxStyle.
			Background(bg).
			Foreground(theme.ToastFg).
			BorderForeground(theme.BorderFocus)
	}

	body := title + "\n" + strings.Join(formatted, "\n")
	toast := boxStyle.Render(body)

	tw := lipgloss.Width(toast)
	x := max(0, width-tw-2)
	y := 1

	comp := lipgloss.NewCompositor(
		lipgloss.NewLayer(base).X(0).Y(0).Z(0),
		lipgloss.NewLayer(toast).X(x).Y(y).Z(2),
	)
	canvas := lipgloss.NewCanvas(width, height)
	return canvas.Compose(comp).Render()
}

func toastStyleFor(theme Theme, level ToastLevel) (color.Color, string) {
	switch level {
	case ToastSuccess:
		return theme.ToastSuccessBg, "●"
	case ToastWarning:
		return theme.ToastWarnBg, "▲"
	case ToastError:
		return theme.ToastErrorBg, "✕"
	default:
		return theme.ToastInfoBg, "ℹ"
	}
}
