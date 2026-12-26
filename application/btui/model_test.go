package btui

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/vladimirvivien/ktop/health"
	"github.com/vladimirvivien/ktop/internal/history"
	itheme "github.com/vladimirvivien/ktop/internal/theme"
	"github.com/vladimirvivien/ktop/ui/bt"
)

func newDemoRoot(t *testing.T, theme bt.ThemeName, mode itheme.ColorMode) *RootModel {
	t.Helper()
	hist := history.NewStore(history.DefaultMaxSamples)
	_, snap := NewDemoGenerator(hist)
	return NewRootModel(RootConfig{
		ThemePreset: theme,
		ColorMode:   mode,
		Namespace:   "all",
		Animations:  true,
		DemoMode:    true,
		History:     hist,
		InitialSnap: snap,
	})
}

func TestRootModel_ResponsiveGeometryAndThemes(t *testing.T) {
	sizes := [][2]int{
		{80, 24},
		{120, 35},
		{180, 50},
		{240, 70},
	}
	themes := []struct {
		name bt.ThemeName
		mode itheme.ColorMode
	}{
		{bt.ThemeDark, itheme.ColorModeTrueColor},
		{bt.ThemeLight, itheme.ColorModeTrueColor},
		{bt.ThemeANSI, itheme.ColorMode16},
		{bt.ThemeMonochrome, itheme.ColorModeNone},
	}

	for _, th := range themes {
		m := newDemoRoot(t, th.name, th.mode)
		for _, sz := range sizes {
			m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			rendered := m.View().Content
			lines := strings.Split(rendered, "\n")
			if len(lines) != sz[1] {
				t.Fatalf("theme=%s size=%dx%d: got %d lines, want %d", th.name, sz[0], sz[1], len(lines), sz[1])
			}
			for i, line := range lines {
				if w := lipgloss.Width(line); w != sz[0] {
					t.Fatalf("theme=%s size=%dx%d line %d width = %d, want %d", th.name, sz[0], sz[1], i, w, sz[0])
				}
			}
		}
	}
}

func TestRootModel_HotspotToInspectorAndNodePodSwap(t *testing.T) {
	m := newDemoRoot(t, bt.ThemeDark, itheme.ColorModeTrueColor)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})

	// Enter opens Inspector for top hotspot (crash-worker pod).
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected Enter on hotspot to emit OpenInspectorMsg cmd")
	}
	m.Update(cmd())
	if m.inspector == nil {
		t.Fatal("expected InspectorModal to open")
	}
	if m.inspector.target.Kind != InspectorPod {
		t.Fatalf("expected Pod target, got %v", m.inspector.target.Kind)
	}

	// Switch to Events tab (3) and verify real Snapshot event renders.
	m.Update(tea.KeyPressMsg{Text: "3"})
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "BackOff") {
		t.Fatalf("expected real BackOff event in Pod Inspector Events tab")
	}

	// Switch to YAML tab (4) and verify YAML renders.
	m.Update(tea.KeyPressMsg{Text: "4"})
	view = ansi.Strip(m.View().Content)
	if !strings.Contains(view, "kind: Pod") {
		t.Fatalf("expected Pod YAML in Inspector YAML tab")
	}

	// ESC closes modal.
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.inspector != nil {
		t.Fatal("expected ESC to close InspectorModal")
	}

	// Open a Node Inspector, switch to [Pods] tab, drill inline into a Pod, then ESC back to Node.
	m.Update(OpenInspectorMsg{Target: InspectorTarget{Kind: InspectorNode, Name: "worker-us-1a"}})
	m.Update(tea.KeyPressMsg{Text: "2"}) // Pods tab
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.inspector == nil || m.inspector.target.Kind != InspectorPod || m.inspector.parent == nil {
		t.Fatalf("expected inline Node -> Pod swap with parent crumb, got %+v", m.inspector)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.inspector == nil || m.inspector.target.Kind != InspectorNode || m.inspector.parent != nil {
		t.Fatalf("expected first ESC to return to parent Node Inspector, got %+v", m.inspector)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.inspector != nil {
		t.Fatal("expected second ESC to close modal")
	}
}

func TestRootModel_TabSwitchingMouseAndReconnect(t *testing.T) {
	var reconnected atomic.Bool
	hist := history.NewStore(history.DefaultMaxSamples)
	_, snap := NewDemoGenerator(hist)
	m := NewRootModel(RootConfig{
		ThemePreset: bt.ThemeDark,
		ColorMode:   itheme.ColorModeTrueColor,
		Namespace:   "all",
		Animations:  false,
		DemoMode:    true,
		History:     hist,
		InitialSnap: snap,
		OnReconnect: func() { reconnected.Store(true) },
	})
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 38})

	// Click tab 8 (Devices) on row 1 (row 0 is the static informational header).
	bounds := bt.TopBarBounds(140, m.tabItems())
	if len(bounds) != 8 {
		t.Fatalf("expected 8 tab bounds at 140 cols, got %d", len(bounds))
	}
	m.Update(tea.MouseClickMsg{X: bounds[7].StartX + 1, Y: 1, Button: tea.MouseLeft})
	if m.activeIdx != 7 {
		t.Fatalf("expected clicking Devices tab to select index 7, got %d", m.activeIdx)
	}

	// '>' wraps back to Overview (0).
	m.Update(tea.KeyPressMsg{Text: ">"})
	if m.activeIdx != 0 {
		t.Fatalf("expected '>' to wrap to 0, got %d", m.activeIdx)
	}

	// API disconnect toast + 'R' reconnect.
	m.Update(APIHealthMsg{State: health.APIDisconnected, Message: "connection lost"})
	if !m.toastShown || !strings.Contains(ansi.Strip(m.View().Content), "API Disconnected") {
		t.Fatal("expected persistent API Disconnected toast")
	}
	m.Update(tea.KeyPressMsg{Text: "R"})
	if !reconnected.Load() {
		t.Fatal("expected 'R' to trigger async reconnect callback")
	}
}

