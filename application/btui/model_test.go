package btui

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	apprt "github.com/vladimirvivien/ktop/application/runtime"
	"github.com/vladimirvivien/ktop/health"
	"github.com/vladimirvivien/ktop/internal/history"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	itheme "github.com/vladimirvivien/ktop/internal/theme"
	"github.com/vladimirvivien/ktop/metrics"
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

	// Tab from default focus (Kernel Pressure) to Hotspots, then Enter opens Inspector for top hotspot (crash-worker pod).
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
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

	// Verify redesigned Pod [1 Info] displays bordered Insight box, CPU/Memory charts, and embedded Containers table.
	infoView := ansi.Strip(m.View().Content)
	for _, want := range []string{"Insight", "Containers (", "CPU ", "Memory "} {
		if !strings.Contains(infoView, want) {
			t.Fatalf("expected %q in redesigned Pod Inspector [1 Info] view", want)
		}
	}

	// Pressing Enter on a container in [1 Info] jumps directly to [2 Logs] and populates demo log stream.
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "service initialized") {
		t.Fatalf("expected demo logs in Pod Inspector [2 Logs] tab")
	}

	// Switch to Events tab (3) and verify real Snapshot event renders.
	m.Update(tea.KeyPressMsg{Text: "3"})
	view = ansi.Strip(m.View().Content)
	if !strings.Contains(view, "BackOff") {
		t.Fatalf("expected real BackOff event in Pod Inspector [3 Events] tab")
	}

	// Switch to YAML tab (4) and verify YAML renders.
	m.Update(tea.KeyPressMsg{Text: "4"})
	view = ansi.Strip(m.View().Content)
	if !strings.Contains(view, "kind: Pod") {
		t.Fatalf("expected Pod YAML in Inspector [4 YAML] tab")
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

	// Click tab 8 (Devices) on row 2 inside the 3-row bordered tab strip (row 0 is the static info header).
	bounds := bt.TabBarBounds(140, m.tabItems(), true)
	if len(bounds) != 8 {
		t.Fatalf("expected 8 tab bounds at 140 cols, got %d", len(bounds))
	}
	m.Update(tea.MouseClickMsg{X: bounds[7].StartX + 1, Y: 2, Button: tea.MouseLeft})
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

	// Verify Hotspots renders as an aligned table with headers and vertically aligned '·' load separators.
	if !strings.Contains(view, "RESOURCE") || !strings.Contains(view, "LOAD / ISSUE") {
		t.Fatal("expected Hotspots panel to render DataTable column headers")
	}
	var dotCols []int
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(line, "api-server-") || strings.Contains(line, "web-frontend-") {
			if idx := strings.LastIndex(line, "·"); idx >= 0 {
				dotCols = append(dotCols, idx)
			}
		}
	}
	if len(dotCols) >= 2 && dotCols[0] != dotCols[1] {
		t.Fatalf("expected Hotspots LOAD/ISSUE '·' separators to align vertically, got byte offsets %v", dotCols)
	}

	// Verify Disk I/O renders non-zero read rate in the header without duplicate centerline numbers.
	if !strings.Contains(view, "Disk I/O") || !strings.Contains(view, "RD ") || !strings.Contains(view, "WR ") {
		t.Fatal("expected Disk I/O panel with RD/WR axis labels")
	}
	if strings.Contains(view, "R 0B/s") {
		t.Fatal("expected demo Disk I/O read rate to be non-zero")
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
	if !strings.Contains(splashView, "Pre-filling Telemetry") || !strings.Contains(splashView, "Cluster Summary") || !strings.Contains(splashView, splashSpinnerFrames[0]) {
		t.Fatalf("expected full screen + centered prefill toast with spinner, got:\n%s", splashView)
	}
	splashModel.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if splashModel.inSplash() || splashModel.needsSpinner() {
		t.Fatal("expected Enter to skip --prefill toast immediately and stop spinner")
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

func TestNodesAndPodsPages_FilterColumnPickerExpandAndInspect(t *testing.T) {
	m := newDemoRoot(t, bt.ThemeDark, itheme.ColorModeTrueColor)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})

	// Switch to [2] Nodes.
	m.Update(tea.KeyPressMsg{Text: "2"})
	if m.activeIdx != 1 {
		t.Fatalf("expected activeIdx=1 for Nodes, got %d", m.activeIdx)
	}
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "Nodes Summary") || !strings.Contains(view, "worker-us-1a") {
		t.Fatalf("expected Nodes summary and worker-us-1a in Nodes view")
	}

	// Open '/' filter and type "q" — must NOT quit or switch tabs because page.IsEditing() == true.
	m.Update(tea.KeyPressMsg{Text: "/"})
	_, cmd := m.Update(tea.KeyPressMsg{Text: "q"})
	if cmd != nil {
		t.Fatalf("expected typing 'q' inside '/' filter not to emit tea.Quit")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	for _, ch := range "1b" {
		m.Update(tea.KeyPressMsg{Text: string(ch)})
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	filtered := ansi.Strip(m.View().Content)
	if !strings.Contains(filtered, "worker-us-1b") || strings.Contains(filtered, "worker-us-1a") {
		t.Fatalf("expected '/' filter '1b' to isolate worker-us-1b")
	}

	// ESC clears active filter.
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if !strings.Contains(ansi.Strip(m.View().Content), "worker-us-1a") {
		t.Fatal("expected ESC to clear active Nodes filter")
	}

	// '=' opens column picker overlay; ESC closes it.
	m.Update(tea.KeyPressMsg{Text: "="})
	if !strings.Contains(ansi.Strip(m.View().Content), "Columns") {
		t.Fatal("expected '=' to render Columns picker overlay")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})

	// 'x' expands Nodes table full-screen (hides Nodes Summary); ESC collapses.
	m.Update(tea.KeyPressMsg{Text: "x"})
	if strings.Contains(ansi.Strip(m.View().Content), "Nodes Summary") {
		t.Fatal("expected 'x' to collapse Nodes Summary in expanded mode")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if !strings.Contains(ansi.Strip(m.View().Content), "Nodes Summary") {
		t.Fatal("expected ESC to restore Nodes Summary")
	}

	// Switch to [3] Pods, verify live Pods table, open Pod Inspector, and verify LogBatchMsg ingestion.
	m.Update(tea.KeyPressMsg{Text: "3"})
	if m.activeIdx != 2 {
		t.Fatalf("expected activeIdx=2 for Pods, got %d", m.activeIdx)
	}
	podsView := ansi.Strip(m.View().Content)
	if !strings.Contains(podsView, "Pods Summary") || !strings.Contains(podsView, "api-server") {
		t.Fatalf("expected Pods summary and api-server in Pods view")
	}

	_, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected Enter on Pods table to emit OpenInspectorMsg")
	}
	m.Update(cmd())
	if m.inspector == nil || m.inspector.target.Kind != InspectorPod {
		t.Fatal("expected Pod InspectorModal to open from Pods table")
	}
	// Switch to [2 Logs] and inject a live LogBatchMsg matching streamID.
	m.Update(tea.KeyPressMsg{Text: "2"})
	m.Update(LogBatchMsg{
		StreamID: m.inspector.logStreamID,
		Lines:    []string{"2026-12-26T22:55:00Z ERROR live-batched-log-line"},
	})
	if !strings.Contains(ansi.Strip(m.View().Content), "live-batched-log-line") {
		t.Fatal("expected LogBatchMsg lines to render in Pod Inspector Logs tab")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
}

func TestWorkloadsPage_GridFocusExpandAndInspectorSwap(t *testing.T) {
	m := newDemoRoot(t, bt.ThemeDark, itheme.ColorModeTrueColor)
	m.Update(tea.WindowSizeMsg{Width: 150, Height: 42})

	// Switch to [4] Workloads.
	m.Update(tea.KeyPressMsg{Text: "4"})
	if m.activeIdx != 3 {
		t.Fatalf("expected activeIdx=3 for Workloads, got %d", m.activeIdx)
	}
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"Deployments", "StatefulSets", "DaemonSets", "Jobs", "api-server", "vllm-inference", "node-exporter", "nightly-rollup"} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected %q in Workloads 2x2 grid", want)
		}
	}

	// Open Workload Inspector on selected Deployment, drill into [2 Pods] -> inline Pod -> ESC back to Workload.
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected Enter on Deployment to open Workload Inspector")
	}
	m.Update(cmd())
	if m.inspector == nil || m.inspector.target.Kind != InspectorWorkload || m.inspector.target.WorkloadKind != "Deployment" {
		t.Fatalf("expected Deployment Inspector, got %+v", m.inspector)
	}
	m.Update(tea.KeyPressMsg{Text: "2"}) // Owned Pods tab
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.inspector.target.Kind != InspectorPod || m.inspector.parent == nil || m.inspector.parent.Kind != InspectorWorkload {
		t.Fatalf("expected inline Workload -> Pod swap, got %+v", m.inspector)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.inspector == nil || m.inspector.target.Kind != InspectorWorkload || m.inspector.parent != nil {
		t.Fatalf("expected ESC to return to parent Workload Inspector, got %+v", m.inspector)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.inspector != nil {
		t.Fatal("expected second ESC to close modal")
	}

	// Responsive geometry across all 8 tabs (1..8) at 80x24, 120x35, 180x50.
	for _, tabKey := range []string{"1", "2", "3", "4", "5", "6", "7", "8"} {
		m.Update(tea.KeyPressMsg{Text: tabKey})
		for _, sz := range [][2]int{{80, 24}, {120, 35}, {180, 50}} {
			m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			lines := strings.Split(m.View().Content, "\n")
			if len(lines) != sz[1] {
				t.Fatalf("tab=%s size=%dx%d: got %d lines, want %d", tabKey, sz[0], sz[1], len(lines), sz[1])
			}
			for i, line := range lines {
				if w := lipgloss.Width(line); w != sz[0] {
					t.Fatalf("tab=%s size=%dx%d line %d width = %d, want %d", tabKey, sz[0], sz[1], i, w, sz[0])
				}
			}
		}
	}
}

func TestStorageNetworkEventsDevices_AndGlobalOverlays(t *testing.T) {
	m := newDemoRoot(t, bt.ThemeDark, itheme.ColorModeTrueColor)
	m.Update(tea.WindowSizeMsg{Width: 150, Height: 42})

	// [5] Storage: PVCs with high-fill + PVs + PVC Inspector.
	m.Update(tea.KeyPressMsg{Text: "5"})
	sView := ansi.Strip(m.View().Content)
	for _, want := range []string{"Storage Summary", "redis-wal-0", "88.4%", "pv-fast-01"} {
		if !strings.Contains(sView, want) {
			t.Fatalf("expected %q in Storage view", want)
		}
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected Enter on PVC to open PVC Inspector")
	}
	m.Update(cmd())
	if m.inspector == nil || m.inspector.target.Kind != InspectorPVC {
		t.Fatalf("expected InspectorPVC, got %+v", m.inspector)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})

	// [6] Network: Services (0-endpoint alert) + Ingresses + Service Inspector.
	m.Update(tea.KeyPressMsg{Text: "6"})
	nView := ansi.Strip(m.View().Content)
	for _, want := range []string{"Network Summary", "api-server-svc", "orphan-webhook-svc", "api-ingress"} {
		if !strings.Contains(nView, want) {
			t.Fatalf("expected %q in Network view", want)
		}
	}
	_, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected Enter on Service to open Service Inspector")
	}
	m.Update(cmd())
	if m.inspector == nil || m.inspector.target.Kind != InspectorService {
		t.Fatalf("expected InspectorService, got %+v", m.inspector)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})

	// [7] Events: warnings-only 'w', pause 'f' with pending count, Event Inspector + 'g' jump to Pod.
	m.Update(tea.KeyPressMsg{Text: "7"})
	eView := ansi.Strip(m.View().Content)
	if !strings.Contains(eView, "Events Summary") || !strings.Contains(eView, "BackOff") {
		t.Fatal("expected Events Summary and BackOff in Events view")
	}
	m.Update(tea.KeyPressMsg{Text: "w"})
	if !strings.Contains(ansi.Strip(m.View().Content), "[WARN ONLY]") {
		t.Fatal("expected [WARN ONLY] badge after pressing 'w'")
	}
	m.Update(tea.KeyPressMsg{Text: "f"})
	next := m.snap.Clone()
	next.Events.Items = append(next.Events.Items, snapshot.EventData{
		UID:       "new-evt-1",
		Namespace: "prod",
		Name:      "new-evt",
		Type:      "Warning",
		Reason:    "OOMKilling",
		Message:   "Container exceeded memory limit",
		LastSeen:  time.Now(),
	})
	m.Update(SnapshotMsg{Snapshot: next})
	if !strings.Contains(ansi.Strip(m.View().Content), "[PAUSED +1 new]") {
		t.Fatalf("expected [PAUSED +1 new] pending badge while Events frozen")
	}
	m.Update(tea.KeyPressMsg{Text: "f"}) // unfreeze

	// Open Event Inspector and press 'g' to jump inline into involved object (and ESC back).
	_, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected Enter on Event to open Event Inspector")
	}
	m.Update(cmd())
	if m.inspector == nil || m.inspector.target.Kind != InspectorEvent {
		t.Fatalf("expected InspectorEvent, got %+v", m.inspector)
	}
	m.Update(tea.KeyPressMsg{Text: "g"})
	if m.inspector.parent == nil || m.inspector.parent.Kind != InspectorEvent {
		t.Fatalf("expected 'g' in Event Inspector to jump inline into involved resource")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.inspector == nil || m.inspector.target.Kind != InspectorEvent {
		t.Fatalf("expected ESC to return to parent Event Inspector")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})

	// [8] Devices: DRA + Extended pools & consumers, ResourceSlice Inspector, plus CPU-only empty state.
	m.Update(tea.KeyPressMsg{Text: "8"})
	dView := ansi.Strip(m.View().Content)
	for _, want := range []string{"Devices Summary", "gpu.nvidia.com", "nvidia.com/gpu", "gpu-l4-claim"} {
		if !strings.Contains(dView, want) {
			t.Fatalf("expected %q in Devices view", want)
		}
	}
	_, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected Enter on Extended DevicePool to open Node Inspector")
	}
	m.Update(cmd())
	if m.inspector == nil || m.inspector.target.Kind != InspectorNode {
		t.Fatalf("expected InspectorNode for Extended pool, got %+v", m.inspector)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	_, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected Enter on DRA DevicePool to open ResourceSlice Inspector")
	}
	m.Update(cmd())
	if m.inspector == nil || m.inspector.target.Kind != InspectorDevice {
		t.Fatalf("expected InspectorDevice for DRA pool, got %+v", m.inspector)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	cpuOnlySnap := m.snap.Clone()
	cpuOnlySnap.Devices = &snapshot.DevicesData{}
	m.Update(SnapshotMsg{Snapshot: cpuOnlySnap})
	if !strings.Contains(ansi.Strip(m.View().Content), "CPU-Only Cluster") {
		t.Fatal("expected CPU-Only Cluster empty state when no devices exist")
	}

	// '?' Help overlay open & close.
	m.Update(tea.KeyPressMsg{Text: "?"})
	if !strings.Contains(ansi.Strip(m.View().Content), "ktop Help") {
		t.Fatal("expected '?' to open Help modal")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})

	// 'N' Global Namespace picker filters & scopes all workspaces.
	m.Update(tea.KeyPressMsg{Text: "N"})
	if !strings.Contains(ansi.Strip(m.View().Content), "Switch Namespace") {
		t.Fatal("expected 'N' to open Switch Namespace modal")
	}
	for _, ch := range "prod" {
		m.Update(tea.KeyPressMsg{Text: string(ch)})
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.namespace != "prod" {
		t.Fatalf("expected namespace to switch to 'prod', got %q", m.namespace)
	}
	m.Update(tea.KeyPressMsg{Text: "3"}) // Pods tab should now hide non-prod pods
	scopedPods := ansi.Strip(m.View().Content)
	if !strings.Contains(scopedPods, "api-server-") || strings.Contains(scopedPods, "crash-worker-") {
		t.Fatal("expected global namespace 'prod' to scope Pods table to prod only")
	}
}

