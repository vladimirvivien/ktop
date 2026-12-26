package theme

import (
	"fmt"
	"math"
	"strings"
)

// ColorMode controls color output degradation across terminal capabilities.
type ColorMode string

const (
	ColorModeAuto      ColorMode = "auto"
	ColorModeTrueColor ColorMode = "truecolor"
	ColorMode256       ColorMode = "256"
	ColorMode16        ColorMode = "16"
	ColorModeNone      ColorMode = "none"
)

// ColorKind identifies how a ColorToken is represented.
type ColorKind uint8

const (
	ColorDefault ColorKind = iota
	ColorRGB
	ColorANSI16
	ColorXterm256
)

// ColorToken is a renderer-agnostic color value convertible to tcell, Lip Gloss,
// or ANSI escape representations without coupling shared theme logic to a TUI toolkit.
type ColorToken struct {
	Kind  ColorKind
	Hex   uint32 // 0xRRGGBB when Kind == ColorRGB
	Index int    // 0..15 for ColorANSI16, 0..255 for ColorXterm256
}

// DefaultColor returns a terminal-default (uncolored) token.
func DefaultColor() ColorToken {
	return ColorToken{Kind: ColorDefault}
}

// HexColor constructs a 24-bit RGB ColorToken from 0xRRGGBB.
func HexColor(hex uint32) ColorToken {
	return ColorToken{Kind: ColorRGB, Hex: hex & 0xFFFFFF}
}

// ANSI16Color constructs a standard 16-color ANSI palette token (index 0..15).
func ANSI16Color(idx int) ColorToken {
	if idx < 0 {
		idx = 0
	}
	if idx > 15 {
		idx = 15
	}
	return ColorToken{Kind: ColorANSI16, Index: idx}
}

// Xterm256Color constructs an xterm 256-color palette token (index 0..255).
func Xterm256Color(idx int) ColorToken {
	if idx < 0 {
		idx = 0
	}
	if idx > 255 {
		idx = 255
	}
	return ColorToken{Kind: ColorXterm256, Index: idx}
}

// IsDefault reports whether the token represents the terminal default color.
func (c ColorToken) IsDefault() bool {
	return c.Kind == ColorDefault
}

// RGB returns the 8-bit sRGB channels for c. For ColorDefault, ok is false.
func (c ColorToken) RGB() (r, g, b uint8, ok bool) {
	switch c.Kind {
	case ColorRGB:
		return uint8((c.Hex >> 16) & 0xFF), uint8((c.Hex >> 8) & 0xFF), uint8(c.Hex & 0xFF), true
	case ColorANSI16:
		rgb := ansi16RGB[c.Index&0x0F]
		return rgb[0], rgb[1], rgb[2], true
	case ColorXterm256:
		r, g, b = xterm256RGB(c.Index)
		return r, g, b, true
	default:
		return 0, 0, 0, false
	}
}

// HexString formats an RGB token as "#rrggbb" or returns "" for ColorDefault.
func (c ColorToken) HexString() string {
	r, g, b, ok := c.RGB()
	if !ok {
		return ""
	}
	return fmt.Sprintf("#%02x%02x%02x", r, g, b)
}

// Quantize adapts c to the target ColorMode.
func (c ColorToken) Quantize(mode ColorMode) ColorToken {
	if c.Kind == ColorDefault || mode == ColorModeNone {
		return DefaultColor()
	}
	switch mode {
	case ColorModeTrueColor, ColorModeAuto, "":
		return c
	case ColorMode256:
		if c.Kind == ColorXterm256 || c.Kind == ColorANSI16 {
			return c
		}
		r, g, b, _ := c.RGB()
		return Xterm256Color(NearestXterm256(int32(r), int32(g), int32(b)))
	case ColorMode16:
		if c.Kind == ColorANSI16 {
			return c
		}
		r, g, b, _ := c.RGB()
		return ANSI16Color(NearestANSI16(int32(r), int32(g), int32(b)))
	default:
		return c
	}
}

