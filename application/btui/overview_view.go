package btui

import (
	"fmt"
	"image/color"
	"math"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/vladimirvivien/ktop/internal/format"
	"github.com/vladimirvivien/ktop/internal/history"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	"github.com/vladimirvivien/ktop/ui/bt"
)

type overviewFocus int

const (
	focusHotspots overviewFocus = iota
	focusPSI
	focusHealth
	focusCPU
	focusMem
	overviewFocusCount
)

type hotspotKind int

const (
	hotspotPod hotspotKind = iota
	hotspotNode
)

type hotspotItem struct {
	kind      hotspotKind
	name      string
	namespace string
	detail    string
	severity  int // 3=crit, 2=warn, 1=accent, 0=ok
	score     float64
}

var overviewTimeWindows = []struct {
	label string
	dur   time.Duration
}{
	{label: "5m", dur: 5 * time.Minute},
	{label: "15m", dur: 15 * time.Minute},
	{label: "1h", dur: 60 * time.Minute},
}

var spinnerFrames = [...]string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

const doubleClickWindow = 450 * time.Millisecond

type overviewLayout struct {
	singleCol   bool
	summaryRect Rect
	psiRect     Rect
	hotRect     Rect
	cpuRect     Rect
	memRect     Rect
	netRect     Rect
	diskRect    Rect
}

// OverviewPage renders the [1] Overview Grafana/btop-style live Telemetry Wall:
// Row 1: Cluster Summary (Health + Signals left | aligned Nodes/Pods/Workloads right)
// Row 2: Kernel Pressure (PSI & CFS) | Hotspots (triage first, scrollable)
// Row 3: CPU | Memory thermal braille area graphs (auto-Y + req reference line + spring leading edge)
// Row 4: Network I/O | Disk I/O mirrored braille graphs (centerline + peak scale; auto-collapses if unavailable)
type OverviewPage struct {
	windowIdx    int
	nodeOverlay  bool
	autoScaleY   bool
	focus        overviewFocus
	spinnerFrame int

	hotspots   []hotspotItem
	hotspotIdx int
	hasNetDisk bool

	lastClickTarget string
	lastClickAt     time.Time

	// Harmonica spring-smoothed bar gauges.
	gHealth   bt.SmoothGauge
	gNodes    bt.SmoothGauge
	gPods     bt.SmoothGauge
	gCPUStall bt.SmoothGauge
	gMemStall bt.SmoothGauge
	gIOStall  bt.SmoothGauge
	gCFSThrot bt.SmoothGauge

	// Harmonica spring-smoothed live leading edge for braille graphs.
	gChartCPU    bt.SmoothGauge
	gChartMem    bt.SmoothGauge
	gChartNetRx  bt.SmoothGauge
	gChartNetTx  bt.SmoothGauge
	gChartDiskRd bt.SmoothGauge
	gChartDiskWr bt.SmoothGauge
}

// NewOverviewPage constructs an initialized OverviewPage.
func NewOverviewPage() *OverviewPage {
	return &OverviewPage{
		focus:        focusHotspots,
		autoScaleY:   true,
		gHealth:      bt.NewSmoothGauge(),
		gNodes:       bt.NewSmoothGauge(),
		gPods:        bt.NewSmoothGauge(),
		gCPUStall:    bt.NewSmoothGauge(),
		gMemStall:    bt.NewSmoothGauge(),
		gIOStall:     bt.NewSmoothGauge(),
		gCFSThrot:    bt.NewSmoothGauge(),
		gChartCPU:    bt.NewSmoothGauge(),
		gChartMem:    bt.NewSmoothGauge(),
		gChartNetRx:  bt.NewSmoothGauge(),
		gChartNetTx:  bt.NewSmoothGauge(),
		gChartDiskRd: bt.NewSmoothGauge(),
		gChartDiskWr: bt.NewSmoothGauge(),
	}
}

func (p *OverviewPage) ID() string         { return "overview" }
func (p *OverviewPage) Title() string      { return "Overview" }
func (p *OverviewPage) ShortTitle() string { return "Ovw" }
func (p *OverviewPage) Key() string        { return "1" }

// IsBuffering reports whether the history buffer has not yet filled the selected time window.
func (p *OverviewPage) IsBuffering(hist *history.Store) bool {
	if hist == nil {
		return true
	}
	win := overviewTimeWindows[p.windowIdx].dur
	return hist.Span() < win*85/100
}

// StepSpinner advances the history-fill braille spinner by one frame.
func (p *OverviewPage) StepSpinner() {
	p.spinnerFrame = (p.spinnerFrame + 1) % len(spinnerFrames)
}

func (p *OverviewPage) spinnerGlyph(theme bt.Theme, hist *history.Store) string {
	if !p.IsBuffering(hist) {
		return ""
	}
	if theme.Monochrome {
		return "…"
	}
	return spinnerFrames[p.spinnerFrame]
}

func (p *OverviewPage) allGauges() []*bt.SmoothGauge {
	return []*bt.SmoothGauge{
		&p.gHealth, &p.gNodes, &p.gPods,
		&p.gCPUStall, &p.gMemStall, &p.gIOStall, &p.gCFSThrot,
		&p.gChartCPU, &p.gChartMem,
		&p.gChartNetRx, &p.gChartNetTx, &p.gChartDiskRd, &p.gChartDiskWr,
	}
}