func TestOverviewTabularModeAndConsistencyAudit(t *testing.T) {
	m := newDemoRoot(t, bt.ThemeDark, itheme.ColorModeTrueColor)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})

	// Press 'v' on [1] Overview to switch from Telemetry Wall (charts) to Classic Tabular (tables).
	m.Update(tea.KeyPressMsg{Text: "v"})
	tabView := ansi.Strip(m.View().Content)
	for _, want := range []string{"Cluster Summary", "Nodes (", "Pods (", "worker-us-1a", "api-server-"} {
		if !strings.Contains(tabView, want) {
			t.Fatalf("expected %q in tabular Overview mode", want)
		}
	}
	if strings.Contains(tabView, "Kernel Pressure") {
		t.Fatal("expected Telemetry Wall Kernel Pressure panel to hide in tabular Overview mode")
	}

	// Responsive geometry across 80x24, 120x35, 180x50, 240x70 in tabular Overview mode.
	for _, sz := range [][2]int{{80, 24}, {120, 35}, {180, 50}, {240, 70}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		lines := strings.Split(m.View().Content, "\n")
		if len(lines) != sz[1] {
			t.Fatalf("tabular overview %dx%d: got %d lines, want %d", sz[0], sz[1], len(lines), sz[1])
		}
		for i, line := range lines {
			if w := lipgloss.Width(line); w != sz[0] {
				t.Fatalf("tabular overview %dx%d line %d width = %d, want %d", sz[0], sz[1], i, w, sz[0])
			}
		}
	}
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})

	// Verify tabular Overview updates live node metrics identically to [2] Nodes
	// even when the top Hotspot stays unchanged between snapshots.
	updated := m.snap.Clone()
	for i := range updated.Nodes {
		if updated.Nodes[i].Name == "worker-us-1a" {
			updated.Nodes[i].UsageCPUMillis = updated.Nodes[i].AllocatableCPUMillis * 95 / 100
		}
	}
	m.Update(SnapshotMsg{Snapshot: updated})
	ovTabView := ansi.Strip(m.View().Content)
	if !strings.Contains(ovTabView, "95%") {
		t.Fatal("expected tabular Overview Nodes table to reflect live 95% CPU update")
	}

	// Tab switches focus from Nodes to Pods; 'x' expands Pods; Esc restores.
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m.Update(tea.KeyPressMsg{Text: "x"})
	if !strings.Contains(ansi.Strip(m.View().Content), "[EXPANDED]") {
		t.Fatal("expected 'x' to expand focused table in tabular Overview")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if strings.Contains(ansi.Strip(m.View().Content), "[EXPANDED]") {
		t.Fatal("expected Esc to restore expanded table in tabular Overview")
	}

	// Enter opens Pod Inspector; verify single 'esc' label (no duplicate modal border 'esc ✕');
	// 'v' jumps directly to YAML tab; 'q' quits immediately from open Inspector when not text-editing.
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected Enter on focused Pods table in tabular Overview to open Pod Inspector")
	}
	m.Update(cmd())
	if m.inspector == nil || m.inspector.target.Kind != InspectorPod {
		t.Fatalf("expected InspectorPod, got %+v", m.inspector)
	}
	modalView := ansi.Strip(m.View().Content)
	if strings.Contains(modalView, "esc ✕") {
		t.Fatal("expected Inspector modal top-right to render clean '✕' without duplicate 'esc ✕'")
	}
	m.Update(tea.KeyPressMsg{Text: "v"})
	if !strings.Contains(ansi.Strip(m.View().Content), "kind: Pod") {
		t.Fatal("expected 'v' inside InspectorModal to jump straight to YAML tab")
	}
	_, quitFromModal := m.Update(tea.KeyPressMsg{Text: "q"})
	if quitFromModal == nil {
		t.Fatal("expected 'q' inside non-editing InspectorModal to quit ktop immediately")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})

	// Press 'v' again on Overview to return to Telemetry Wall charts.
	m.Update(tea.KeyPressMsg{Text: "v"})
	if !strings.Contains(ansi.Strip(m.View().Content), "Kernel Pressure") {
		t.Fatal("expected 'v' to switch Overview back to Telemetry Wall charts")
	}

	// Lowercase 'a' on [3] Pods sorts by AGE without toggling animations; uppercase 'A' toggles animations.
	m.Update(tea.KeyPressMsg{Text: "3"})
	animBefore := m.animations
	m.Update(tea.KeyPressMsg{Text: "a"})
	if m.animations != animBefore {
		t.Fatal("expected lowercase 'a' on Pods table to sort by AGE, not toggle animations")
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "sort AGE") {
		t.Fatal("expected lowercase 'a' on Pods table to activate AGE sort")
	}
	m.Update(tea.KeyPressMsg{Text: "A"})
	if m.animations == animBefore {
		t.Fatal("expected uppercase 'A' to toggle animations")
	}

	// F1 toggles Help overlay just like '?'; 'q' quits immediately from Help.
	m.Update(tea.KeyPressMsg{Code: tea.KeyF1})
	if !m.helpOpen || !strings.Contains(ansi.Strip(m.View().Content), "ktop Help") {
		t.Fatal("expected F1 to open Help modal")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyF1})
	if m.helpOpen {
		t.Fatal("expected second F1 to close Help modal")
	}

	// Esc stack behavior: from [3] Pods, Esc jumps back to [1] Overview;
	// at bottom of stack ([1] Overview), first Esc shows quit prompt toast and second Esc quits.
	_, escBack := m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if escBack != nil || m.activeIdx != 0 {
		t.Fatalf("expected Esc on [3] Pods to jump back to [1] Overview without quitting, activeIdx=%d", m.activeIdx)
	}
	_, escFirst := m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if !m.escQuitPending || !m.toastShown || !strings.Contains(ansi.Strip(m.View().Content), "Press Esc again to quit") {
		t.Fatal("expected first Esc at Overview to display 'Press Esc again to quit' toast")
	}
	if escFirst == nil {
		t.Fatal("expected first Esc quit prompt toast to schedule TTL expiry tick")
	}
	// Pressing another key (e.g. '2') cancels double-Esc quit prompt and switches tab.
	m.Update(tea.KeyPressMsg{Text: "2"})
	if m.escQuitPending || m.activeIdx != 1 {
		t.Fatalf("expected non-Esc key to cancel quit prompt and navigate to tab 2, escQuitPending=%v activeIdx=%d", m.escQuitPending, m.activeIdx)
	}
	// Esc back to Overview, then double-Esc quits immediately.
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	_, escQuit := m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if escQuit == nil {
		t.Fatal("expected second Esc at bottom of stack to emit tea.Quit")
	}
	// Clear pending state for subsequent toast checks.
	m.escQuitPending = false
	m.toastShown = false
	_, qCmd := m.Update(tea.KeyPressMsg{Text: "q"})
	if qCmd == nil {
		t.Fatal("expected 'q' to emit tea.Quit")
	}

	// Centered blocking warning/error toast blocks tab switching until dismissed with Esc/Enter.
	m.Update(ToastMsg{
		Opts: bt.ToastOpts{
			Level:   bt.ToastError,
			Title:   "Metrics Unavailable",
			Message: "prometheus connection failed",
			Hint:    "Press Esc or Enter to dismiss",
		},
	})
	if !m.toastShown {
		t.Fatal("expected blocking error toast to be shown")
	}
	prevIdx := m.activeIdx
	m.Update(tea.KeyPressMsg{Text: "1"})
	if m.activeIdx != prevIdx || !m.toastShown {
		t.Fatal("expected blocking error toast to swallow non-dismiss keys like '1'")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.toastShown {
		t.Fatal("expected Esc to dismiss blocking error toast")
	}

	// Quick info/success toast dismisses early on any key.
	m.Update(ToastMsg{
		Opts: bt.ToastOpts{
			Level:   bt.ToastSuccess,
			Title:   "Copied",
			Message: "pod/api-server",
		},
		TTL: 1500 * time.Millisecond,
	})
	if !m.toastShown {
		t.Fatal("expected confirmation toast to be shown")
	}
	m.Update(tea.KeyPressMsg{Text: " "})
	if m.toastShown {
		t.Fatal("expected quick confirmation toast to dismiss early on space/any key")
	}

	// Strict zero-color ANSI check under ColorModeNone / monochrome across all 8 tabs.
	mono := newDemoRoot(t, bt.ThemeMonochrome, itheme.ColorModeNone)
	mono.Update(tea.WindowSizeMsg{Width: 120, Height: 35})
	for _, tabKey := range []string{"1", "2", "3", "4", "5", "6", "7", "8"} {
		mono.Update(tea.KeyPressMsg{Text: tabKey})
		out := mono.View().Content
		if strings.Contains(out, "\x1b[38;") || strings.Contains(out, "\x1b[48;") {
			t.Fatalf("tab %s under ColorModeNone emitted RGB/256 ANSI color escapes", tabKey)
		}
	}
}

