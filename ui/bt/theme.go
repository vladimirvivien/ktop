package bt

import (
	"image/color"
	"math"
	"os"
	"strings"

	"charm.land/lipgloss/v2"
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

// Theme holds semantic colors and styles for all ui/bt components.
type Theme struct {
	Name       ThemeName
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

	RxColor   color.Color
	TxColor   color.Color
	DiskRead  color.Color
	DiskWrite color.Color

	// ThermalStops defines 5 utilization stops from cool (0%) to critical (100%).
	ThermalStops [5]color.Color
	// NodePalette provides distinct series colors for per-node overlays.
	NodePalette [4]color.Color
}

// ResolveTheme returns a concrete Theme for the requested preset and terminal polarity.
func ResolveTheme(name ThemeName, isDark bool) Theme {
	switch ThemeName(strings.ToLower(strings.TrimSpace(string(name)))) {
	case ThemeDark:
		return darkTheme()
	case ThemeLight:
		return lightTheme()
	case ThemeANSI:
		return ansiTheme()
	case ThemeMonochrome:
		return monochromeTheme()
	default:
		if os.Getenv("NO_COLOR") != "" || strings.EqualFold(os.Getenv("TERM"), "dumb") {
			return monochromeTheme()
		}
		if isDark {
			return darkTheme()
		}
		return lightTheme()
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

func darkTheme() Theme {
	return Theme{
		Name:        ThemeDark,
		IsDark:      true,
		Border:      lipgloss.Color("#3b4252"),
		BorderFocus: lipgloss.Color("#38bdf8"),
		Title:       lipgloss.Color("#cbd5e1"),
		TitleFocus:  lipgloss.Color("#7dd3fc"),
		Text:        lipgloss.Color("#e2e8f0"),
		Muted:       lipgloss.Color("#94a3b8"),
		Subtle:      lipgloss.Color("#64748b"),
		Track:       lipgloss.Color("#293241"),

		Accent: lipgloss.Color("#38bdf8"),
		OK:     lipgloss.Color("#34d399"),
		Warn:   lipgloss.Color("#fbbf24"),
		Crit:   lipgloss.Color("#f43f5e"),

		PillActiveBg: lipgloss.Color("#0284c7"),
		PillActiveFg: lipgloss.Color("#f8fafc"),
		KeyCapBg:     lipgloss.Color("#1e293b"),
		KeyCapFg:     lipgloss.Color("#7dd3fc"),
		SelectBg:     lipgloss.Color("#1e293b"),
		SelectFg:     lipgloss.Color("#f8fafc"),
		ModalBg:      lipgloss.Color("#0f172a"),

		RxColor:   lipgloss.Color("#22d3ee"),
		TxColor:   lipgloss.Color("#a78bfa"),
		DiskRead:  lipgloss.Color("#34d399"),
		DiskWrite: lipgloss.Color("#fb923c"),

		ThermalStops: [5]color.Color{
			lipgloss.Color("#22d3ee"),
			lipgloss.Color("#34d399"),
			lipgloss.Color("#fbbf24"),
			lipgloss.Color("#fb923c"),
			lipgloss.Color("#f43f5e"),
		},
		NodePalette: [4]color.Color{
			lipgloss.Color("#38bdf8"),
			lipgloss.Color("#34d399"),
			lipgloss.Color("#fbbf24"),
			lipgloss.Color("#c084fc"),
		},
	}
}

func lightTheme() Theme {
	return Theme{
		Name:        ThemeLight,
		IsDark:      false,
		Border:      lipgloss.Color("#cbd5e1"),
		BorderFocus: lipgloss.Color("#0284c7"),
		Title:       lipgloss.Color("#334155"),
		TitleFocus:  lipgloss.Color("#0369a1"),
		Text:        lipgloss.Color("#0f172a"),
		Muted:       lipgloss.Color("#475569"),
		Subtle:      lipgloss.Color("#64748b"),
		Track:       lipgloss.Color("#e2e8f0"),

		Accent: lipgloss.Color("#0284c7"),
		OK:     lipgloss.Color("#059669"),
		Warn:   lipgloss.Color("#d97706"),
		Crit:   lipgloss.Color("#e11d48"),

		PillActiveBg: lipgloss.Color("#0284c7"),
		PillActiveFg: lipgloss.Color("#ffffff"),
		KeyCapBg:     lipgloss.Color("#e2e8f0"),
		KeyCapFg:     lipgloss.Color("#0369a1"),
		SelectBg:     lipgloss.Color("#e0f2fe"),
		SelectFg:     lipgloss.Color("#0f172a"),
		ModalBg:      lipgloss.Color("#f8fafc"),

		RxColor:   lipgloss.Color("#0891b2"),
		TxColor:   lipgloss.Color("#7c3aed"),
		DiskRead:  lipgloss.Color("#059669"),
		DiskWrite: lipgloss.Color("#ea580c"),

		ThermalStops: [5]color.Color{
			lipgloss.Color("#0891b2"),
			lipgloss.Color("#059669"),
			lipgloss.Color("#d97706"),
			lipgloss.Color("#ea580c"),
			lipgloss.Color("#e11d48"),
		},
		NodePalette: [4]color.Color{
			lipgloss.Color("#0284c7"),
			lipgloss.Color("#059669"),
			lipgloss.Color("#d97706"),
			lipgloss.Color("#7c3aed"),
		},
	}
}

func ansiTheme() Theme {
	return Theme{
		Name:        ThemeANSI,
		IsDark:      true,
		Border:      lipgloss.BrightBlack,
		BorderFocus: lipgloss.Cyan,
		Title:       lipgloss.White,
		TitleFocus:  lipgloss.BrightCyan,
		Text:        lipgloss.White,
		Muted:       lipgloss.BrightBlack,
		Subtle:      lipgloss.BrightBlack,
		Track:       lipgloss.BrightBlack,

		Accent: lipgloss.Cyan,
		OK:     lipgloss.Green,
		Warn:   lipgloss.Yellow,
		Crit:   lipgloss.Red,

		PillActiveBg: lipgloss.Cyan,
		PillActiveFg: lipgloss.Black,
		KeyCapBg:     lipgloss.BrightBlack,
		KeyCapFg:     lipgloss.BrightWhite,
		SelectBg:     lipgloss.Blue,
		SelectFg:     lipgloss.BrightWhite,
		ModalBg:      lipgloss.Black,

		RxColor:   lipgloss.Cyan,
		TxColor:   lipgloss.Magenta,
		DiskRead:  lipgloss.Green,
		DiskWrite: lipgloss.Yellow,

		ThermalStops: [5]color.Color{
			lipgloss.Cyan,
			lipgloss.Green,
			lipgloss.Yellow,
			lipgloss.BrightRed,
			lipgloss.Red,
		},
		NodePalette: [4]color.Color{
			lipgloss.Cyan,
			lipgloss.Green,
			lipgloss.Yellow,
			lipgloss.Magenta,
		},
	}
}

func monochromeTheme() Theme {
	nc := lipgloss.NoColor{}
	return Theme{
		Name:         ThemeMonochrome,
		IsDark:       true,
		Monochrome:   true,
		Border:       nc,
		BorderFocus:  nc,
		Title:        nc,
		TitleFocus:   nc,
		Text:         nc,
		Muted:        nc,
		Subtle:       nc,
		Track:        nc,
		Accent:       nc,
		OK:           nc,
		Warn:         nc,
		Crit:         nc,
		PillActiveBg: nc,
		PillActiveFg: nc,
		KeyCapBg:     nc,
		KeyCapFg:     nc,
		SelectBg:     nc,
		SelectFg:     nc,
		ModalBg:      nc,
		RxColor:      nc,
		TxColor:      nc,
		DiskRead:     nc,
		DiskWrite:    nc,
		ThermalStops: [5]color.Color{nc, nc, nc, nc, nc},
		NodePalette:  [4]color.Color{nc, nc, nc, nc},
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