func (p *OverviewPage) ApplySnapshot(snap *snapshot.Snapshot, _ *history.Store, animate bool) {
	if snap == nil {
		return
	}
	s := snap.Summary
	p.hasNetDisk = strings.EqualFold(snap.Cluster.MetricsSource, "prometheus") ||
		s.NetworkRxRateBytesPerS > 0 || s.NetworkTxRateBytesPerS > 0 ||
		s.DiskReadRateBytesPerS > 0 || s.DiskWriteRateBytesPerS > 0

	cpuRatio := safeRatio(float64(s.UsageCPUMillis), float64(s.AllocatableCPUMillis))
	memRatio := safeRatio(float64(s.UsageMemoryBytes), float64(s.AllocatableMemoryBytes))
	cfsPct := clusterCFSThrottlePct(snap)

	p.gHealth.SetTarget(float64(s.HealthScore)/100.0, animate)
	p.gNodes.SetTarget(safeRatio(float64(s.NodesReady), float64(s.NodesCount)), animate)
	p.gPods.SetTarget(safeRatio(float64(s.PodsRunning), float64(s.PodsAvailable)), animate)
	p.gCPUStall.SetTarget(math.Min(1, s.AvgNodeCPUStallPct/100.0), animate)
	p.gMemStall.SetTarget(math.Min(1, s.AvgNodeMemStallPct/100.0), animate)
	p.gIOStall.SetTarget(math.Min(1, s.AvgNodeIOStallPct/100.0), animate)
	p.gCFSThrot.SetTarget(math.Min(1, cfsPct/100.0), animate)

	p.gChartCPU.SetTarget(cpuRatio*100.0, animate)
	p.gChartMem.SetTarget(memRatio*100.0, animate)
	p.gChartNetRx.SetTarget(math.Max(0, s.NetworkRxRateBytesPerS), animate)
	p.gChartNetTx.SetTarget(math.Max(0, s.NetworkTxRateBytesPerS), animate)
	p.gChartDiskRd.SetTarget(math.Max(0, s.DiskReadRateBytesPerS), animate)
	p.gChartDiskWr.SetTarget(math.Max(0, s.DiskWriteRateBytesPerS), animate)

	prevKey := ""
	if p.hotspotIdx >= 0 && p.hotspotIdx < len(p.hotspots) {
		prevKey = p.hotspots[p.hotspotIdx].namespace + "/" + p.hotspots[p.hotspotIdx].name
	}
	p.hotspots = buildHotspots(snap)
	if len(p.hotspots) == 0 {
		p.hotspotIdx = 0
		return
	}
	if prevKey != "" {
		for i, item := range p.hotspots {
			if item.namespace+"/"+item.name == prevKey {
				p.hotspotIdx = i
				return
			}
		}
	}
	if p.hotspotIdx >= len(p.hotspots) {
		p.hotspotIdx = len(p.hotspots) - 1
	}
}

func (p *OverviewPage) HasActiveAnimations() bool {
	for _, g := range p.allGauges() {
		if g.Active() {
			return true
		}
	}
	return false
}

func (p *OverviewPage) StepAnimations() bool {
	active := false
	for _, g := range p.allGauges() {
		if g.Step() {
			active = true
		}
	}
	return active
}

func (p *OverviewPage) SnapAnimations() {
	for _, g := range p.allGauges() {
		g.Snap()
	}
}

func (p *OverviewPage) HandleKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	switch msg.String() {
	case "tab":
		p.focus = (p.focus + 1) % overviewFocusCount
		return true, nil
	case "shift+tab":
		p.focus = (p.focus - 1 + overviewFocusCount) % overviewFocusCount
		return true, nil
	case "t":
		p.windowIdx = (p.windowIdx + 1) % len(overviewTimeWindows)
		return true, nil
	case "y":
		p.autoScaleY = !p.autoScaleY
		return true, nil
	case "g":
		p.nodeOverlay = !p.nodeOverlay
		return true, nil
	case "up", "k":
		if p.hotspotIdx > 0 {
			p.hotspotIdx--
		}
		p.focus = focusHotspots
		return true, nil
	case "down", "j":
		if p.hotspotIdx < len(p.hotspots)-1 {
			p.hotspotIdx++
		}
		p.focus = focusHotspots
		return true, nil
	case "enter":
		if cmd := p.openSelectedHotspot(); cmd != nil {
			return true, cmd
		}
		return true, nil
	}
	return false, nil
}

func (p *OverviewPage) hotspotScrollStart(maxRows int) int {
	if maxRows <= 0 || p.hotspotIdx < maxRows {
		return 0
	}
	return p.hotspotIdx - maxRows + 1
}

func (p *OverviewPage) HandleMouseClick(x, y, bodyW, bodyH int) tea.Cmd {
	lay := p.computeLayout(bodyW, bodyH)

	switch {
	case lay.summaryRect.Contains(x, y):
		p.focus = focusHealth
	case lay.psiRect.Contains(x, y):
		p.focus = focusPSI
	case lay.hotRect.Contains(x, y):
		p.focus = focusHotspots
		maxRows := max(1, lay.hotRect.H-2)
		start := p.hotspotScrollStart(maxRows)
		relRow := y - lay.hotRect.Y - 1 // inside top border
		rowIdx := start + relRow
		if relRow >= 0 && relRow < maxRows && rowIdx >= 0 && rowIdx < len(p.hotspots) {
			targetKey := fmt.Sprintf("hot:%d:%s/%s", rowIdx, p.hotspots[rowIdx].namespace, p.hotspots[rowIdx].name)
			now := time.Now()
			isDouble := targetKey == p.lastClickTarget && now.Sub(p.lastClickAt) <= doubleClickWindow
			p.hotspotIdx = rowIdx
			p.lastClickTarget = targetKey
			p.lastClickAt = now
			if isDouble {
				return p.openSelectedHotspot()
			}
		}
	case lay.cpuRect.Contains(x, y):
		if p.focus == focusCPU {
			p.nodeOverlay = !p.nodeOverlay
		}
		p.focus = focusCPU
	case lay.memRect.Contains(x, y):
		if p.focus == focusMem {
			p.nodeOverlay = !p.nodeOverlay
		}
		p.focus = focusMem
	}
	return nil
}