func TestRootModel_StartupOfflineToastAndRecovery(t *testing.T) {
	var retried atomic.Bool
	m := NewRootModel(RootConfig{
		ThemePreset:    bt.ThemeDark,
		ColorMode:      itheme.ColorModeTrueColor,
		ClusterContext: "minikube",
		ClusterUser:    "minikube",
		Namespace:      "all",
		Animations:     false,
		OnReconnect:    func() { retried.Store(true) },
	})
	m.Update(tea.WindowSizeMsg{Width: 130, Height: 38})

	// Simulate API unreachable right at startup (before any snapshot arrives).
	m.Update(APIHealthMsg{State: health.APIUnhealthy, Message: "Waiting for Kubernetes API (attempt 1/5)..."})
	if m.inSplash() {
		t.Fatal("expected full app chrome (not splash) while waiting on unreachable Kubernetes API")
	}
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"Context: minikube", "1 Overview", "API Reconnecting", "attempt 1/5"} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected %q in startup offline view", want)
		}
	}

	// Exhausted startup retries -> APIDisconnected toast, 'R' triggers retry callback.
	m.Update(APIHealthMsg{State: health.APIDisconnected, Message: "connection refused"})
	if !strings.Contains(ansi.Strip(m.View().Content), "API Disconnected") {
		t.Fatal("expected API Disconnected modal toast")
	}
	m.Update(tea.KeyPressMsg{Text: "R"})
	if !retried.Load() {
		t.Fatal("expected 'R' during startup API Disconnected toast to invoke reconnect callback")
	}

	// Verify all 8 tabs render cleanly with zero panic even while snap == nil (after dismissing toast).
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	for _, tabKey := range []string{"1", "2", "3", "4", "5", "6", "7", "8"} {
		m.Update(tea.KeyPressMsg{Text: tabKey})
		lines := strings.Split(m.View().Content, "\n")
		if len(lines) != 38 {
			t.Fatalf("offline tab %s: got %d lines, want 38", tabKey, len(lines))
		}
	}

	// Simulate successful recovery: ClusterConnectedMsg + APIHealthy + live SnapshotMsg.
	m.Update(ClusterConnectedMsg{Context: "minikube", User: "minikube", MetricsHealthy: true})
	m.Update(APIHealthMsg{State: health.APIHealthy, Message: "Connected to Kubernetes API"})
	hist := history.NewStore(history.DefaultMaxSamples)
	_, snap := NewDemoGenerator(hist)
	m.Update(SnapshotMsg{Snapshot: snap})
	m.Update(tea.KeyPressMsg{Text: "1"})
	if m.apiState != health.APIHealthy {
		t.Fatalf("expected APIHealthy after recovery, got %v", m.apiState)
	}
}

