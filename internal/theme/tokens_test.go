package theme

import "testing"

func TestColorTokenQuantizeAndRGB(t *testing.T) {
	c := HexColor(0x38bdf8)
	if got := c.HexString(); got != "#38bdf8" {
		t.Fatalf("HexString() = %q, want #38bdf8", got)
	}

	if q := c.Quantize(ColorModeTrueColor); q.Kind != ColorRGB || q.Hex != 0x38bdf8 {
		t.Fatalf("truecolor quantize changed token: %+v", q)
	}
	if q := c.Quantize(ColorMode256); q.Kind != ColorXterm256 || q.Index < 16 || q.Index > 255 {
		t.Fatalf("256-color quantize out of range: %+v", q)
	}
	if q := c.Quantize(ColorMode16); q.Kind != ColorANSI16 || q.Index < 0 || q.Index > 15 {
		t.Fatalf("16-color quantize out of range: %+v", q)
	}
	if q := c.Quantize(ColorModeNone); !q.IsDefault() {
		t.Fatalf("none quantize should return default color, got %+v", q)
	}
}

func TestResolveSelectionPrecedence(t *testing.T) {
	env := func(kv map[string]string) EnvFunc {
		return func(key string) (string, bool) {
			v, ok := kv[key]
			return v, ok
		}
	}

	t.Run("no_color forces monochrome in auto mode", func(t *testing.T) {
		sel, err := ResolveSelection(ResolveOptions{
			Theme:     "auto",
			ColorMode: "auto",
			LookupEnv: env(map[string]string{"NO_COLOR": "1", "COLORTERM": "truecolor"}),
			ProbeLightBg: func() (bool, bool) {
				return false, false
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !sel.IsMonochrome() || sel.Mode != ColorModeNone {
			t.Fatalf("expected monochrome/none, got %+v", sel)
		}
	})

	t.Run("COLORFGBG light terminal selects light palette", func(t *testing.T) {
		sel, err := ResolveSelection(ResolveOptions{
			Theme:     "auto",
			ColorMode: "auto",
			LookupEnv: env(map[string]string{"COLORFGBG": "0;15", "COLORTERM": "truecolor"}),
			ProbeLightBg: func() (bool, bool) {
				return false, false
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if sel.ThemeName != "light" || sel.Mode != ColorModeTrueColor {
			t.Fatalf("expected light/truecolor, got %+v", sel)
		}
	})

	t.Run("explicit ansi selects 16-color tier", func(t *testing.T) {
		sel, err := ResolveSelection(ResolveOptions{
			Theme:     "ansi",
			ColorMode: "auto",
			LookupEnv: env(map[string]string{"COLORTERM": "truecolor"}),
			ProbeLightBg: func() (bool, bool) {
				return false, false
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if sel.ThemeName != "ansi" || sel.Mode != ColorMode16 {
			t.Fatalf("expected ansi/16, got %+v", sel)
		}
	})

	t.Run("invalid theme errors", func(t *testing.T) {
		if _, err := ResolveSelection(ResolveOptions{Theme: "neon"}); err == nil {
			t.Fatalf("expected error for unknown theme")
		}
	})
}

func TestBuiltinPalettesContrast(t *testing.T) {
	dark := DarkTokens()
	if ratio := ContrastRatio(dark.HeaderFg, dark.HeaderBg); ratio < 4.5 {
		t.Fatalf("dark header contrast %.2f < 4.5 WCAG AA", ratio)
	}
	if ratio := ContrastRatio(dark.TabActiveFg, dark.TabActiveBg); ratio < 4.5 {
		t.Fatalf("dark active tab contrast %.2f < 4.5 WCAG AA", ratio)
	}

	light := LightTokens()
	if ratio := ContrastRatio(light.CanvasFg, light.CanvasBg); ratio < 7.0 {
		t.Fatalf("light canvas contrast %.2f < 7.0", ratio)
	}
	if ratio := ContrastRatio(light.HeaderFg, light.HeaderBg); ratio < 4.5 {
		t.Fatalf("light header contrast %.2f < 4.5 WCAG AA", ratio)
	}
}