func (p *OverviewPage) HandleMouseWheel(x, y, bodyW, bodyH int, up bool) tea.Cmd {
	lay := p.computeLayout(bodyW, bodyH)
	if lay.hotRect.Contains(x, y) && len(p.hotspots) > 0 {
		p.focus = focusHotspots
		if up && p.hotspotIdx > 0 {
			p.hotspotIdx--
		} else if !up && p.hotspotIdx < len(p.hotspots)-1 {
			p.hotspotIdx++
		}
	}
	return nil
}

func (p *OverviewPage) openSelectedHotspot() tea.Cmd {
	if len(p.hotspots) == 0 || p.hotspotIdx < 0 || p.hotspotIdx >= len(p.hotspots) {
		return nil
	}
	item := p.hotspots[p.hotspotIdx]
	target := InspectorTarget{
		Kind:      InspectorPod,
		Namespace: item.namespace,
		Name:      item.name,
	}
	if item.kind == hotspotNode {
		target.Kind = InspectorNode
	}
	return func() tea.Msg {
		return OpenInspectorMsg{Target: target}
	}
}

func (p *OverviewPage) KeyHints() []bt.KeyHint {
	scaleLbl := "100%Y"
	if p.autoScaleY {
		scaleLbl = "autoY"
	}
	return []bt.KeyHint{
		{Key: "tab", Label: "focus"},
		{Key: "t", Label: overviewTimeWindows[p.windowIdx].label},
		{Key: "y", Label: scaleLbl},
		{Key: "g", Label: "nodes"},
		{Key: "↵", Label: "inspect"},
	}
}

func (p *OverviewPage) computeLayout(w, availH int) overviewLayout {
	if w < 92 {
		h1 := 5 // 3 inner rows + 2 borders
		h2 := clampInt(availH*24/100, 5, 7)
		rem := max(6, availH-h1-h2)
		h3 := rem / 2
		h4 := rem - h3
		return overviewLayout{
			singleCol:   true,
			summaryRect: Rect{0, 0, w, h1},
			hotRect:     Rect{0, h1, w, h2},
			cpuRect:     Rect{0, h1 + h2, w, h3},
			memRect:     Rect{0, h1 + h2 + h3, w, h4},
		}
	}

	leftW := w / 2
	rightW := w - leftW

	row1H := 5 // Exact 3 inner rows + 2 borders: zero clipping, maximum graph room
	row2H := 6 // Exact 4 inner rows + 2 borders: zero blank rows in PSI, scrollable Hotspots
	remH := max(6, availH-row1H-row2H)

	if p.hasNetDisk {
		row3H := max(5, remH*58/100)
		row4H := max(4, remH-row3H)
		if row1H+row2H+row3H+row4H > availH {
			row4H = max(4, availH-row1H-row2H-row3H)
		}
		return overviewLayout{
			summaryRect: Rect{0, 0, w, row1H},
			psiRect:     Rect{0, row1H, leftW, row2H},
			hotRect:     Rect{leftW, row1H, rightW, row2H},
			cpuRect:     Rect{0, row1H + row2H, leftW, row3H},
			memRect:     Rect{leftW, row1H + row2H, rightW, row3H},
			netRect:     Rect{0, row1H + row2H + row3H, leftW, row4H},
			diskRect:    Rect{leftW, row1H + row2H + row3H, rightW, row4H},
		}
	}

	return overviewLayout{
		summaryRect: Rect{0, 0, w, row1H},
		psiRect:     Rect{0, row1H, leftW, row2H},
		hotRect:     Rect{leftW, row1H, rightW, row2H},
		cpuRect:     Rect{0, row1H + row2H, leftW, remH},
		memRect:     Rect{leftW, row1H + row2H, rightW, remH},
	}
}

func (p *OverviewPage) View(theme bt.Theme, w, h int, snap *snapshot.Snapshot, hist *history.Store) string {
	win := overviewTimeWindows[p.windowIdx]
	var series history.SeriesSet
	if hist != nil {
		series = hist.Extract(win.dur, 4)
	}
	series = p.applySpringLeadingEdge(series)
	spin := p.spinnerGlyph(theme, hist)

	lay := p.computeLayout(w, h)
	if lay.singleCol {
		return strings.Join([]string{
			p.renderSummaryPanel(theme, lay.summaryRect.W, lay.summaryRect.H, snap),
			p.renderHotspotsPanel(theme, lay.hotRect.W, lay.hotRect.H),
			p.renderCPUPanel(theme, lay.cpuRect.W, lay.cpuRect.H, snap, series, spin),
			p.renderMemPanel(theme, lay.memRect.W, lay.memRect.H, snap, series, spin),
		}, "\n")
	}

	rows := []string{
		p.renderSummaryPanel(theme, lay.summaryRect.W, lay.summaryRect.H, snap),
		lipgloss.JoinHorizontal(lipgloss.Top,
			p.renderPSIPanel(theme, lay.psiRect.W, lay.psiRect.H, snap),
			p.renderHotspotsPanel(theme, lay.hotRect.W, lay.hotRect.H),
		),
		lipgloss.JoinHorizontal(lipgloss.Top,
			p.renderCPUPanel(theme, lay.cpuRect.W, lay.cpuRect.H, snap, series, spin),
			p.renderMemPanel(theme, lay.memRect.W, lay.memRect.H, snap, series, spin),
		),
	}

	if p.hasNetDisk && lay.netRect.H > 0 {
		rows = append(rows, lipgloss.JoinHorizontal(lipgloss.Top,
			p.renderNetPanel(theme, lay.netRect.W, lay.netRect.H, snap, series, spin),
			p.renderDiskPanel(theme, lay.diskRect.W, lay.diskRect.H, snap, series, spin),
		))
	}

	return strings.Join(rows, "\n")
}