func TestApp_StartupExponentialBackoffSchedule(t *testing.T) {
	want := []time.Duration{
		2 * time.Second,
		4 * time.Second,
		8 * time.Second,
		16 * time.Second,
		32 * time.Second,
	}
	for i, w := range want {
		if got := health.BackoffForAttempt(health.DefaultBaseBackoff, i+1); got != w {
			t.Fatalf("BackoffForAttempt(2s, %d) = %v, want %v", i+1, got, w)
		}
	}
}

func TestRootModel_BackendAndThemeMatrixDegradation(t *testing.T) {
	themes := []struct {
		name bt.ThemeName
		mode itheme.ColorMode
	}{
		{bt.ThemeDark, itheme.ColorModeTrueColor},
		{bt.ThemeLight, itheme.ColorModeTrueColor},
		{bt.ThemeANSI, itheme.ColorMode16},
		{bt.ThemeMonochrome, itheme.ColorModeNone},
	}

	backends := []struct {
		name         string
		metricsName  string
		hasUsage     bool
		hasNetDisk   bool
		expectNoMet  bool
		expectNetNA  bool
		expectDiskNA bool
	}{
		{name: "prometheus", metricsName: "prometheus", hasUsage: true, hasNetDisk: true},
		{name: "metrics-server", metricsName: "metrics-server", hasUsage: true, hasNetDisk: false, expectNetNA: true, expectDiskNA: true},
		{name: "none", metricsName: "none", hasUsage: false, hasNetDisk: false, expectNoMet: true, expectNetNA: true, expectDiskNA: true},
	}

	const W, H = 120, 35
	for _, be := range backends {
		for _, th := range themes {
			hist := history.NewStore(history.DefaultMaxSamples)
			_, base := NewDemoGenerator(hist)
			snap := base.Clone()
			snap.Cluster.MetricsSource = be.metricsName
			snap.Summary.HasUsageCPU = be.hasUsage
			snap.Summary.HasUsageMemory = be.hasUsage
			if !be.hasUsage {
				snap.Summary.UsageCPUMillis = 0
				snap.Summary.UsageMemoryBytes = 0
				for i := range snap.Nodes {
					snap.Nodes[i].HasUsageCPU = false
					snap.Nodes[i].HasUsageMemory = false
					snap.Nodes[i].UsageCPUMillis = 0
					snap.Nodes[i].UsageMemoryBytes = 0
				}
			}
			if !be.hasNetDisk {
				snap.Summary.NetworkRxRateBytesPerS = 0
				snap.Summary.NetworkTxRateBytesPerS = 0
				snap.Summary.DiskReadRateBytesPerS = 0
				snap.Summary.DiskWriteRateBytesPerS = 0
				if snap.Storage != nil {
					snap.Storage.Summary.DiskReadRateBytesPerS = 0
					snap.Storage.Summary.DiskWriteRateBytesPerS = 0
				}
				if snap.Network != nil {
					snap.Network.Summary.ClusterRxRateBytesPerS = 0
					snap.Network.Summary.ClusterTxRateBytesPerS = 0
					snap.Network.Summary.DropsPerSec = 0
					snap.Network.Summary.ErrorsPerSec = 0
					snap.Network.Summary.HasMetrics = false
				}
			}

			m := NewRootModel(RootConfig{
				ThemePreset: th.name,
				ColorMode:   th.mode,
				Namespace:   "all",
				Animations:  false,
				DemoMode:    true,
				History:     hist,
				InitialSnap: snap,
			})
			m.Update(tea.WindowSizeMsg{Width: W, Height: H})

			for _, tabKey := range []string{"1", "2", "3", "4", "5", "6", "7", "8"} {
				m.Update(tea.KeyPressMsg{Text: tabKey})
				raw := m.View().Content
				lines := strings.Split(raw, "\n")
				if len(lines) != H {
					t.Fatalf("backend=%s theme=%s tab=%s: got %d lines, want %d", be.name, th.name, tabKey, len(lines), H)
				}
				for i, line := range lines {
					if w := lipgloss.Width(line); w != W {
						t.Fatalf("backend=%s theme=%s tab=%s line %d width=%d, want %d", be.name, th.name, tabKey, i, w, W)
					}
				}
				if th.mode == itheme.ColorModeNone && (strings.Contains(raw, "\x1b[38;") || strings.Contains(raw, "\x1b[48;")) {
					t.Fatalf("backend=%s theme=%s tab=%s: emitted ANSI color escape under ColorModeNone", be.name, th.name, tabKey)
				}

				plain := ansi.Strip(raw)
				switch tabKey {
				case "1":
					if be.expectNoMet {
						if !strings.Contains(plain, "CPU(REQ)") || !strings.Contains(plain, "MEM(REQ)") {
							t.Fatalf("backend=%s tab=1: expected Overview locked to tabular view with CPU(REQ)/MEM(REQ)", be.name)
						}
					}
				case "2":
					if be.expectNoMet && (!strings.Contains(plain, "CPU Req") || !strings.Contains(plain, "CPU(REQ)")) {
						t.Fatalf("backend=%s tab=2: expected requested resource allocation in Nodes Summary & table", be.name)
					}
				case "3":
					if be.expectNoMet && (!strings.Contains(plain, "CPU Req") || !strings.Contains(plain, "MEM(REQ)")) {
						t.Fatalf("backend=%s tab=3: expected requested resource allocation in Pods Summary & table", be.name)
					}
				case "4":
					if !strings.Contains(plain, "Workloads Summary") || !strings.Contains(plain, "Deployments") {
						t.Fatalf("backend=%s tab=4: expected bordered Workloads Summary with full resource names", be.name)
					}
				case "5":
					if be.expectDiskNA && strings.Contains(plain, "Disk R ") {
						t.Fatalf("backend=%s tab=5: expected Disk R/W rates to be omitted when Prometheus is inactive", be.name)
					}
				case "6":
					if be.expectNetNA && !strings.Contains(plain, "Traffic n/a (requires Prometheus)") {
						t.Fatalf("backend=%s tab=6: expected 'Traffic n/a (requires Prometheus)' in Network Summary", be.name)
					}
				}
			}

			// Verify tabular Overview ('v') also maintains exact geometry across all backends and themes.
			m.Update(tea.KeyPressMsg{Text: "1"})
			m.Update(tea.KeyPressMsg{Text: "v"})
			lines := strings.Split(m.View().Content, "\n")
			if len(lines) != H {
				t.Fatalf("backend=%s theme=%s tabular-overview: got %d lines, want %d", be.name, th.name, len(lines), H)
			}
		}
	}
}