// TokenPalette defines the renderer-agnostic semantic color contract shared by
// interactive TUI engines.
type TokenPalette struct {
	Name        string
	Description string
	IsDark      bool

	// Base Canvas & Chrome
	CanvasBg      ColorToken
	CanvasFg      ColorToken
	BorderNormal  ColorToken
	BorderFocused ColorToken
	BorderModal   ColorToken
	TitleNormal   ColorToken
	TitleFocused  ColorToken
	TitleModal    ColorToken
	ModalBg       ColorToken
	ModalTitleBg  ColorToken
	ModalTitleFg  ColorToken
	Track         ColorToken

	// Tables, Tabs & Controls
	HeaderBg        ColorToken
	HeaderFg        ColorToken
	HeaderHotkey    ColorToken
	HeaderSortArrow ColorToken
	TabActiveBg     ColorToken
	TabActiveFg     ColorToken
	TabInactiveBg   ColorToken
	TabInactiveFg   ColorToken
	KeyCapBg        ColorToken
	KeyCapFg        ColorToken
	RowSelectedBg   ColorToken
	RowSelectedFg   ColorToken
	RowAlternateBg  ColorToken

	// Resource Status
	StatusOK      ColorToken
	StatusWarning ColorToken
	StatusError   ColorToken
	StatusInfo    ColorToken
	StatusMuted   ColorToken
	StatusSubtle  ColorToken

	// Metrics, Gauges & Charts
	GaugeLow        ColorToken
	GaugeMedium     ColorToken
	GaugeElevated   ColorToken
	GaugeHigh       ColorToken
	SparklineNormal ColorToken
	SparklineAlert  ColorToken
	SparklineEmpty  ColorToken
	BarEmpty        ColorToken
	RxColor         ColorToken
	TxColor         ColorToken
	DiskRead        ColorToken
	DiskWrite       ColorToken
	ThermalStops    [5]ColorToken
	NodeSeries      [4]ColorToken

	// Accents & Data
	Accent        ColorToken
	DataPrimary   ColorToken
	DataSecondary ColorToken

	// Diagnostic Toasts
	ToastInfoBg    ColorToken
	ToastSuccessBg ColorToken
	ToastWarnBg    ColorToken
	ToastErrorBg   ColorToken
	ToastFg        ColorToken
}

// Quantize returns a copy of p with every color field mapped to mode.
func (p TokenPalette) Quantize(mode ColorMode) TokenPalette {
	q := func(c ColorToken) ColorToken { return c.Quantize(mode) }

	p.CanvasBg = q(p.CanvasBg)
	p.CanvasFg = q(p.CanvasFg)
	p.BorderNormal = q(p.BorderNormal)
	p.BorderFocused = q(p.BorderFocused)
	p.BorderModal = q(p.BorderModal)
	p.TitleNormal = q(p.TitleNormal)
	p.TitleFocused = q(p.TitleFocused)
	p.TitleModal = q(p.TitleModal)
	p.ModalBg = q(p.ModalBg)
	p.ModalTitleBg = q(p.ModalTitleBg)
	p.ModalTitleFg = q(p.ModalTitleFg)
	p.Track = q(p.Track)

	p.HeaderBg = q(p.HeaderBg)
	p.HeaderFg = q(p.HeaderFg)
	p.HeaderHotkey = q(p.HeaderHotkey)
	p.HeaderSortArrow = q(p.HeaderSortArrow)
	p.TabActiveBg = q(p.TabActiveBg)
	p.TabActiveFg = q(p.TabActiveFg)
	p.TabInactiveBg = q(p.TabInactiveBg)
	p.TabInactiveFg = q(p.TabInactiveFg)
	p.KeyCapBg = q(p.KeyCapBg)
	p.KeyCapFg = q(p.KeyCapFg)
	p.RowSelectedBg = q(p.RowSelectedBg)
	p.RowSelectedFg = q(p.RowSelectedFg)
	p.RowAlternateBg = q(p.RowAlternateBg)

	p.StatusOK = q(p.StatusOK)
	p.StatusWarning = q(p.StatusWarning)
	p.StatusError = q(p.StatusError)
	p.StatusInfo = q(p.StatusInfo)
	p.StatusMuted = q(p.StatusMuted)
	p.StatusSubtle = q(p.StatusSubtle)

	p.GaugeLow = q(p.GaugeLow)
	p.GaugeMedium = q(p.GaugeMedium)
	p.GaugeElevated = q(p.GaugeElevated)
	p.GaugeHigh = q(p.GaugeHigh)
	p.SparklineNormal = q(p.SparklineNormal)
	p.SparklineAlert = q(p.SparklineAlert)
	p.SparklineEmpty = q(p.SparklineEmpty)
	p.BarEmpty = q(p.BarEmpty)
	p.RxColor = q(p.RxColor)
	p.TxColor = q(p.TxColor)
	p.DiskRead = q(p.DiskRead)
	p.DiskWrite = q(p.DiskWrite)
	for i := range p.ThermalStops {
		p.ThermalStops[i] = q(p.ThermalStops[i])
	}
	for i := range p.NodeSeries {
		p.NodeSeries[i] = q(p.NodeSeries[i])
	}

	p.Accent = q(p.Accent)
	p.DataPrimary = q(p.DataPrimary)
	p.DataSecondary = q(p.DataSecondary)

	p.ToastInfoBg = q(p.ToastInfoBg)
	p.ToastSuccessBg = q(p.ToastSuccessBg)
	p.ToastWarnBg = q(p.ToastWarnBg)
	p.ToastErrorBg = q(p.ToastErrorBg)
	p.ToastFg = q(p.ToastFg)
	return p
}