func (p *OverviewPage) applySpringLeadingEdge(series history.SeriesSet) history.SeriesSet {
	replaceTail := func(src []float64, val float64) []float64 {
		if len(src) == 0 {
			return src
		}
		out := make([]float64, len(src))
		copy(out, src)
		out[len(out)-1] = val
		return out
	}

	series.CPU = replaceTail(series.CPU, p.gChartCPU.Value())
	series.Mem = replaceTail(series.Mem, p.gChartMem.Value())
	series.NetRx = replaceTail(series.NetRx, p.gChartNetRx.Value())
	series.NetTx = replaceTail(series.NetTx, p.gChartNetTx.Value())
	series.DiskRd = replaceTail(series.DiskRd, p.gChartDiskRd.Value())
	series.DiskWr = replaceTail(series.DiskWr, p.gChartDiskWr.Value())
	return series
}

func (p *OverviewPage) renderSummaryPanel(theme bt.Theme, w, h int, snap *snapshot.Snapshot) string {
	s := snap.Summary
	innerW := max(20, w-2)

	score := int(math.Round(p.gHealth.Value() * 100))
	statusLabel := "HEALTHY"
	glyph := "●"
	if s.HealthScore < 50 {
		statusLabel = "CRITICAL"
		glyph = "✕"
	} else if s.HealthScore < 80 {
		statusLabel = "DEGRADED"
		glyph = "▲"
	}
	hc := theme.HealthColor(s.HealthScore)

	sliText := theme.StyleFG(theme.Muted).Render("n/a")
	if s.SLIAvailable {
		if s.SLIUnhealthyComponents > 0 {
			sliText = theme.StyleFG(theme.Crit).Render(fmt.Sprintf("%d fail", s.SLIUnhealthyComponents))
		} else {
			sliText = theme.StyleFG(theme.OK).Render("OK")
		}
	}
	ksmText := theme.StyleFG(theme.Muted).Render("off")
	if s.KSMAvailable {
		ksmText = theme.StyleFG(theme.OK).Render("active")
	}

	if w < 92 {
		barW := clampInt(innerW-28, 6, 14)
		lines := []string{
			fmt.Sprintf(" %s %s %s  %s",
				theme.StyleFG(hc).Bold(true).Render(glyph),
				theme.StyleFG(theme.Text).Bold(true).Render(fmt.Sprintf("%d/100", score)),
				theme.StyleFG(hc).Bold(true).Render(statusLabel),
				bt.RenderMeter(theme, p.gHealth.Value(), barW, false, hc)),
			fmt.Sprintf(" Nodes %d/%d · Pods %d/%d · Deploys %d/%d · SLIs %s · KSM %s",
				s.NodesReady, s.NodesCount, s.PodsRunning, s.PodsAvailable,
				s.DeploymentsReady, s.DeploymentsTotal, sliText, ksmText),
			" " + theme.StyleFG(theme.Muted).Render("Signals: ") + p.buildSignalPills(theme, snap),
		}
		return bt.RenderPanel(theme, bt.PanelOpts{
			Title:      "Cluster Summary",
			RightTitle: fmt.Sprintf("%d ns · %d ctrs", s.Namespaces, s.ContainerCount),
			Width:      w,
			Height:     h,
			Focused:    p.focus == focusHealth,
		}, strings.Join(lines, "\n"))
	}

	// Clean 3-row 2-column internal split with plain-text pre-padded alignment.
	leftW := (innerW - 3) / 2
	rightW := innerW - 3 - leftW
	div := theme.StyleFG(theme.Border).Render(" │ ")
	if theme.Monochrome {
		div = " │ "
	}

	healthBarW := clampInt(leftW-27, 8, 16)
	leftLines := []string{
		fmt.Sprintf(" %s %s  %s  %s",
			theme.StyleFG(hc).Bold(true).Render(glyph),
			theme.StyleFG(theme.Text).Bold(true).Render(fmt.Sprintf("%3d/100", score)),
			theme.StyleFG(hc).Bold(true).Render(fmt.Sprintf("%-8s", statusLabel)),
			bt.RenderMeter(theme, p.gHealth.Value(), healthBarW, false, hc),
		),
		fmt.Sprintf(" %s %s · %s %s · %s %s",
			theme.StyleFG(theme.Muted).Render("Uptime"),
			theme.StyleFG(theme.Text).Render(format.Uptime(s.Uptime)),
			theme.StyleFG(theme.Muted).Render("SLIs"),
			sliText,
			theme.StyleFG(theme.Muted).Render("KSM"),
			ksmText,
		),
		" " + theme.StyleFG(theme.Muted).Render("Signals: ") + p.buildSignalPills(theme, snap),
	}

	// Compact 12-cell aligned meters for Nodes & Pods; scannable workload/storage line on row 3.
	invBarW := clampInt(rightW-30, 8, 14)
	rightLines := []string{
		p.renderInventoryRow(theme, "Nodes", fmt.Sprintf("%d/%d Ready", s.NodesReady, s.NodesCount), p.gNodes.Value(), invBarW, theme.OK),
		p.renderInventoryRow(theme, "Pods", fmt.Sprintf("%d/%d Run", s.PodsRunning, s.PodsAvailable), p.gPods.Value(), invBarW, theme.Accent),
		fmt.Sprintf(" %s %s",
			theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-8s", "Worklds")),
			theme.StyleFG(theme.Text).Render(fmt.Sprintf("Dep %d/%d · DS %d/%d · STS %d · Jobs %d · PVCs %d",
				s.DeploymentsReady, s.DeploymentsTotal, s.DaemonSetsReady, s.DaemonSetsDesired,
				s.StatefulSetsReady, s.JobsCount, s.PVCCount)),
		),
	}

	rows := make([]string, len(leftLines))
	for i := range leftLines {
		rows[i] = bt.FitLine(leftLines[i], leftW) + div + bt.FitLine(rightLines[i], rightW)
	}

	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:      "Cluster Summary",
		RightTitle: fmt.Sprintf("%d ns · %d ctrs · %d rst", s.Namespaces, s.ContainerCount, s.ContainerRestarts),
		Width:      w,
		Height:     h,
		Focused:    p.focus == focusHealth,
	}, strings.Join(rows, "\n"))
}