func TestRootModel_PolishDetails_NamespaceScopedPodsAndEnrichedInspectors(t *testing.T) {
	hist := history.NewStore(history.DefaultMaxSamples)
	_, base := NewDemoGenerator(hist)
	snap := base.Clone()

	// Ensure a pod has mounted volume usage + disruption reason, and a deployment has a matching PDB.
	if len(snap.Pods) > 0 {
		snap.Pods[0].DisruptionReason = "Evicted: node pressure"
		snap.Pods[0].VolumeUsages = []snapshot.PodVolumeUsageData{
			{PVCName: "data-pvc-0", UsedBytes: 9 * 1024 * 1024 * 1024, CapacityBytes: 10 * 1024 * 1024 * 1024, FillPct: 90.0, HasUsage: true},
		}
	}
	if snap.Workloads != nil && len(snap.Workloads.Deployments) > 0 {
		dep := snap.Workloads.Deployments[0]
		if snap.Governance == nil {
			snap.Governance = &snapshot.GovernanceData{Available: true}
		}
		snap.Governance.PDBs = append(snap.Governance.PDBs, snapshot.PDBData{
			Namespace:          dep.Namespace,
			Name:               dep.Name + "-pdb",
			CurrentHealthy:     2,
			DesiredHealthy:     2,
			ExpectedPods:       2,
			DisruptionsAllowed: 1,
		})
	}

	m := NewRootModel(RootConfig{
		ThemePreset: bt.ThemeDark,
		ColorMode:   itheme.ColorModeTrueColor,
		Namespace:   "all",
		Animations:  false,
		DemoMode:    true,
		History:     hist,
		InitialSnap: snap,
	})
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})

	// Scope to "kube-system" and check Pods Summary reflects only kube-system pods, not all cluster pods.
	m.Update(tea.KeyPressMsg{Text: "3"})
	allPlain := ansi.Strip(m.View().Content)
	if !strings.Contains(allPlain, "Restarts") || !strings.Contains(allPlain, "Containers") {
		t.Fatal("expected spelled-out Restarts and Containers labels in Pods Summary")
	}
	m.setNamespace("kube-system")
	scopedPlain := ansi.Strip(m.View().Content)
	if !strings.Contains(scopedPlain, "namespace kube-system") {
		t.Fatal("expected Pods Summary scope to reflect active namespace kube-system")
	}
	if allPlain == scopedPlain {
		t.Fatal("expected Pods Summary counts to update when scoped to kube-system")
	}

	// Open Pod Inspector for snap.Pods[0] and confirm Disruption + PVCs appear in [Info].
	m.setNamespace("all")
	pod0 := snap.Pods[0]
	m.Update(OpenInspectorMsg{Target: InspectorTarget{Kind: InspectorPod, Namespace: pod0.Namespace, Name: pod0.Name}})
	podView := ansi.Strip(m.View().Content)
	for _, want := range []string{"Disruption", "Evicted: node pressure", "PVCs", "data-pvc-0", "90%"} {
		if !strings.Contains(podView, want) {
			t.Fatalf("expected %q in enriched Pod Inspector [Info]", want)
		}
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})

	// Open Workload Inspector for snap.Workloads.Deployments[0] and confirm matching PDB appears in [Info].
	if snap.Workloads != nil && len(snap.Workloads.Deployments) > 0 {
		dep := snap.Workloads.Deployments[0]
		m.Update(OpenInspectorMsg{Target: InspectorTarget{
			Kind:         InspectorWorkload,
			WorkloadKind: "Deployment",
			Namespace:    dep.Namespace,
			Name:         dep.Name,
		}})
		wrkView := ansi.Strip(m.View().Content)
		if !strings.Contains(wrkView, dep.Name+"-pdb") {
			t.Fatalf("expected matching PDB %q in Workload Inspector [Info]", dep.Name+"-pdb")
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	}
}