func TestOverviewPage_MetricsServerAutoCollapse(t *testing.T) {
	m := newDemoRoot(t, bt.ThemeDark, itheme.ColorModeTrueColor)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})

	snap := m.snap.Clone()
	snap.Cluster.MetricsSource = "metrics-server"
	snap.Summary.NetworkRxRateBytesPerS = 0
	snap.Summary.NetworkTxRateBytesPerS = 0
	snap.Summary.DiskReadRateBytesPerS = 0
	snap.Summary.DiskWriteRateBytesPerS = 0
	m.Update(SnapshotMsg{Snapshot: snap})

	view := ansi.Strip(m.View().Content)
	if strings.Contains(view, "Network I/O") || strings.Contains(view, "Disk I/O") {
		t.Fatal("expected Network I/O and Disk I/O panels to auto-collapse under metrics-server")
	}
}

func TestOverviewPage_TriageOrderAndLeadingEdgeSpring(t *testing.T) {
	m := newDemoRoot(t, bt.ThemeDark, itheme.ColorModeTrueColor)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 42})

	view := ansi.Strip(m.View().Content)
	idxHeader := strings.Index(view, "Context:")
	idxHealth := strings.Index(view, "Cluster Summary")
	idxPSI := strings.Index(view, "Kernel Pressure")
	idxHotspots := strings.Index(view, "Hotspots")
	idxCPU := strings.Index(view, "CPU ")
	idxNet := strings.Index(view, "Network I/O")

	if idxHeader < 0 || idxHealth < 0 || idxPSI < 0 || idxHotspots < 0 || idxCPU < 0 || idxNet < 0 {
		t.Fatalf("missing expected Overview sections: header=%d summary=%d psi=%d hotspots=%d cpu=%d net=%d",
			idxHeader, idxHealth, idxPSI, idxHotspots, idxCPU, idxNet)
	}
	if !(idxHeader < idxHealth && idxHealth < idxPSI && idxPSI < idxNet && idxHotspots < idxNet) {
		t.Fatalf("expected triage-first order (Header < Cluster Summary < PSI/Hotspots < Graphs): header=%d summary=%d psi=%d hotspots=%d net=%d",
			idxHeader, idxHealth, idxPSI, idxHotspots, idxNet)
	}

	// Verify Hotspots renders as an aligned table with headers.
	if !strings.Contains(view, "RESOURCE") || !strings.Contains(view, "LOAD / ISSUE") {
		t.Fatal("expected Hotspots panel to render DataTable column headers")
	}

	// Verify live Overview has zero background spinner ticks (no chart stutter).
	if m.needsSpinner() {
		t.Fatal("expected live Overview to have spinner disabled once past splash")
	}

	// Verify --prefill holds on the splash page with spinner, and Enter skips immediately.
	m.Update(tea.KeyPressMsg{Text: "y"})
	freshHist := history.NewStore(history.DefaultMaxSamples)
	splashModel := NewRootModel(RootConfig{
		ThemePreset: bt.ThemeDark,
		ColorMode:   itheme.ColorModeTrueColor,
		Prefill:     15 * time.Second,
		Animations:  true,
		History:     freshHist,
		InitialSnap: m.snap,
	})
	splashModel.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	if !splashModel.inSplash() || !splashModel.needsSpinner() {
		t.Fatal("expected splash screen + spinner to be active during --prefill")
	}
	splashView := ansi.Strip(splashModel.View().Content)
	if !strings.Contains(splashView, "Pre-filling chart telemetry") || !strings.Contains(splashView, splashSpinnerFrames[0]) {
		t.Fatalf("expected prefill progress and spinner on splash screen, got:\n%s", splashView)
	}
	splashModel.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if splashModel.inSplash() || splashModel.needsSpinner() {
		t.Fatal("expected Enter to skip --prefill splash immediately and stop spinner")
	}

	// Trigger a large CPU jump and verify harmonica leading-edge animation activates and settles.
	next := m.snap.Clone()
	next.Summary.UsageCPUMillis = next.Summary.AllocatableCPUMillis * 90 / 100
	_, cmd := m.Update(SnapshotMsg{Snapshot: next})
	if cmd == nil {
		t.Fatal("expected SnapshotMsg with CPU jump to schedule harmonica animation tick")
	}
	if !m.anyAnimationsActive() {
		t.Fatal("expected OverviewPage gauges (including chart leading edge) to be active")
	}
	for i := 0; i < 120 && m.anyAnimationsActive(); i++ {
		m.stepAllAnimations()
	}
	if m.anyAnimationsActive() {
		t.Fatal("expected all OverviewPage harmonica springs to settle within 120 frames")
	}
}