func (p *OverviewPage) buildSignalPills(theme bt.Theme, snap *snapshot.Snapshot) string {
	s := snap.Summary
	var pills []string
	if s.CrashLoopPods > 0 {
		pills = append(pills, theme.StyleFG(theme.Crit).Bold(true).Render(fmt.Sprintf("✕ %d CrashLoop", s.CrashLoopPods)))
	}
	if s.OOMKillCount > 0 {
		pills = append(pills, theme.StyleFG(theme.Crit).Bold(true).Render(fmt.Sprintf("✕ %d OOM", s.OOMKillCount)))
	}
	if s.ProbeFailingPods > 0 {
		pills = append(pills, theme.StyleFG(theme.Warn).Render(fmt.Sprintf("▲ %d ProbeFail", s.ProbeFailingPods)))
	}
	if s.NodePressureCount > 0 {
		pills = append(pills, theme.StyleFG(theme.Warn).Render(fmt.Sprintf("▲ %d Pressured", s.NodePressureCount)))
	}
	if s.KSMHPAsLimited > 0 {
		pills = append(pills, theme.StyleFG(theme.Warn).Render(fmt.Sprintf("▲ %d HPA Max", s.KSMHPAsLimited)))
	}
	if snap.Storage != nil && snap.Storage.Summary.HighFillCount > 0 {
		pills = append(pills, theme.StyleFG(theme.Warn).Render(fmt.Sprintf("▲ %d PVC>=85%%", snap.Storage.Summary.HighFillCount)))
	}
	if snap.Network != nil && snap.Network.Summary.ZeroEndpointServices > 0 {
		pills = append(pills, theme.StyleFG(theme.Warn).Render(fmt.Sprintf("▲ %d 0-EP Svc", snap.Network.Summary.ZeroEndpointServices)))
	}
	if snap.Events != nil && snap.Events.Summary.WarningCount > 0 && len(pills) < 3 {
		pills = append(pills, theme.StyleFG(theme.Warn).Render(fmt.Sprintf("▲ %d Warn Evts", snap.Events.Summary.WarningCount)))
	}
	if s.AvgNodeCPUStallPct >= 5.0 {
		pills = append(pills, theme.StyleFG(theme.Warn).Render(fmt.Sprintf("▲ CPU Stall %.1f%%", s.AvgNodeCPUStallPct)))
	}
	if len(pills) == 0 {
		return theme.StyleFG(theme.OK).Render("● All clear")
	}
	return strings.Join(pills, theme.StyleFG(theme.Subtle).Render(" · "))
}

// renderInventoryRow pads plain label and count strings BEFORE applying ANSI styling
// so adjacent rows align into crisp vertical columns.
func (p *OverviewPage) renderInventoryRow(theme bt.Theme, label, counts string, ratio float64, barW int, col color.Color) string {
	pct := int(math.Round(ratio * 100))
	lbl := theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-8s", label))
	cnt := theme.StyleFG(theme.Text).Render(fmt.Sprintf("%-11s", counts))
	bar := bt.RenderMeter(theme, ratio, barW, false, col)
	pctStr := theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%3d%%", pct))
	return fmt.Sprintf(" %s %s %s %s", lbl, cnt, bar, pctStr)
}

func choosePercentCeiling(peak, req float64, auto bool) float64 {
	if !auto {
		return 100
	}
	hi := math.Max(peak, req)
	switch {
	case hi <= 22:
		return 25
	case hi <= 45:
		return 50
	default:
		return 100
	}
}