func TestRootModel_StartupToastMetricsServerFallbackAndNoneLock(t *testing.T) {
	var skipped atomic.Bool
	m := NewRootModel(RootConfig{
		ThemePreset:        bt.ThemeDark,
		ColorMode:          itheme.ColorModeTrueColor,
		ClusterContext:     "dev-cluster",
		ClusterUser:        "alice",
		MetricsSource:      "metrics-server",
		Namespace:          "all",
		Animations:         true,
		OnSkipMetricsRetry: func() { skipped.Store(true) },
	})
	m.Update(tea.WindowSizeMsg{Width: 130, Height: 38})

	// 1. Startup immediately draws full screen with centered startup toast + animated spinner.
	startView := ansi.Strip(m.View().Content)
	for _, want := range []string{"Context: dev-cluster", "1 Overview", "Cluster Summary", "Starting ktop", "Connecting to cluster...", splashSpinnerFrames[0]} {
		if !strings.Contains(startView, want) {
			t.Fatalf("expected %q on immediate startup screen + toast", want)
		}
	}

	// 2. Metrics-server retry during startup updates the same unified "Starting ktop" toast with spinner; Esc skips immediately.
	m.Update(MetricsRetryMsg{Source: "metrics-server", Attempt: 1, MaxRetries: 3, Delay: 2 * time.Second})
	retryView := ansi.Strip(m.View().Content)
	for _, want := range []string{"Starting ktop", "retry 1/3 in 2s", "Press Esc or Enter to switch to metrics=none"} {
		if !strings.Contains(retryView, want) {
			t.Fatalf("expected %q in unified startup metrics-server retry toast", want)
		}
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if !skipped.Load() {
		t.Fatal("expected Esc during metrics-server retry toast to invoke OnSkipMetricsRetry")
	}

	// 3. Fallback to metrics=none displays disconnection toast and locks Overview to tabular view.
	m.Update(ClusterConnectedMsg{Context: "dev-cluster", User: "alice", MetricsSource: "none", MetricsHealthy: false})
	m.Update(MetricsFallbackMsg{Source: "metrics-server", Message: "metrics-server unavailable — falling back to metrics=none (showing requests)"})
	fbView := ansi.Strip(m.View().Content)
	if !strings.Contains(fbView, "Metrics Server Disconnected") || !strings.Contains(fbView, "falling back") || !strings.Contains(fbView, "metrics=none") {
		t.Fatalf("expected disconnection fallback toast when metrics-server falls back to none, got:\n%s", fbView)
	}
	// Dismiss fallback toast.
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})

	// Feed a metrics=none snapshot and confirm Overview is locked to tabular mode ('v' does not switch to charts)
	// and displays requested resource allocation in Nodes/Pods and Inspectors.
	hist := history.NewStore(history.DefaultMaxSamples)
	_, base := NewDemoGenerator(hist)
	noneSnap := base.Clone()
	noneSnap.Cluster.MetricsSource = "none"
	noneSnap.Summary.HasUsageCPU = false
	noneSnap.Summary.HasUsageMemory = false
	noneSnap.Summary.UsageCPUMillis = 0
	noneSnap.Summary.UsageMemoryBytes = 0
	for i := range noneSnap.Nodes {
		noneSnap.Nodes[i].HasUsageCPU = false
		noneSnap.Nodes[i].HasUsageMemory = false
		noneSnap.Nodes[i].UsageCPUMillis = 0
		noneSnap.Nodes[i].UsageMemoryBytes = 0
	}
	for i := range noneSnap.Pods {
		noneSnap.Pods[i].UsageCPUMillis = 0
		noneSnap.Pods[i].UsageMemoryBytes = 0
	}
	m.Update(SnapshotMsg{Snapshot: noneSnap})

	ov := m.pages[0].(*OverviewPage)
	if ov.Mode() != "tables" {
		t.Fatalf("expected Overview mode=tables when metrics=none, got %q", ov.Mode())
	}
	m.Update(tea.KeyPressMsg{Text: "v"})
	if ov.Mode() != "tables" {
		t.Fatalf("expected 'v' toggle to remain locked in tables mode when metrics=none, got %q", ov.Mode())
	}
	ovPlain := ansi.Strip(m.View().Content)
	if !strings.Contains(ovPlain, "CPU(REQ)") || !strings.Contains(ovPlain, "MEM(REQ)") {
		t.Fatal("expected tabular Overview under metrics=none to label CPU(REQ) and MEM(REQ)")
	}

	// Open Node Inspector and verify requested CPU/Memory display under metrics=none.
	m.Update(OpenInspectorMsg{Target: InspectorTarget{Kind: InspectorNode, Name: noneSnap.Nodes[0].Name}})
	nodeInsp := ansi.Strip(m.View().Content)
	if !strings.Contains(nodeInsp, "CPU Req") || !strings.Contains(nodeInsp, "metrics disabled") {
		t.Fatal("expected Node Inspector under metrics=none to show CPU Req and metrics disabled")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
}