// DarkTokens returns the default high-contrast semantic token palette for dark terminals.
func DarkTokens() TokenPalette {
	return TokenPalette{
		Name:        "dark",
		Description: "Dark terminal palette",
		IsDark:      true,

		CanvasBg:      DefaultColor(),
		CanvasFg:      HexColor(0xe2e8f0),
		BorderNormal:  HexColor(0x3b4252),
		BorderFocused: HexColor(0x38bdf8),
		BorderModal:   HexColor(0x38bdf8),
		TitleNormal:   HexColor(0xcbd5e1),
		TitleFocused:  HexColor(0x7dd3fc),
		TitleModal:    HexColor(0x7dd3fc),
		ModalBg:       HexColor(0x0f172a),
		ModalTitleBg:  HexColor(0x005f5f),
		ModalTitleFg:  HexColor(0xf8fafc),
		Track:         HexColor(0x475569),

		HeaderBg:        HexColor(0x005f5f),
		HeaderFg:        HexColor(0xf8fafc),
		HeaderHotkey:    HexColor(0xfbbf24),
		HeaderSortArrow: HexColor(0xf8fafc),
		TabActiveBg:     HexColor(0x0369a1),
		TabActiveFg:     HexColor(0xf8fafc),
		TabInactiveBg:   HexColor(0x3f4b5e),
		TabInactiveFg:   HexColor(0xcbd5e1),
		KeyCapBg:        HexColor(0x1e293b),
		KeyCapFg:        HexColor(0x7dd3fc),
		RowSelectedBg:   HexColor(0x1e293b),
		RowSelectedFg:   HexColor(0xf8fafc),
		RowAlternateBg:  DefaultColor(),

		StatusOK:      HexColor(0x34d399),
		StatusWarning: HexColor(0xfbbf24),
		StatusError:   HexColor(0xf43f5e),
		StatusInfo:    HexColor(0x38bdf8),
		StatusMuted:   HexColor(0x94a3b8),
		StatusSubtle:  HexColor(0x64748b),

		GaugeLow:        HexColor(0x34d399),
		GaugeMedium:     HexColor(0xfbbf24),
		GaugeElevated:   HexColor(0xfb923c),
		GaugeHigh:       HexColor(0xf43f5e),
		SparklineNormal: HexColor(0x34d399),
		SparklineAlert:  HexColor(0xf43f5e),
		SparklineEmpty:  HexColor(0x64748b),
		BarEmpty:        HexColor(0x293241),
		RxColor:         HexColor(0x22d3ee),
		TxColor:         HexColor(0xa78bfa),
		DiskRead:        HexColor(0x34d399),
		DiskWrite:       HexColor(0xfb923c),
		ThermalStops: [5]ColorToken{
			HexColor(0x22d3ee),
			HexColor(0x34d399),
			HexColor(0xfbbf24),
			HexColor(0xfb923c),
			HexColor(0xf43f5e),
		},
		NodeSeries: [4]ColorToken{
			HexColor(0x38bdf8),
			HexColor(0x34d399),
			HexColor(0xfbbf24),
			HexColor(0xc084fc),
		},

		Accent:        HexColor(0x38bdf8),
		DataPrimary:   HexColor(0xfbbf24),
		DataSecondary: HexColor(0xe2e8f0),

		ToastInfoBg:    HexColor(0x0c4a6e),
		ToastSuccessBg: HexColor(0x064e3b),
		ToastWarnBg:    HexColor(0x92400e),
		ToastErrorBg:   HexColor(0x881337),
		ToastFg:        HexColor(0xf8fafc),
	}
}