func (p *OverviewPage) renderCPUPanel(theme bt.Theme, w, h int, snap *snapshot.Snapshot, series history.SeriesSet, spin string) string {
	s := snap.Summary
	cpuPct := p.gChartCPU.Value()
	reqPct := safeRatio(float64(s.RequestedCPUMillis), float64(s.AllocatableCPUMillis)) * 100
	effPct := 0.0
	if s.RequestedCPUMillis > 0 {
		effPct = float64(s.UsageCPUMillis) / float64(s.RequestedCPUMillis) * 100
	}
	win := overviewTimeWindows[p.windowIdx]

	var overlays []bt.OverlaySeries
	if p.nodeOverlay && len(series.TopNodes) > 0 {
		for i, name := range series.TopNodes {
			overlays = append(overlays, bt.OverlaySeries{
				Label:  shortNodeName(name),
				Values: series.NodeCPU[name],
				Color:  theme.NodePalette[i%len(theme.NodePalette)],
			})
		}
	}

	maxY := choosePercentCeiling(math.Max(series.PeakCPU, cpuPct), reqPct, p.autoScaleY && len(overlays) == 0)
	xStart := win.label
	if spin != "" {
		xStart = spin + " " + win.label
	}

	chart := bt.RenderAreaChart(theme, series.CPU, bt.AreaChartOpts{
		Width:        max(10, w-2),
		Height:       max(2, h-2),
		MaxValue:     maxY,
		YTopLabel:    fmt.Sprintf("%.0f%%", maxY),
		YMidLabel:    fmt.Sprintf("%.0f%%", maxY/2),
		YBotLabel:    "0%",
		XStartLabel:  xStart,
		XEndLabel:    "now",
		ShowGrid:     true,
		RefLineValue: reqPct,
		Overlays:     overlays,
	})

	modeTag := ""
	if p.nodeOverlay {
		modeTag = " [nodes]"
	}
	footerLeft := fmt.Sprintf("req %sc (%.0f%%) · peak %.0f%%", format.Cores(s.RequestedCPUMillis), reqPct, series.PeakCPU)
	if s.RequestedCPUMillis > 0 {
		footerLeft += fmt.Sprintf(" · eff %.0f%%", effPct)
	}
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:       fmt.Sprintf("CPU %.1f%%%s", cpuPct, modeTag),
		RightTitle:  fmt.Sprintf("%s / %s cores", format.Cores(s.UsageCPUMillis), format.Cores(s.AllocatableCPUMillis)),
		FooterLeft:  footerLeft,
		FooterRight: fmt.Sprintf("throt %.1f%%", clusterCFSThrottlePct(snap)),
		Width:       w,
		Height:      h,
		Focused:     p.focus == focusCPU,
	}, chart)
}

func (p *OverviewPage) renderMemPanel(theme bt.Theme, w, h int, snap *snapshot.Snapshot, series history.SeriesSet, spin string) string {
	s := snap.Summary
	memPct := p.gChartMem.Value()
	reqPct := safeRatio(float64(s.RequestedMemoryBytes), float64(s.AllocatableMemoryBytes)) * 100
	win := overviewTimeWindows[p.windowIdx]

	var overlays []bt.OverlaySeries
	if p.nodeOverlay && len(series.TopNodes) > 0 {
		for i, name := range series.TopNodes {
			overlays = append(overlays, bt.OverlaySeries{
				Label:  shortNodeName(name),
				Values: series.NodeMem[name],
				Color:  theme.NodePalette[i%len(theme.NodePalette)],
			})
		}
	}

	maxY := choosePercentCeiling(math.Max(series.PeakMem, memPct), reqPct, p.autoScaleY && len(overlays) == 0)
	xStart := win.label
	if spin != "" {
		xStart = spin + " " + win.label
	}

	chart := bt.RenderAreaChart(theme, series.Mem, bt.AreaChartOpts{
		Width:        max(10, w-2),
		Height:       max(2, h-2),
		MaxValue:     maxY,
		YTopLabel:    fmt.Sprintf("%.0f%%", maxY),
		YMidLabel:    fmt.Sprintf("%.0f%%", maxY/2),
		YBotLabel:    "0%",
		XStartLabel:  xStart,
		XEndLabel:    "now",
		ShowGrid:     true,
		RefLineValue: reqPct,
		Overlays:     overlays,
	})

	modeTag := ""
	if p.nodeOverlay {
		modeTag = " [nodes]"
	}
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:       fmt.Sprintf("Memory %.1f%%%s", memPct, modeTag),
		RightTitle:  fmt.Sprintf("%s / %s", format.Bytes(s.UsageMemoryBytes), format.Bytes(s.AllocatableMemoryBytes)),
		FooterLeft:  fmt.Sprintf("req %s (%.0f%%) · peak %.0f%%", format.Bytes(s.RequestedMemoryBytes), reqPct, series.PeakMem),
		FooterRight: fmt.Sprintf("OOMs %d", s.OOMKillCount),
		Width:       w,
		Height:      h,
		Focused:     p.focus == focusMem,
	}, chart)
}

func (p *OverviewPage) renderNetPanel(theme bt.Theme, w, h int, snap *snapshot.Snapshot, series history.SeriesSet, spin string) string {
	netPeak := math.Max(series.PeakRx, series.PeakTx)
	scaleLbl := ""
	if netPeak > 0 {
		scaleLbl = format.BytesRate(netPeak)
	}
	chart := bt.RenderMirrorChart(theme, series.NetRx, series.NetTx, bt.MirrorChartOpts{
		Width:          max(10, w-2),
		Height:         max(2, h-2),
		TopLabel:       "RX",
		BottomLabel:    "TX",
		TopColor:       theme.RxColor,
		BottomColor:    theme.TxColor,
		ShowCenterline: true,
		ScaleLabel:     scaleLbl,
		SpinnerPrefix:  spin,
	})
	footerRight := ""
	if snap.Network != nil && (snap.Network.Summary.DropsPerSec > 0 || snap.Network.Summary.ErrorsPerSec > 0) {
		footerRight = fmt.Sprintf("drops %.1f/s", snap.Network.Summary.DropsPerSec)
	}
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:       "Network I/O",
		RightTitle:  fmt.Sprintf("↓%s  ↑%s", format.BytesRate(p.gChartNetRx.Value()), format.BytesRate(p.gChartNetTx.Value())),
		FooterLeft:  fmt.Sprintf("peak ↓%s ↑%s", format.BytesRate(series.PeakRx), format.BytesRate(series.PeakTx)),
		FooterRight: footerRight,
		Width:       w,
		Height:      h,
	}, chart)
}

