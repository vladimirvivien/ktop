package bt

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// DefaultMaxLogLines caps buffered container log lines to bound memory under high-volume pods.
const DefaultMaxLogLines = 5000

// LogView is a ring-buffered, followable, filterable container log viewport.
type LogView struct {
	maxLines int
	lines    []string
	filtered []string

	follow    bool
	wrap      bool
	scroll    int
	filtering bool
	filter    string
	status    string
}

// NewLogView constructs a LogView with follow mode enabled and maxLines capacity.
func NewLogView(maxLines int) *LogView {
	if maxLines <= 0 {
		maxLines = DefaultMaxLogLines
	}
	return &LogView{
		maxLines: maxLines,
		lines:    make([]string, 0, min(maxLines, 256)),
		follow:   true,
	}
}

// AppendLines adds a batch of log lines, enforcing the ring-buffer cap.
func (lv *LogView) AppendLines(batch []string) {
	if len(batch) == 0 {
		return
	}
	lv.lines = append(lv.lines, batch...)
	if len(lv.lines) > lv.maxLines {
		drop := len(lv.lines) - lv.maxLines
		copy(lv.lines, lv.lines[drop:])
		lv.lines = lv.lines[:lv.maxLines]
	}
	lv.rebuildFiltered()
}

// Clear resets the log buffer.
func (lv *LogView) Clear() {
	lv.lines = lv.lines[:0]
	lv.filtered = nil
	lv.scroll = 0
}

// SetStatus sets an optional status/error message shown in the log header bar.
func (lv *LogView) SetStatus(s string) {
	lv.status = s
}

// Follow reports whether auto-follow tailing is active.
func (lv *LogView) Follow() bool {
	return lv.follow
}

// Wrap reports whether soft line wrapping is enabled.
func (lv *LogView) Wrap() bool {
	return lv.wrap
}

// IsFiltering reports whether the inline '/' log filter is capturing input.
func (lv *LogView) IsFiltering() bool {
	return lv.filtering
}

// LineCount returns filtered and total buffered line counts.
func (lv *LogView) LineCount() (visible, total int) {
	return len(lv.filtered), len(lv.lines)
}

// VisibleText returns all filtered lines joined with newlines for clipboard copy.
func (lv *LogView) VisibleText() string {
	return strings.Join(lv.filtered, "\n")
}

func (lv *LogView) rebuildFiltered() {
	q := strings.ToLower(strings.TrimSpace(lv.filter))
	if q == "" {
		lv.filtered = lv.lines
		return
	}
	out := make([]string, 0, len(lv.lines))
	for _, l := range lv.lines {
		if strings.Contains(strings.ToLower(l), q) {
			out = append(out, l)
		}
	}
	lv.filtered = out
}

// HandleKey handles log scrolling, follow ('f'), wrap ('w'), '/' filter, and 'c' clear.
func (lv *LogView) HandleKey(msg tea.KeyPressMsg, viewH int) bool {
	if lv.filtering {
		switch msg.String() {
		case "esc":
			lv.filtering = false
			lv.filter = ""
			lv.rebuildFiltered()
			return true
		case "enter":
			lv.filtering = false
			return true
		case "backspace":
			if len(lv.filter) > 0 {
				r := []rune(lv.filter)
				lv.filter = string(r[:len(r)-1])
				lv.rebuildFiltered()
			}
			return true
		default:
			if msg.Text != "" {
				lv.filter += msg.Text
				lv.rebuildFiltered()
				return true
			}
		}
		return true
	}

	pageStep := max(4, viewH-2)
	switch msg.String() {
	case "f":
		lv.follow = !lv.follow
		return true
	case "w":
		lv.wrap = !lv.wrap
		return true
	case "c":
		lv.Clear()
		return true
	case "/":
		lv.filtering = true
		return true
	case "esc":
		if lv.filter != "" {
			lv.filter = ""
			lv.rebuildFiltered()
			return true
		}
	case "up", "k":
		lv.ScrollBy(-1, viewH)
		return true
	case "down", "j":
		lv.ScrollBy(1, viewH)
		return true
	case "pgup", "ctrl+u":
		lv.ScrollBy(-pageStep, viewH)
		return true
	case "pgdown", "ctrl+d":
		lv.ScrollBy(pageStep, viewH)
		return true
	case "home", "g":
		lv.follow = false
		lv.scroll = 0
		return true
	case "end", "G":
		lv.follow = true
		return true
	}
	return false
}

