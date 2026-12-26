package theme

import (
	itheme "github.com/vladimirvivien/ktop/internal/theme"
)

// EnvFunc mirrors os.LookupEnv for deterministic testing.
type EnvFunc = itheme.EnvFunc

// ResolveOptions configures theme and color-mode auto-detection.
type ResolveOptions = itheme.ResolveOptions

// Resolve computes the concrete tcell Palette and ColorMode using the shared
// renderer-agnostic precedence rules in internal/theme.
func Resolve(opts ResolveOptions) (ResolvedTheme, error) {
	sel, err := itheme.ResolveSelection(opts)
	if err != nil {
		return ResolvedTheme{}, err
	}

	palette, ok := ByName(sel.ThemeName)
	if !ok {
		palette = DarkPalette()
	}
	if sel.Mode == ColorModeNone {
		palette = MonochromePalette()
	}

	return ResolvedTheme{
		Palette: palette.Resolve(sel.Mode),
		Mode:    sel.Mode,
	}, nil
}

// ParseCOLORFGBG parses "$COLORFGBG" and reports whether the trailing
// background index indicates a light terminal.
func ParseCOLORFGBG(val string) (isLight bool, ok bool) {
	return itheme.ParseCOLORFGBG(val)
}

// ProbeTerminalLightBg sends an OSC 11 background color query on interactive TTYs
// and computes relative luminance within a 50ms read deadline.
func ProbeTerminalLightBg() (isLight bool, ok bool) {
	return itheme.ProbeTerminalLightBg()
}

// ParseOSC11Luminance parses an OSC 11 "rgb:RRRR/GGGG/BBBB" response and returns
// its ITU-R BT.709 relative luminance in [0, 1].
func ParseOSC11Luminance(resp string) (float64, bool) {
	return itheme.ParseOSC11Luminance(resp)
}
