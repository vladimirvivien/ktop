package bt

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// YAMLView is a scrollable, searchable, syntax-highlighted YAML viewer component.
type YAMLView struct {
	raw        string
	lines      []string
	scroll     int
	searching  bool
	search     string
	matchLines []int
	matchIdx   int
}

// NewYAMLView constructs a YAMLView pre-loaded with yamlText.
func NewYAMLView(yamlText string) *YAMLView {
	v := &YAMLView{}
	v.SetContent(yamlText)
	return v
}

// SetContent replaces the displayed YAML document and resets scroll/search matches.
func (v *YAMLView) SetContent(yamlText string) {
	if v.raw == yamlText && len(v.lines) > 0 {
		return
	}
	v.raw = yamlText
	trimmed := strings.TrimRight(yamlText, "\n")
	if trimmed == "" {
		v.lines = nil
	} else {
		v.lines = strings.Split(trimmed, "\n")
	}
	v.scroll = 0
	v.rebuildMatches()
}

// Content returns the raw YAML text for clipboard copy.
func (v *YAMLView) Content() string {
	return v.raw
}

// IsSearching reports whether the inline '/' search bar is actively capturing input.
func (v *YAMLView) IsSearching() bool {
	return v.searching
}

// HandleKey processes scrolling and '/' search navigation. Returns handled=true if consumed.
func (v *YAMLView) HandleKey(msg tea.KeyPressMsg, viewH int) bool {
	if v.searching {
		switch msg.String() {
		case "esc":
			v.searching = false
			v.search = ""
			v.rebuildMatches()
			return true
		case "enter":
			v.searching = false
			v.jumpToMatch(0)
			return true
		case "backspace":
			if len(v.search) > 0 {
				r := []rune(v.search)
				v.search = string(r[:len(r)-1])
				v.rebuildMatches()
			}
			return true
		default:
			if msg.Text != "" {
				v.search += msg.Text
				v.rebuildMatches()
				return true
			}
		}
		return true
	}

	pageStep := max(4, viewH-2)
	switch msg.String() {
	case "up", "k":
		v.ScrollBy(-1, viewH)
		return true
	case "down", "j":
		v.ScrollBy(1, viewH)
		return true
	case "pgup", "ctrl+u":
		v.ScrollBy(-pageStep, viewH)
		return true
	case "pgdown", "ctrl+d":
		v.ScrollBy(pageStep, viewH)
		return true
	case "home", "g":
		v.scroll = 0
		return true
	case "end", "G":
		v.scroll = max(0, len(v.lines)-max(1, viewH))
		return true
	case "/":
		v.searching = true
		return true
	case "n":
		if len(v.matchLines) > 0 {
			v.jumpToMatch((v.matchIdx + 1) % len(v.matchLines))
			return true
		}
	case "N":
		if len(v.matchLines) > 0 {
			v.jumpToMatch((v.matchIdx - 1 + len(v.matchLines)) % len(v.matchLines))
			return true
		}
	case "esc":
		if v.search != "" {
			v.search = ""
			v.rebuildMatches()
			return true
		}
	}
	return false
}

// ScrollBy adjusts the vertical scroll offset by delta lines.
func (v *YAMLView) ScrollBy(delta, viewH int) {
	v.scroll += delta
	if v.scroll < 0 {
		v.scroll = 0
	}
	maxOff := max(0, len(v.lines)-max(1, viewH))
	if v.scroll > maxOff {
		v.scroll = maxOff
	}
}

func (v *YAMLView) rebuildMatches() {
	v.matchLines = nil
	v.matchIdx = 0
	q := strings.ToLower(strings.TrimSpace(v.search))
	if q == "" {
		return
	}
	for i, line := range v.lines {
		if strings.Contains(strings.ToLower(line), q) {
			v.matchLines = append(v.matchLines, i)
		}
	}
}

func (v *YAMLView) jumpToMatch(idx int) {
	if len(v.matchLines) == 0 {
		return
	}
	v.matchIdx = idx
	v.scroll = max(0, v.matchLines[idx]-2)
}

// View renders the syntax-highlighted YAML lines clamped to width x height.
func (v *YAMLView) View(theme Theme, width, height int) string {
	w := max(width, 16)
	h := max(height, 2)

	var out []string
	bodyH := h
	if v.searching || v.search != "" {
		cursor := ""
		if v.searching {
			cursor = "█"
		}
		matchInfo := fmt.Sprintf(" (%d matches · n/N next · esc clear)", len(v.matchLines))
		bar := theme.StyleFG(theme.Accent).Bold(true).Render(" / ") +
			theme.StyleFG(theme.Text).Render(v.search+cursor) +
			theme.StyleFG(theme.Muted).Render(matchInfo)
		out = append(out, FitLine(bar, w))
		bodyH = max(1, h-1)
	}

	if len(v.lines) == 0 {
		out = append(out, FitLine(" "+theme.StyleFG(theme.Muted).Render("No YAML available"), w))
		for len(out) < h {
			out = append(out, strings.Repeat(" ", w))
		}
		return strings.Join(out, "\n")
	}

	maxOff := max(0, len(v.lines)-bodyH)
	if v.scroll > maxOff {
		v.scroll = maxOff
	}
	end := min(len(v.lines), v.scroll+bodyH)
	q := strings.ToLower(strings.TrimSpace(v.search))

	for i := v.scroll; i < end; i++ {
		line := v.lines[i]
		rendered := " " + HighlightYAMLLine(theme, line)
		if q != "" && strings.Contains(strings.ToLower(line), q) {
			if theme.Monochrome {
				rendered = lipgloss.NewStyle().Reverse(true).Render(FitLine(" "+line, w))
			} else {
				rendered = lipgloss.NewStyle().Background(theme.SelectBg).Render(FitLine(rendered, w))
			}
		} else {
			rendered = FitLine(rendered, w)
		}
		out = append(out, rendered)
	}

	for len(out) < h {
		out = append(out, strings.Repeat(" ", w))
	}
	return strings.Join(out, "\n")
}

// HighlightYAMLLine applies lightweight syntax highlighting to one YAML line.
func HighlightYAMLLine(theme Theme, line string) string {
	if theme.Monochrome {
		return line
	}
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "#") {
		return theme.StyleFG(theme.Subtle).Render(line)
	}
	idx := strings.Index(line, ":")
	if idx < 0 {
		return theme.StyleFG(theme.Text).Render(line)
	}
	keyPart := line[:idx+1]
	valPart := line[idx+1:]
	valTrim := strings.TrimSpace(valPart)

	valStyle := theme.StyleFG(theme.Text)
	switch {
	case valTrim == "true" || valTrim == "false" || valTrim == "null":
		valStyle = theme.StyleFG(theme.Warn)
	case strings.HasPrefix(valTrim, "\"") || strings.HasPrefix(valTrim, "'"):
		valStyle = theme.StyleFG(theme.OK)
	case valTrim == "<redacted>":
		valStyle = theme.StyleFG(theme.Crit).Bold(true)
	}
	return theme.StyleFG(theme.Accent).Render(keyPart) + valStyle.Render(valPart)
}