func (p *OverviewPage) renderDiskPanel(theme bt.Theme, w, h int, snap *snapshot.Snapshot, series history.SeriesSet, spin string) string {
	s := snap.Summary
	diskPeak := math.Max(series.PeakRd, series.PeakWr)
	scaleLbl := ""
	if diskPeak > 0 {
		scaleLbl = format.BytesRate(diskPeak)
	}
	chart := bt.RenderMirrorChart(theme, series.DiskRd, series.DiskWr, bt.MirrorChartOpts{
		Width:          max(10, w-2),
		Height:         max(2, h-2),
		TopLabel:       "RD",
		BottomLabel:    "WR",
		TopColor:       theme.DiskRead,
		BottomColor:    theme.DiskWrite,
		ShowCenterline: true,
		ScaleLabel:     scaleLbl,
		SpinnerPrefix:  spin,
	})
	footerRight := ""
	if snap.Storage != nil && snap.Storage.Summary.HighFillCount > 0 {
		footerRight = fmt.Sprintf("%d high-fill", snap.Storage.Summary.HighFillCount)
	}
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:       "Disk I/O",
		RightTitle:  fmt.Sprintf("R:%s  W:%s", format.BytesRate(p.gChartDiskRd.Value()), format.BytesRate(p.gChartDiskWr.Value())),
		FooterLeft:  fmt.Sprintf("PVs: %d · PVCs: %d · Vols: %d", s.PVCount, s.PVCCount, s.VolumesInUse),
		FooterRight: footerRight,
		Width:       w,
		Height:      h,
	}, chart)
}

func (p *OverviewPage) renderPSIPanel(theme bt.Theme, w, h int, snap *snapshot.Snapshot) string {
	barW := clampInt(w-32, 8, 22)
	rows := []string{
		p.renderPressureRow(theme, "CPU Stall", p.gCPUStall.Value(), barW, 5, 15),
		p.renderPressureRow(theme, "MEM Stall", p.gMemStall.Value(), barW, 3, 10),
		p.renderPressureRow(theme, "I/O Stall", p.gIOStall.Value(), barW, 5, 15),
		p.renderPressureRow(theme, "CFS Throt", p.gCFSThrot.Value(), barW, 10, 25),
	}

	nodeCount := snap.Summary.NodesCount
	nodeLbl := fmt.Sprintf("%d nodes", nodeCount)
	if nodeCount == 1 {
		nodeLbl = "1 node"
	}
	pressuresLbl := "pressures: none"
	if snap.Summary.NodePressureCount > 0 {
		pressuresLbl = fmt.Sprintf("pressures: %d", snap.Summary.NodePressureCount)
	}

	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:       "Kernel Pressure (PSI & CFS)",
		RightTitle:  nodeLbl,
		FooterLeft:  "scale 0-25%",
		FooterRight: pressuresLbl,
		Width:       w,
		Height:      h,
		Focused:     p.focus == focusPSI,
	}, strings.Join(rows, "\n"))
}

func (p *OverviewPage) renderPressureRow(theme bt.Theme, label string, ratio float64, barW int, warnPct, critPct float64) string {
	pct := ratio * 100
	visualRatio := math.Min(1.0, pct/25.0)
	status := theme.StyleFG(theme.OK).Render("● ok")
	if pct >= critPct {
		status = theme.StyleFG(theme.Crit).Bold(true).Render("✕ crit")
	} else if pct >= warnPct {
		status = theme.StyleFG(theme.Warn).Render("▲ elev")
	}
	lbl := theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-10s", label))
	return fmt.Sprintf(" %s %s %5.1f%%  %s",
		lbl,
		bt.RenderMeter(theme, visualRatio, barW, true, nil),
		pct,
		status,
	)
}