func TestRootModel_MidSessionMetricsServerDisconnectAndDismiss(t *testing.T) {
	var skipped atomic.Bool
	hist := history.NewStore(history.DefaultMaxSamples)
	_, base := NewDemoGenerator(hist)
	liveSnap := base.Clone()
	liveSnap.Cluster.MetricsSource = "metrics-server"

	m := NewRootModel(RootConfig{
		ThemePreset:        bt.ThemeDark,
		ColorMode:          itheme.ColorModeTrueColor,
		ClusterContext:     "minikube",
		ClusterUser:        "minikube",
		MetricsSource:      "metrics-server",
		MetricsHealthy:     true,
		Namespace:          "all",
		Animations:         true,
		History:            hist,
		InitialSnap:        liveSnap,
		OnSkipMetricsRetry: func() { skipped.Store(true) },
	})
	m.Update(tea.WindowSizeMsg{Width: 130, Height: 38})

	// Starts in charts mode with live metrics-server.
	ov := m.pages[0].(*OverviewPage)
	if ov.Mode() != "charts" {
		t.Fatalf("expected initial Overview mode=charts for active metrics-server, got %q", ov.Mode())
	}

	// Initial startup MetricsTransitionConnected is absorbed into the unified
	// startup toast (no separate "Metrics Connected" popup on normal launch).
	m.Update(MetricsHealthMsg{
		Healthy:    true,
		Transition: apprt.MetricsTransitionConnected,
		Info:       metrics.SourceInfo{Type: "metrics-server"},
	})
	if m.toastShown {
		t.Fatal("expected normal initial startup MetricsTransitionConnected not to pop a second toast")
	}

	// Mid-session metrics-server disconnect kicks off exponential backoff retry toast.
	m.Update(MetricsRetryMsg{Source: "metrics-server", Attempt: 1, MaxRetries: 3, Delay: 2 * time.Second})
	retryPlain := ansi.Strip(m.View().Content)
	for _, want := range []string{"metrics-server (retrying)", "Metrics Server Unavailable", "retry 1/3 in 2s"} {
		if !strings.Contains(retryPlain, want) {
			t.Fatalf("expected %q during mid-session metrics-server retry", want)
		}
	}

	// User dismisses retry modal with Esc -> immediately shows unavailable (none),
	// locks Overview to tabular mode, and displays requested CPU(REQ)/MEM(REQ).
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if !skipped.Load() {
		t.Fatal("expected Esc dismissal during mid-session retry to signal skip")
	}
	if m.toastShown {
		t.Fatal("expected Esc to close retry modal")
	}
	if ov.Mode() != "tables" {
		t.Fatalf("expected Overview to switch immediately to tabular mode on dismiss, got %q", ov.Mode())
	}
	afterDismiss := ansi.Strip(m.View().Content)
	for _, want := range []string{"Metrics: unavailable (none)", "CPU(REQ)", "MEM(REQ)"} {
		if !strings.Contains(afterDismiss, want) {
			t.Fatalf("expected %q immediately after dismissing mid-session metrics-server retry modal", want)
		}
	}

	// Silent fallback message from background goroutine keeps modal closed and tabular mode locked.
	m.Update(MetricsFallbackMsg{Source: "metrics-server", Silent: true})
	if m.toastShown {
		t.Fatal("expected silent fallback message not to re-open dismissed modal")
	}
	// Even a stale in-flight snapshot carrying "metrics-server" must not revert Overview back to charts.
	m.Update(SnapshotMsg{Snapshot: liveSnap})
	if ov.Mode() != "tables" {
		t.Fatalf("expected stale in-flight snapshot not to unlock Overview from tabular mode, got %q", ov.Mode())
	}

	// Verify thin hairline separator renders directly above the bottom footer keybar.
	lines := strings.Split(ansi.Strip(m.View().Content), "\n")
	if len(lines) != 38 {
		t.Fatalf("got %d lines, want 38", len(lines))
	}
	if lines[len(lines)-2] != strings.Repeat("─", 130) {
		t.Fatalf("expected thin horizontal separator directly above footer keybar, got %q", lines[len(lines)-2])
	}
}

