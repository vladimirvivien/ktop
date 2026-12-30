package bt

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	itheme "github.com/vladimirvivien/ktop/internal/theme"
)

func TestRenderPanel_ExactGeometry(t *testing.T) {
	theme := ResolveTheme(ThemeDark, true)
	panel := RenderPanel(theme, PanelOpts{
		Title:       "CPU 42.5%",
		RightTitle:  "1.70 / 4.00 cores",
		FooterLeft:  "req 2.10c (52%) · peak 64%",
		FooterRight: "5m",
		Width:       52,
		Height:      8,
		Focused:     true,
	}, "line 1\nline 2 with a very long string that should be truncated cleanly without breaking border")

	lines := strings.Split(panel, "\n")
	if len(lines) != 8 {
		t.Fatalf("expected 8 lines, got %d", len(lines))
	}
	for i, line := range lines {
		if w := lipgloss.Width(line); w != 52 {
			t.Fatalf("line %d visual width = %d, want 52", i, w)
		}
	}
}

func TestSmoothGauge_SettlesToIdle(t *testing.T) {
	g := NewSmoothGauge()
	g.SetTarget(0.2, false)
	if g.Active() {
		t.Fatalf("expected gauge inactive after initial snap")
	}
	g.SetTarget(0.85, true)
	if !g.Active() {
		t.Fatalf("expected gauge active after target change")
	}
	steps := 0
	for g.Step() && steps < 120 {
		steps++
	}
	if g.Active() {
		t.Fatalf("expected gauge to settle within 120 frames, val=%f", g.Value())
	}
	if g.Value() != 0.85 {
		t.Fatalf("expected settled value 0.85, got %f", g.Value())
	}

	// Verify large-magnitude byte-rate targets also settle quickly via relative tolerance.
	rateGauge := NewSmoothGauge()
	rateGauge.SetTarget(1_500_000, false)
	rateGauge.SetTarget(4_200_000, true)
	rateSteps := 0
	for rateGauge.Step() && rateSteps < 120 {
		rateSteps++
	}
	if rateGauge.Active() {
		t.Fatalf("expected byte-rate gauge to settle within 120 frames, val=%f", rateGauge.Value())
	}
}

func TestChartsAndModal_MonochromeAndDimensions(t *testing.T) {
	mono := ResolveTheme(ThemeMonochrome, true)
	area := RenderAreaChart(mono, []float64{10, 35, 62, 48, 80, 55}, AreaChartOpts{
		Width:       46,
		Height:      6,
		MaxValue:    100,
		YTopLabel:   "100%",
		YMidLabel:   "50%",
		YBotLabel:   "0%",
		XStartLabel: "5m",
		XEndLabel:   "now",
	})
	if len(strings.Split(area, "\n")) != 6 {
		t.Fatalf("expected 6 rows for area chart, got %d", len(strings.Split(area, "\n")))
	}

	mirror := RenderMirrorChart(mono, []float64{100, 300, 200}, []float64{50, 180, 90}, MirrorChartOpts{
		Width:       46,
		Height:      4,
		TopLabel:    "RX",
		BottomLabel: "TX",
	})
	if len(strings.Split(mirror, "\n")) != 4 {
		t.Fatalf("expected 4 rows for mirror chart, got %d", len(strings.Split(mirror, "\n")))
	}

	base := RenderPanel(mono, PanelOpts{Title: "Base", Width: 60, Height: 16}, "background")
	modal := RenderPanel(mono, PanelOpts{Title: "Modal", Width: 30, Height: 8, Focused: true}, "foreground")
	comp := CompositeModal(mono, base, modal, 60, 16)
	if !strings.Contains(comp, "Modal") {
		t.Fatalf("expected modal title in composited canvas")
	}
}