// LightTokens returns a high-contrast semantic token palette for light terminals.
func LightTokens() TokenPalette {
	return TokenPalette{
		Name:        "light",
		Description: "Light terminal palette",
		IsDark:      false,

		CanvasBg:      HexColor(0xfafafa),
		CanvasFg:      HexColor(0x0f172a),
		BorderNormal:  HexColor(0xcbd5e1),
		BorderFocused: HexColor(0x0284c7),
		BorderModal:   HexColor(0x0f4c81),
		TitleNormal:   HexColor(0x334155),
		TitleFocused:  HexColor(0x0369a1),
		TitleModal:    HexColor(0x0f4c81),
		ModalBg:       HexColor(0xf8fafc),
		ModalTitleBg:  HexColor(0x0f4c81),
		ModalTitleFg:  HexColor(0xffffff),
		Track:         HexColor(0xe2e8f0),

		HeaderBg:        HexColor(0xe2e8f0),
		HeaderFg:        HexColor(0x1e293b),
		HeaderHotkey:    HexColor(0x0369a1),
		HeaderSortArrow: HexColor(0x0369a1),
		TabActiveBg:     HexColor(0x0369a1),
		TabActiveFg:     HexColor(0xffffff),
		TabInactiveBg:   HexColor(0xe2e8f0),
		TabInactiveFg:   HexColor(0x1e293b),
		KeyCapBg:        HexColor(0xe2e8f0),
		KeyCapFg:        HexColor(0x0369a1),
		RowSelectedBg:   HexColor(0xe0f2fe),
		RowSelectedFg:   HexColor(0x0f172a),
		RowAlternateBg:  DefaultColor(),

		StatusOK:      HexColor(0x047857),
		StatusWarning: HexColor(0x9a6700),
		StatusError:   HexColor(0xb91c1c),
		StatusInfo:    HexColor(0x0369a1),
		StatusMuted:   HexColor(0x475569),
		StatusSubtle:  HexColor(0x64748b),

		GaugeLow:        HexColor(0x047857),
		GaugeMedium:     HexColor(0x9a6700),
		GaugeElevated:   HexColor(0xc2410c),
		GaugeHigh:       HexColor(0xb91c1c),
		SparklineNormal: HexColor(0x0369a1),
		SparklineAlert:  HexColor(0xb91c1c),
		SparklineEmpty:  HexColor(0x9ca3af),
		BarEmpty:        HexColor(0xe2e8f0),
		RxColor:         HexColor(0x0891b2),
		TxColor:         HexColor(0x7c3aed),
		DiskRead:        HexColor(0x059669),
		DiskWrite:       HexColor(0xea580c),
		ThermalStops: [5]ColorToken{
			HexColor(0x0891b2),
			HexColor(0x059669),
			HexColor(0xd97706),
			HexColor(0xea580c),
			HexColor(0xe11d48),
		},
		NodeSeries: [4]ColorToken{
			HexColor(0x0284c7),
			HexColor(0x059669),
			HexColor(0xd97706),
			HexColor(0x7c3aed),
		},

		Accent:        HexColor(0x0284c7),
		DataPrimary:   HexColor(0x0f4c81),
		DataSecondary: HexColor(0x0f172a),

		ToastInfoBg:    HexColor(0xe0f2fe),
		ToastSuccessBg: HexColor(0xdcfce7),
		ToastWarnBg:    HexColor(0xfef3c7),
		ToastErrorBg:   HexColor(0xfee2e2),
		ToastFg:        HexColor(0x0f172a),
	}
}