func TestRootModel_OverviewBreakdownsAndPanelDrillDowns(t *testing.T) {
	m := newDemoRoot(t, bt.ThemeDark, itheme.ColorModeTrueColor)
	const W, H = 130, 38
	m.Update(tea.WindowSizeMsg{Width: W, Height: H})

	// 1. Hotkey 'c' -> CPU Breakdown modal -> Tab to Top Nodes -> Enter opens Node Inspector -> Esc back to Breakdown -> Esc back to Overview.
	_, cmd := m.Update(tea.KeyPressMsg{Text: "c"})
	if cmd == nil {
		t.Fatal("expected 'c' on Overview to emit OpenBreakdownMsg(BreakdownCPU)")
	}
	m.Update(cmd())
	if m.breakdown == nil || m.breakdown.kind != BreakdownCPU {
		t.Fatalf("expected CPU BreakdownModal, got %+v", m.breakdown)
	}
	cpuView := ansi.Strip(m.View().Content)
	for _, want := range []string{"CPU Breakdown", "Top Pods", "Top Nodes"} {
		if !strings.Contains(cpuView, want) {
			t.Fatalf("expected %q in CPU Breakdown modal", want)
		}
	}
	// Verify exact geometry.
	if lines := strings.Split(m.View().Content, "\n"); len(lines) != H {
		t.Fatalf("CPU Breakdown modal height = %d, want %d", len(lines), H)
	}

	// Switch to [2] Top Nodes tab and drill into selected Node Inspector.
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	_, inspCmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if inspCmd == nil {
		t.Fatal("expected Enter on Top Nodes row inside CPU Breakdown to open Node Inspector")
	}
	m.Update(inspCmd())
	if m.inspector == nil || m.inspector.target.Kind != InspectorNode {
		t.Fatalf("expected InspectorNode from CPU Breakdown Top Nodes, got %+v", m.inspector)
	}
	// Esc closes Inspector and restores CPU Breakdown underneath.
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.inspector != nil || m.breakdown == nil {
		t.Fatalf("expected Esc from Inspector to restore CPU Breakdown modal")
	}
	// Second Esc closes CPU Breakdown back to Overview.
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.breakdown != nil {
		t.Fatal("expected Esc to close CPU Breakdown modal")
	}

	// 2. Hotkey 'm' -> Memory Breakdown modal.
	_, cmd = m.Update(tea.KeyPressMsg{Text: "m"})
	if cmd == nil {
		t.Fatal("expected 'm' on Overview to emit OpenBreakdownMsg(BreakdownMemory)")
	}
	m.Update(cmd())
	memView := ansi.Strip(m.View().Content)
	for _, want := range []string{"Memory Breakdown", "OOMKills", "Top Pods", "Top Nodes"} {
		if !strings.Contains(memView, want) {
			t.Fatalf("expected %q in Memory Breakdown modal", want)
		}
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})

	// 3. Hotkey 'p' -> Kernel Pressure Breakdown modal (Nodes PSI & Throttled Pods CFS).
	_, cmd = m.Update(tea.KeyPressMsg{Text: "p"})
	if cmd == nil {
		t.Fatal("expected 'p' on Overview to emit OpenBreakdownMsg(BreakdownPressure)")
	}
	m.Update(cmd())
	pressView := ansi.Strip(m.View().Content)
	for _, want := range []string{"Kernel Pressure Breakdown", "Nodes (PSI & Conditions)", "Throttled Pods (CFS)"} {
		if !strings.Contains(pressView, want) {
			t.Fatalf("expected %q in Kernel Pressure Breakdown modal", want)
		}
	}
	m.Update(tea.KeyPressMsg{Text: "2"})
	_, throtInsp := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if throtInsp == nil {
		t.Fatal("expected Enter on Throttled Pods row to open Pod Inspector")
	}
	m.Update(throtInsp())
	if m.inspector == nil || m.inspector.target.Kind != InspectorPod {
		t.Fatalf("expected InspectorPod from Throttled Pods tab, got %+v", m.inspector)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})

	// 4. Tab cycles focus left-to-right, top-to-bottom starting from Kernel Pressure:
	// Kernel Pressure -> Hotspots -> CPU -> Memory -> Network I/O -> Disk I/O,
	// and Enter opens each panel's own contextual action.
	m.Update(tea.KeyPressMsg{Text: "1"})
	ov := m.pages[0].(*OverviewPage)
	ov.focus = focusPSI
	// Initial focus: Kernel Pressure -> Enter opens Pressure Breakdown.
	_, psiEnter := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(psiEnter())
	if m.breakdown == nil || m.breakdown.kind != BreakdownPressure {
		t.Fatalf("expected Enter on focused PSI panel to open Pressure Breakdown, got %+v", m.breakdown)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})

	// Tab 1 -> Hotspots -> Enter opens top Hotspot Inspector.
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if ov.focus != focusHotspots {
		t.Fatalf("expected Tab 1 to focus Hotspots, got %v", ov.focus)
	}
	_, hotEnter := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(hotEnter())
	if m.inspector == nil || m.inspector.target.Kind != InspectorPod {
		t.Fatalf("expected Enter on focused Hotspots panel to open Pod Inspector, got %+v", m.inspector)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})

	// Tab 2 -> CPU -> Enter opens CPU Breakdown.
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if ov.focus != focusCPU {
		t.Fatalf("expected Tab 2 to focus CPU, got %v", ov.focus)
	}
	_, cpuEnter := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(cpuEnter())
	if m.breakdown == nil || m.breakdown.kind != BreakdownCPU {
		t.Fatalf("expected Enter on focused CPU panel to open CPU Breakdown, got %+v", m.breakdown)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})

	// Tab 3 -> Memory -> Enter opens Memory Breakdown.
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if ov.focus != focusMem {
		t.Fatalf("expected Tab 3 to focus Memory, got %v", ov.focus)
	}
	_, memEnter := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(memEnter())
	if m.breakdown == nil || m.breakdown.kind != BreakdownMemory {
		t.Fatalf("expected Enter on focused Memory panel to open Memory Breakdown, got %+v", m.breakdown)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})

	// Tab 4 -> Network I/O -> Enter jumps to [6] Network.
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if ov.focus != focusNet {
		t.Fatalf("expected Tab 4 to focus Network I/O, got %v", ov.focus)
	}
	_, netEnter := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(netEnter())
	if m.activePage().ID() != "network" {
		t.Fatalf("expected Enter on focused Network I/O panel to switch to network tab, got %q", m.activePage().ID())
	}

	// Return to Overview, Tab 5 -> Disk I/O -> Enter jumps to [5] Storage.
	m.Update(tea.KeyPressMsg{Text: "1"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if ov.focus != focusDisk {
		t.Fatalf("expected Tab 5 to focus Disk I/O, got %v", ov.focus)
	}
	_, diskEnter := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(diskEnter())
	if m.activePage().ID() != "storage" {
		t.Fatalf("expected Enter on focused Disk I/O panel to switch to storage tab, got %q", m.activePage().ID())
	}
	m.Update(tea.KeyPressMsg{Text: "1"})

	// 5. Mouse clicks on Network I/O -> [6] Network, Disk I/O -> [5] Storage, and Signal pill -> [3] Pods.
	topChromeH := 1 + m.tabBarHeight(H)
	bodyH := H - topChromeH - m.footerSepHeight(H) - 1
	lay := ov.computeLayout(W, bodyH)

	_, netCmd := m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: lay.netRect.X + 4, Y: topChromeH + lay.netRect.Y + 2})
	if netCmd == nil {
		t.Fatal("expected click on Network I/O panel to emit SwitchTabMsg")
	}
	m.Update(netCmd())
	if m.activePage().ID() != "network" {
		t.Fatalf("expected click on Network I/O to switch to network tab, got %q", m.activePage().ID())
	}

	// Return to Overview, click Disk I/O -> Storage.
	m.Update(tea.KeyPressMsg{Text: "1"})
	_, diskCmd := m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: lay.diskRect.X + 4, Y: topChromeH + lay.diskRect.Y + 2})
	if diskCmd == nil {
		t.Fatal("expected click on Disk I/O panel to emit SwitchTabMsg")
	}
	m.Update(diskCmd())
	if m.activePage().ID() != "storage" {
		t.Fatalf("expected click on Disk I/O to switch to storage tab, got %q", m.activePage().ID())
	}

	// Return to Overview, click first Signal pill (CrashLoop in demo) -> Pods.
	m.Update(tea.KeyPressMsg{Text: "1"})
	_, pillCmd := m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 12, Y: topChromeH + lay.summaryRect.Y + 3})
	if pillCmd == nil {
		t.Fatal("expected click on CrashLoop signal pill to emit SwitchTabMsg")
	}
	m.Update(pillCmd())
	if m.activePage().ID() != "pods" {
		t.Fatalf("expected click on CrashLoop signal pill to jump to pods tab, got %q", m.activePage().ID())
	}

	// 5. Verify strict zero-color ANSI compliance under ColorModeNone for all 3 Breakdown modals.
	mono := newDemoRoot(t, bt.ThemeMonochrome, itheme.ColorModeNone)
	mono.Update(tea.WindowSizeMsg{Width: 120, Height: 35})
	for _, k := range []string{"c", "m", "p"} {
		_, c := mono.Update(tea.KeyPressMsg{Text: k})
		mono.Update(c())
		out := mono.View().Content
		if strings.Contains(out, "\x1b[38;") || strings.Contains(out, "\x1b[48;") {
			t.Fatalf("breakdown modal %q emitted ANSI color escapes under ColorModeNone", k)
		}
		mono.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	}
}