func TestRenderTopBarToastAndTable_Geometry(t *testing.T) {
	theme := ResolveThemeWithMode(ThemeDark, itheme.ColorModeTrueColor, true)
	tabs := []TabItem{
		{Key: "1", Label: "Overview", ShortLabel: "Ovw"},
		{Key: "2", Label: "Nodes", ShortLabel: "Nod"},
		{Key: "3", Label: "Pods", ShortLabel: "Pod"},
		{Key: "4", Label: "Workloads", ShortLabel: "Wrk"},
		{Key: "5", Label: "Storage", ShortLabel: "Str"},
		{Key: "6", Label: "Network", ShortLabel: "Net"},
		{Key: "7", Label: "Events", ShortLabel: "Evt"},
		{Key: "8", Label: "Devices", ShortLabel: "Dev"},
	}

	for _, w := range []int{80, 120, 160} {
		hdr := RenderInfoHeader(theme, w, InfoHeaderOpts{
			Context:    "kind-dev",
			K8sVersion: "v1.37.2",
			User:       "admin",
			Namespace:  "all",
			Metrics:    "prometheus",
			MetricsOK:  true,
			Badge:      "● LIVE",
			BadgeLevel: ToastSuccess,
			AppVersion: "v0.9.0",
		})
		if got := lipgloss.Width(hdr); got != w {
			t.Fatalf("RenderInfoHeader(width=%d) visual width = %d, want %d", w, got, w)
		}
		if w >= 96 && !strings.Contains(ansi.Strip(hdr), "v0.9.0") {
			t.Fatalf("RenderInfoHeader(width=%d) missing AppVersion", w)
		}

		bar := RenderTopBar(theme, w, tabs, 0, "")
		if got := lipgloss.Width(bar); got != w {
			t.Fatalf("RenderTopBar(width=%d) visual width = %d, want %d", w, got, w)
		}
		bounds := TopBarBounds(w, tabs)
		if len(bounds) == 0 {
			t.Fatalf("TopBarBounds(width=%d) returned empty", w)
		}
		if bounds[len(bounds)-1].EndX > w {
			t.Fatalf("TopBarBounds(width=%d) overflowed: EndX=%d", w, bounds[len(bounds)-1].EndX)
		}

		tabBar := RenderTabBar(theme, w, tabs, 1, true)
		tabLines := strings.Split(tabBar, "\n")
		if len(tabLines) != 3 {
			t.Fatalf("RenderTabBar(width=%d, bordered=true) lines = %d, want 3", w, len(tabLines))
		}
		for i, line := range tabLines {
			if got := lipgloss.Width(line); got != w {
				t.Fatalf("RenderTabBar(width=%d) line %d width = %d, want %d", w, i, got, w)
			}
		}
		bBounds := TabBarBounds(w, tabs, true)
		if len(bBounds) != len(tabs) {
			t.Fatalf("TabBarBounds(width=%d, bordered=true) got %d tabs, want %d", w, len(bBounds), len(tabs))
		}
		if bBounds[len(bBounds)-1].EndX > w {
			t.Fatalf("TabBarBounds(width=%d, bordered=true) overflowed: EndX=%d", w, bBounds[len(bBounds)-1].EndX)
		}
	}

	mirror := RenderMirrorChart(theme, []float64{1000, 2900}, []float64{12000, 33300}, MirrorChartOpts{
		Width:            60,
		Height:           5,
		TopLabel:         "RX",
		BottomLabel:      "TX",
		TopColor:         theme.RxColor,
		BottomColor:      theme.TxColor,
		ShowCenterline:   true,
		TopScaleLabel:    "2.9K/s",
		BottomScaleLabel: "33.3K/s",
	})
	if !strings.Contains(mirror, "RX") || !strings.Contains(mirror, "2.9K/s") || !strings.Contains(mirror, "TX") || !strings.Contains(mirror, "33.3K/s") {
		t.Fatalf("expected explicit RX/TX centerline scale labels in RenderMirrorChart")
	}

	area := RenderAreaChart(theme, []float64{15, 18, 19}, AreaChartOpts{
		Width:         60,
		Height:        8,
		MaxValue:      50,
		ColorScaleMax: 100,
		RefLineValue:  38,
		RefLineLabel:  "req 38%",
	})
	if !strings.Contains(ansi.Strip(area), "req 38%") {
		t.Fatalf("expected inline RefLineLabel in RenderAreaChart above usage")
	}

	// Reference line must remain visible even when usage exceeds requests (e.g. Memory 41% vs req 17%).
	areaBelow := RenderAreaChart(theme, []float64{40, 41, 42}, AreaChartOpts{
		Width:         60,
		Height:        8,
		MaxValue:      50,
		ColorScaleMax: 100,
		RefLineValue:  17,
		RefLineLabel:  "req 17%",
	})
	plainBelow := ansi.Strip(areaBelow)
	if !strings.Contains(plainBelow, "req 17%") || !strings.Contains(plainBelow, "┄") {
		t.Fatalf("expected RefLineLabel and dotted line even when usage exceeds RefLineValue, got:\n%s", plainBelow)
	}

	base := RenderPanel(theme, PanelOpts{Title: "Base", Width: 80, Height: 16}, "body")
	withToast := CompositeToast(theme, base, ToastOpts{
		Level:   ToastWarning,
		Title:   "API Reconnecting",
		Message: "Retry 1/5...",
		Hint:    "Press R to retry",
	}, 80, 16)
	if !strings.Contains(withToast, "API Reconnecting") {
		t.Fatalf("expected toast title in composited output")
	}

	cols := []TableColumn{
		{Title: "STATUS", Width: 10, Priority: 0},
		{Title: "NODE", Width: 16, FlexWeight: 2, Priority: 0},
		{Title: "VERSION", Width: 10, Priority: 2},
	}
	rows := []TableRow{
		{Cells: []string{"● Ready", "worker-1", "v1.37.0"}},
		{Cells: []string{"○ Cordon", "worker-2", "v1.37.0"}},
	}
	tbl := RenderTable(theme, cols, rows, TableOpts{
		Width:    70,
		Height:   8,
		Selected: 0,
		Focused:  true,
		SortCol:  1,
		SortAsc:  true,
	})
	tblLines := strings.Split(tbl, "\n")
	if len(tblLines) != 8 {
		t.Fatalf("expected 8 table lines, got %d", len(tblLines))
	}
	for i, line := range tblLines {
		if w := lipgloss.Width(line); w != 70 {
			t.Fatalf("table line %d width = %d, want 70", i, w)
		}
	}
}