// ANSITokens returns a 16-color palette inheriting the user's terminal ANSI theme.
func ANSITokens() TokenPalette {
	return TokenPalette{
		Name:        "ansi",
		Description: "16-color ANSI terminal palette",
		IsDark:      true,

		CanvasBg:      DefaultColor(),
		CanvasFg:      DefaultColor(),
		BorderNormal:  ANSI16Color(7),
		BorderFocused: ANSI16Color(12),
		BorderModal:   ANSI16Color(14),
		TitleNormal:   DefaultColor(),
		TitleFocused:  ANSI16Color(14),
		TitleModal:    ANSI16Color(14),
		ModalBg:       ANSI16Color(0),
		ModalTitleBg:  ANSI16Color(6),
		ModalTitleFg:  ANSI16Color(15),
		Track:         ANSI16Color(8),

		HeaderBg:        ANSI16Color(6),
		HeaderFg:        ANSI16Color(15),
		HeaderHotkey:    ANSI16Color(11),
		HeaderSortArrow: ANSI16Color(15),
		TabActiveBg:     ANSI16Color(6),
		TabActiveFg:     ANSI16Color(15),
		TabInactiveBg:   ANSI16Color(7),
		TabInactiveFg:   ANSI16Color(0),
		KeyCapBg:        ANSI16Color(8),
		KeyCapFg:        ANSI16Color(15),
		RowSelectedBg:   ANSI16Color(7),
		RowSelectedFg:   ANSI16Color(0),
		RowAlternateBg:  DefaultColor(),

		StatusOK:      ANSI16Color(2),
		StatusWarning: ANSI16Color(11),
		StatusError:   ANSI16Color(9),
		StatusInfo:    ANSI16Color(14),
		StatusMuted:   ANSI16Color(8),
		StatusSubtle:  ANSI16Color(8),

		GaugeLow:        ANSI16Color(2),
		GaugeMedium:     ANSI16Color(11),
		GaugeElevated:   ANSI16Color(3),
		GaugeHigh:       ANSI16Color(9),
		SparklineNormal: ANSI16Color(2),
		SparklineAlert:  ANSI16Color(9),
		SparklineEmpty:  ANSI16Color(8),
		BarEmpty:        ANSI16Color(8),
		RxColor:         ANSI16Color(14),
		TxColor:         ANSI16Color(13),
		DiskRead:        ANSI16Color(10),
		DiskWrite:       ANSI16Color(11),
		ThermalStops: [5]ColorToken{
			ANSI16Color(14),
			ANSI16Color(10),
			ANSI16Color(11),
			ANSI16Color(3),
			ANSI16Color(9),
		},
		NodeSeries: [4]ColorToken{
			ANSI16Color(14),
			ANSI16Color(10),
			ANSI16Color(11),
			ANSI16Color(13),
		},

		Accent:        ANSI16Color(14),
		DataPrimary:   ANSI16Color(11),
		DataSecondary: DefaultColor(),

		ToastInfoBg:    ANSI16Color(4),
		ToastSuccessBg: ANSI16Color(2),
		ToastWarnBg:    ANSI16Color(3),
		ToastErrorBg:   ANSI16Color(1),
		ToastFg:        ANSI16Color(15),
	}
}

// MonochromeTokens returns an attributes-only palette with zero colors.
func MonochromeTokens() TokenPalette {
	return TokenPalette{
		Name:        "monochrome",
		Description: "Monochrome attributes-only palette",
		IsDark:      true,
	}
}

// TokensByName returns the built-in TokenPalette for name (case-insensitive).
func TokensByName(name string) (TokenPalette, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "dark":
		return DarkTokens(), true
	case "light":
		return LightTokens(), true
	case "ansi":
		return ANSITokens(), true
	case "monochrome":
		return MonochromeTokens(), true
	default:
		return TokenPalette{}, false
	}
}

// ValidThemeNames returns the accepted values for theme configuration.
func ValidThemeNames() []string {
	return []string{"auto", "dark", "light", "ansi", "monochrome"}
}

// ValidColorModes returns the accepted values for color_mode configuration.
func ValidColorModes() []string {
	return []string{"auto", "truecolor", "256", "16", "none"}
}

