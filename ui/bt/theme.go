package bt

import (
	"image/color"
	"math"
	"strings"

	"charm.land/lipgloss/v2"
	itheme "github.com/vladimirvivien/ktop/internal/theme"
)

// ThemeName identifies a supported Bubble Tea UI theme preset.
type ThemeName string

const (
	ThemeAuto       ThemeName = "auto"
	ThemeDark       ThemeName = "dark"
	ThemeLight      ThemeName = "light"
	ThemeANSI       ThemeName = "ansi"
	ThemeMonochrome ThemeName = "monochrome"
)

// Theme holds semantic Lip Gloss v2 colors derived from internal/theme tokens.
type Theme struct {
	Name       ThemeName
	Mode       itheme.ColorMode
	IsDark     bool
	Monochrome bool

	Border      color.Color
	BorderFocus color.Color
	Title       color.Color
	TitleFocus  color.Color
	Text        color.Color
	Muted       color.Color
	Subtle      color.Color
	Track       color.Color

	Accent color.Color
	OK     color.Color
	Warn   color.Color
	Crit   color.Color

	PillActiveBg color.Color
	PillActiveFg color.Color
	KeyCapBg     color.Color
	KeyCapFg     color.Color
	SelectBg     color.Color
	SelectFg     color.Color
	ModalBg      color.Color

	ToastInfoBg    color.Color
	ToastSuccessBg color.Color
	ToastWarnBg    color.Color
	ToastErrorBg   color.Color
	ToastFg        color.Color

	RxColor   color.Color
	TxColor   color.Color
	DiskRead  color.Color
	DiskWrite color.Color

	// ThermalStops defines 5 utilization stops from cool (0%) to critical (100%).
	ThermalStops [5]color.Color
	// NodePalette provides distinct series colors for per-node overlays.
	NodePalette [4]color.Color
}

// ResolveTheme returns a concrete Theme for the requested preset and terminal polarity
// using automatic color-tier detection.
func ResolveTheme(name ThemeName, isDark bool) Theme {
	return ResolveThemeWithMode(name, itheme.ColorModeAuto, isDark)
}

// ResolveThemeWithMode resolves name and mode through internal/theme's shared
// precedence rules (explicit -> $NO_COLOR / TERM=dumb -> $COLORFGBG -> terminal polarity).
func ResolveThemeWithMode(name ThemeName, mode itheme.ColorMode, isDark bool) Theme {
	sel, err := itheme.ResolveSelection(itheme.ResolveOptions{
		Theme:     string(name),
		ColorMode: string(mode),
		ProbeLightBg: func() (bool, bool) {
			return !isDark, true
		},
	})
	if err != nil {
		tokens := itheme.DarkTokens()
		if !isDark {
			tokens = itheme.LightTokens()
		}
		sel = itheme.Selection{
			ThemeName: tokens.Name,
			Tokens:    tokens,
			Mode:      itheme.ColorModeTrueColor,
		}
	}
	return FromTokens(sel.Tokens, sel.Mode)
}

// FromTokens adapts a renderer-agnostic internal/theme TokenPalette to Lip Gloss v2.
func FromTokens(tokens itheme.TokenPalette, mode itheme.ColorMode) Theme {
	mono := mode == itheme.ColorModeNone || strings.EqualFold(tokens.Name, "monochrome")
	conv := func(tok itheme.ColorToken) color.Color {
		if mono {
			return lipgloss.NoColor{}
		}
		return tokenToLipGloss(tok)
	}

	var thermal [5]color.Color
	for i, tok := range tokens.ThermalStops {
		thermal[i] = conv(tok)
	}
	var nodes [4]color.Color
	for i, tok := range tokens.NodeSeries {
		nodes[i] = conv(tok)
	}

	return Theme{
		Name:       ThemeName(tokens.Name),
		Mode:       mode,
		IsDark:     tokens.IsDark,
		Monochrome: mono,

		Border:      conv(tokens.BorderNormal),
		BorderFocus: conv(tokens.BorderFocused),
		Title:       conv(tokens.TitleNormal),
		TitleFocus:  conv(tokens.TitleFocused),
		Text:        conv(tokens.CanvasFg),
		Muted:       conv(tokens.StatusMuted),
		Subtle:      conv(tokens.StatusSubtle),
		Track:       conv(tokens.Track),

		Accent: conv(tokens.Accent),
		OK:     conv(tokens.StatusOK),
		Warn:   conv(tokens.StatusWarning),
		Crit:   conv(tokens.StatusError),

		PillActiveBg: conv(tokens.TabActiveBg),
		PillActiveFg: conv(tokens.TabActiveFg),
		KeyCapBg:     conv(tokens.KeyCapBg),
		KeyCapFg:     conv(tokens.KeyCapFg),
		SelectBg:     conv(tokens.RowSelectedBg),
		SelectFg:     conv(tokens.RowSelectedFg),
		ModalBg:      conv(tokens.ModalBg),

		ToastInfoBg:    conv(tokens.ToastInfoBg),
		ToastSuccessBg: conv(tokens.ToastSuccessBg),
		ToastWarnBg:    conv(tokens.ToastWarnBg),
		ToastErrorBg:   conv(tokens.ToastErrorBg),
		ToastFg:        conv(tokens.ToastFg),

		RxColor:   conv(tokens.RxColor),
		TxColor:   conv(tokens.TxColor),
		DiskRead:  conv(tokens.DiskRead),
		DiskWrite: conv(tokens.DiskWrite),

		ThermalStops: thermal,
		NodePalette:  nodes,
	}
}

func tokenToLipGloss(tok itheme.ColorToken) color.Color {
	switch tok.Kind {
	case itheme.ColorRGB:
		return lipgloss.Color(tok.HexString())
	case itheme.ColorANSI16:
		return lipgloss.ANSIColor(tok.Index)
	case itheme.ColorXterm256:
		return lipgloss.ANSIColor(tok.Index)
	default:
		return lipgloss.NoColor{}
	}
}

// NextTheme cycles through the 4 concrete themes for live previewing.
func NextTheme(current ThemeName) ThemeName {
	switch current {
	case ThemeDark:
		return ThemeLight
	case ThemeLight:
		return ThemeANSI
	case ThemeANSI:
		return ThemeMonochrome
	default:
		return ThemeDark
	}
}

// ThermalColor maps a normalized ratio in [0, 1] to the theme's 5-stop thermal palette.
func (t Theme) ThermalColor(ratio float64) color.Color {
	if t.Monochrome {
		return lipgloss.NoColor{}
	}
	r := math.Max(0, math.Min(1, ratio))
	idx := int(math.Round(r * float64(len(t.ThermalStops)-1)))
	if idx < 0 {
		idx = 0
	}
	if idx >= len(t.ThermalStops) {
		idx = len(t.ThermalStops) - 1
	}
	return t.ThermalStops[idx]
}

// HealthColor maps a 0..100 health score to OK, Warn, or Crit.
func (t Theme) HealthColor(score int) color.Color {
	switch {
	case score >= 80:
		return t.OK
	case score >= 50:
		return t.Warn
	default:
		return t.Crit
	}
}

// StyleFG returns a Lip Gloss style with foreground color applied unless monochrome.
func (t Theme) StyleFG(c color.Color) lipgloss.Style {
	if t.Monochrome {
		return lipgloss.NewStyle()
	}
	return lipgloss.NewStyle().Foreground(c)
}