// ScrollBy adjusts the log scroll position and automatically pauses follow when scrolling up.
func (lv *LogView) ScrollBy(delta, viewH int) {
	if delta < 0 {
		lv.follow = false
	}
	lv.scroll += delta
	if lv.scroll < 0 {
		lv.scroll = 0
	}
	maxOff := max(0, len(lv.filtered)-max(1, viewH))
	if lv.scroll >= maxOff {
		lv.scroll = maxOff
		if delta > 0 {
			lv.follow = true
		}
	}
}

// View renders the log status bar and scrollable viewport into width x height.
func (lv *LogView) View(theme Theme, width, height int) string {
	w := max(width, 16)
	h := max(height, 3)

	followBadge := theme.StyleFG(theme.OK).Render("● follow")
	if !lv.follow {
		followBadge = theme.StyleFG(theme.Warn).Render("⏸ paused")
	}
	wrapBadge := "wrap:off"
	if lv.wrap {
		wrapBadge = "wrap:on"
	}

	bar := fmt.Sprintf(" %s · %s · %d/%d lines",
		followBadge,
		theme.StyleFG(theme.Muted).Render(wrapBadge),
		len(lv.filtered), len(lv.lines),
	)
	if lv.status != "" {
		bar += " · " + theme.StyleFG(theme.Accent).Render(lv.status)
	}
	if lv.filtering || lv.filter != "" {
		cursor := ""
		if lv.filtering {
			cursor = "█"
		}
		bar += " · " + theme.StyleFG(theme.Accent).Bold(true).Render("/") + theme.StyleFG(theme.Text).Render(lv.filter+cursor)
	}

	out := []string{FitLine(bar, w)}
	bodyH := max(1, h-1)

	display := lv.expandLines(w - 2)
	if len(display) == 0 {
		emptyMsg := "Waiting for log output..."
		if lv.filter != "" {
			emptyMsg = fmt.Sprintf("No log lines matching %q", lv.filter)
		}
		out = append(out, FitLine(" "+theme.StyleFG(theme.Muted).Render(emptyMsg), w))
		for len(out) < h {
			out = append(out, strings.Repeat(" ", w))
		}
		return strings.Join(out, "\n")
	}

	maxOff := max(0, len(display)-bodyH)
	if lv.follow || lv.scroll > maxOff {
		lv.scroll = maxOff
	}
	end := min(len(display), lv.scroll+bodyH)
	for i := lv.scroll; i < end; i++ {
		out = append(out, FitLine(" "+styleLogLine(theme, display[i]), w))
	}
	for len(out) < h {
		out = append(out, strings.Repeat(" ", w))
	}
	return strings.Join(out, "\n")
}

func (lv *LogView) expandLines(maxW int) []string {
	if !lv.wrap || maxW <= 8 {
		return lv.filtered
	}
	var wrapped []string
	for _, line := range lv.filtered {
		r := []rune(line)
		if len(r) <= maxW {
			wrapped = append(wrapped, line)
			continue
		}
		for len(r) > maxW {
			wrapped = append(wrapped, string(r[:maxW]))
			r = r[maxW:]
		}
		if len(r) > 0 {
			wrapped = append(wrapped, string(r))
		}
	}
	return wrapped
}

func styleLogLine(theme Theme, line string) string {
	if theme.Monochrome {
		return line
	}
	upper := strings.ToUpper(line)
	switch {
	case strings.Contains(upper, "ERROR") || strings.Contains(upper, "FATAL") || strings.Contains(upper, "PANIC"):
		return theme.StyleFG(theme.Crit).Render(line)
	case strings.Contains(upper, "WARN"):
		return theme.StyleFG(theme.Warn).Render(line)
	default:
		return theme.StyleFG(theme.Text).Render(line)
	}
}