// ValidateColorMode returns an error when mode is not a supported ColorMode.
func ValidateColorMode(mode ColorMode) error {
	switch mode {
	case ColorModeAuto, ColorModeTrueColor, ColorMode256, ColorMode16, ColorModeNone:
		return nil
	default:
		return fmt.Errorf("unknown color mode %q (valid: %s)", string(mode), strings.Join(ValidColorModes(), ", "))
	}
}

// RelativeLuminance computes the WCAG 2.1 relative luminance in [0, 1].
func RelativeLuminance(r, g, b uint8) float64 {
	linear := func(ch uint8) float64 {
		s := float64(ch) / 255.0
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}

// ContrastRatio returns the WCAG 2.1 contrast ratio (>= 1.0) between two color tokens.
// Returns 0 if either token is ColorDefault.
func ContrastRatio(a, b ColorToken) float64 {
	ar, ag, ab, okA := a.RGB()
	br, bg, bb, okB := b.RGB()
	if !okA || !okB {
		return 0
	}
	la := RelativeLuminance(ar, ag, ab)
	lb := RelativeLuminance(br, bg, bb)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

var (
	ansi16RGB = [16][3]uint8{
		{0, 0, 0},       // 0 black
		{128, 0, 0},     // 1 maroon
		{0, 128, 0},     // 2 green
		{128, 128, 0},   // 3 olive
		{0, 0, 128},     // 4 navy
		{128, 0, 128},   // 5 purple
		{0, 128, 128},   // 6 teal
		{192, 192, 192}, // 7 silver
		{128, 128, 128}, // 8 gray
		{255, 0, 0},     // 9 red
		{0, 255, 0},     // 10 lime
		{255, 255, 0},   // 11 yellow
		{0, 0, 255},     // 12 blue
		{255, 0, 255},   // 13 fuchsia
		{0, 255, 255},   // 14 aqua
		{255, 255, 255}, // 15 white
	}

	xtermCubeLevels = [6]int32{0, 95, 135, 175, 215, 255}
)

// NearestXterm256 maps an RGB triple to the nearest xterm 256-color palette index (16..255).
func NearestXterm256(r, g, b int32) int {
	bestIdx := 16
	bestDist := int64(1<<62 - 1)

	for ri, cr := range xtermCubeLevels {
		for gi, cg := range xtermCubeLevels {
			for bi, cb := range xtermCubeLevels {
				dist := rgbDistSq(r, g, b, cr, cg, cb)
				if dist < bestDist {
					bestDist = dist
					bestIdx = 16 + ri*36 + gi*6 + bi
				}
			}
		}
	}

	for k := 0; k < 24; k++ {
		gray := int32(8 + 10*k)
		dist := rgbDistSq(r, g, b, gray, gray, gray)
		if dist < bestDist {
			bestDist = dist
			bestIdx = 232 + k
		}
	}

	return bestIdx
}

// NearestANSI16 maps an RGB triple to the nearest standard ANSI-16 color index (0..15).
func NearestANSI16(r, g, b int32) int {
	bestIdx := 15
	bestDist := int64(1<<62 - 1)

	for idx, c := range ansi16RGB {
		dist := rgbDistSq(r, g, b, int32(c[0]), int32(c[1]), int32(c[2]))
		if dist < bestDist {
			bestDist = dist
			bestIdx = idx
		}
	}
	return bestIdx
}

func xterm256RGB(idx int) (uint8, uint8, uint8) {
	if idx < 0 {
		idx = 0
	}
	if idx < 16 {
		c := ansi16RGB[idx]
		return c[0], c[1], c[2]
	}
	if idx >= 232 {
		v := uint8(8 + 10*(idx-232))
		return v, v, v
	}
	n := idx - 16
	r := uint8(xtermCubeLevels[n/36])
	g := uint8(xtermCubeLevels[(n%36)/6])
	b := uint8(xtermCubeLevels[n%6])
	return r, g, b
}

func rgbDistSq(r1, g1, b1, r2, g2, b2 int32) int64 {
	dr := int64(r1 - r2)
	dg := int64(g1 - g2)
	db := int64(b1 - b2)
	return dr*dr + dg*dg + db*db
}