func (p *OverviewPage) renderHotspotsPanel(theme bt.Theme, w, h int) string {
	innerW := max(10, w-2)
	maxRows := max(1, h-2)

	if len(p.hotspots) == 0 {
		return bt.RenderPanel(theme, bt.PanelOpts{
			Title:   "Hotspots (Enter to inspect)",
			Width:   w,
			Height:  h,
			Focused: p.focus == focusHotspots,
		}, " "+theme.StyleFG(theme.Muted).Render("No active hotspots"))
	}

	start := p.hotspotScrollStart(maxRows)
	end := min(len(p.hotspots), start+maxRows)

	detailBudget := 16
	nameBudget := clampInt(innerW-detailBudget-7, 14, 34)

	var lines []string
	for i := start; i < end; i++ {
		item := p.hotspots[i]
		selected := i == p.hotspotIdx && p.focus == focusHotspots

		glyph := "●"
		col := theme.OK
		switch item.severity {
		case 3:
			glyph = "✕"
			col = theme.Crit
		case 2:
			glyph = "▲"
			col = theme.Warn
		case 1:
			glyph = "⚡"
			col = theme.Accent
		}

		label := format.Truncate(item.name, nameBudget)
		det := format.Truncate(item.detail, detailBudget)

		if selected {
			raw := fmt.Sprintf("▸ %s %-*s %*s", glyph, nameBudget, label, detailBudget, det)
			selStyle := lipgloss.NewStyle().Bold(true)
			if theme.Monochrome {
				selStyle = selStyle.Reverse(true)
			} else {
				selStyle = selStyle.Background(theme.SelectBg).Foreground(theme.SelectFg)
			}
			lines = append(lines, selStyle.Render(bt.FitLine(raw, innerW)))
		} else {
			line := fmt.Sprintf("  %s %s %s",
				theme.StyleFG(col).Bold(item.severity >= 2).Render(glyph),
				theme.StyleFG(theme.Text).Render(fmt.Sprintf("%-*s", nameBudget, label)),
				theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%*s", detailBudget, det)),
			)
			lines = append(lines, bt.FitLine(line, innerW))
		}
	}

	rightTitle := fmt.Sprintf("%d/%d", p.hotspotIdx+1, len(p.hotspots))
	if end < len(p.hotspots) {
		rightTitle += " ▼"
	} else if start > 0 {
		rightTitle += " ▲"
	}

	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:      "Hotspots (Enter to inspect)",
		RightTitle: rightTitle,
		Width:      w,
		Height:     h,
		Focused:    p.focus == focusHotspots,
	}, strings.Join(lines, "\n"))
}

func buildHotspots(snap *snapshot.Snapshot) []hotspotItem {
	if snap == nil {
		return nil
	}
	var items []hotspotItem

	for _, pod := range snap.Pods {
		if isUnhealthyPodStatus(pod.Status) || pod.Restarts >= 5 || len(pod.FailingProbes) > 0 {
			sev := 3
			if pod.Status == "Running" && pod.Restarts >= 5 && len(pod.FailingProbes) == 0 {
				sev = 2
			}
			detail := fmt.Sprintf("%s (%d)", pod.Status, pod.Restarts)
			if len(pod.FailingProbes) > 0 && !isUnhealthyPodStatus(pod.Status) {
				detail = fmt.Sprintf("Probe fail (%d)", len(pod.FailingProbes))
			}
			items = append(items, hotspotItem{
				kind:      hotspotPod,
				name:      pod.Name,
				namespace: pod.Namespace,
				detail:    detail,
				severity:  sev,
				score:     10000 + float64(pod.Restarts)*50,
			})
		} else if pod.UsageCPUMillis > 0 || pod.UsageMemoryBytes > 0 {
			score := float64(pod.UsageCPUMillis) + float64(pod.UsageMemoryBytes)/(1024*1024)*0.8
			detail := fmt.Sprintf("%dm · %s", pod.UsageCPUMillis, format.Bytes(pod.UsageMemoryBytes))
			sev := 1
			if pod.CPUThrottledPct >= 15 {
				detail = fmt.Sprintf("%dm · %.0f%% thr", pod.UsageCPUMillis, pod.CPUThrottledPct)
				sev = 2
			}
			items = append(items, hotspotItem{
				kind:      hotspotPod,
				name:      pod.Name,
				namespace: pod.Namespace,
				detail:    detail,
				severity:  sev,
				score:     score,
			})
		}
	}

	for _, n := range snap.Nodes {
		cpuPct := safeRatio(float64(n.UsageCPUMillis), float64(n.AllocatableCPUMillis)) * 100
		memPct := safeRatio(float64(n.UsageMemoryBytes), float64(n.AllocatableMemoryBytes)) * 100
		if len(n.Pressures) > 0 || !strings.EqualFold(n.Status, "Ready") || cpuPct >= 70 || memPct >= 75 {
			sev := 2
			detail := fmt.Sprintf("C:%.0f%% M:%.0f%%", cpuPct, memPct)
			if len(n.Pressures) > 0 {
				detail = format.Truncate(strings.Join(n.Pressures, ","), 16)
			}
			if !strings.EqualFold(n.Status, "Ready") {
				sev = 3
				detail = n.Status
			}
			items = append(items, hotspotItem{
				kind:     hotspotNode,
				name:     n.Name,
				detail:   detail,
				severity: sev,
				score:    5000 + cpuPct*20 + memPct*15,
			})
		}
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].severity != items[j].severity {
			return items[i].severity > items[j].severity
		}
		if items[i].score != items[j].score {
			return items[i].score > items[j].score
		}
		return items[i].name < items[j].name
	})

	if len(items) > 8 {
		items = items[:8]
	}
	return items
}

func isUnhealthyPodStatus(status string) bool {
	switch status {
	case "CrashLoopBackOff", "OOMKilled", "Error", "Failed", "ImagePullBackOff", "ErrImagePull", "Evicted":
		return true
	default:
		return false
	}
}

func clusterCFSThrottlePct(snap *snapshot.Snapshot) float64 {
	if snap == nil || len(snap.Pods) == 0 {
		return 0
	}
	var sum float64
	var count int
	for _, p := range snap.Pods {
		if p.CPUThrottledPct > 0 {
			sum += p.CPUThrottledPct
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return sum / float64(count)
}

func safeRatio(num, den float64) float64 {
	if den <= 0 || num <= 0 {
		return 0
	}
	return math.Max(0, math.Min(1, num/den))
}

func shortNodeName(name string) string {
	if len(name) <= 12 {
		return name
	}
	return name[len(name)-12:]
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
