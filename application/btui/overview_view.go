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
	focusCPU
	focusMem
	focusHealth
	focusPSI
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
	badge     string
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

const doubleClickWindow = 450 * time.Millisecond

type overviewLayout struct {
	singleCol  bool
	healthRect Rect
	fleetRect  Rect
	cpuRect    Rect
	memRect    Rect
	netRect    Rect
	diskRect   Rect
	psiRect    Rect
	hotRect    Rect
}

// OverviewPage renders the [1] Overview Grafana/btop-style live Telemetry Wall.
type OverviewPage struct {
	windowIdx   int
	nodeOverlay bool
	focus       overviewFocus

	hotspots   []hotspotItem
	hotspotIdx int
	hasNetDisk bool

	lastClickTarget string
	lastClickAt     time.Time

	gHealth   bt.SmoothGauge
	gNodes    bt.SmoothGauge
	gPods     bt.SmoothGauge
	gDeploys  bt.SmoothGauge
	gCPUStall bt.SmoothGauge
	gMemStall bt.SmoothGauge
	gIOStall  bt.SmoothGauge
	gCFSThrot bt.SmoothGauge
}

// NewOverviewPage constructs an initialized OverviewPage.
func NewOverviewPage() *OverviewPage {
	return &OverviewPage{
		focus:     focusHotspots,
		gHealth:   bt.NewSmoothGauge(),
		gNodes:    bt.NewSmoothGauge(),
		gPods:     bt.NewSmoothGauge(),
		gDeploys:  bt.NewSmoothGauge(),
		gCPUStall: bt.NewSmoothGauge(),
		gMemStall: bt.NewSmoothGauge(),
		gIOStall:  bt.NewSmoothGauge(),
		gCFSThrot: bt.NewSmoothGauge(),
	}
}

func (p *OverviewPage) ID() string         { return "overview" }
func (p *OverviewPage) Title() string      { return "Overview" }
func (p *OverviewPage) ShortTitle() string { return "Ovw" }
func (p *OverviewPage) Key() string        { return "1" }

func (p *OverviewPage) ApplySnapshot(snap *snapshot.Snapshot, _ *history.Store, animate bool) {
	if snap == nil {
		return
	}
	s := snap.Summary
	p.hasNetDisk = strings.EqualFold(snap.Cluster.MetricsSource, "prometheus") ||
		s.NetworkRxRateBytesPerS > 0 || s.NetworkTxRateBytesPerS > 0 ||
		s.DiskReadRateBytesPerS > 0 || s.DiskWriteRateBytesPerS > 0

	p.gHealth.SetTarget(float64(s.HealthScore)/100.0, animate)
	p.gNodes.SetTarget(safeRatio(float64(s.NodesReady), float64(s.NodesCount)), animate)
	p.gPods.SetTarget(safeRatio(float64(s.PodsRunning), float64(s.PodsAvailable)), animate)
	p.gDeploys.SetTarget(safeRatio(float64(s.DeploymentsReady), float64(s.DeploymentsTotal)), animate)
	p.gCPUStall.SetTarget(math.Min(1, s.AvgNodeCPUStallPct/100.0), animate)
	p.gMemStall.SetTarget(math.Min(1, s.AvgNodeMemStallPct/100.0), animate)
	p.gIOStall.SetTarget(math.Min(1, s.AvgNodeIOStallPct/100.0), animate)
	p.gCFSThrot.SetTarget(math.Min(1, clusterCFSThrottlePct(snap)/100.0), animate)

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
	return p.gHealth.Active() || p.gNodes.Active() || p.gPods.Active() || p.gDeploys.Active() ||
		p.gCPUStall.Active() || p.gMemStall.Active() || p.gIOStall.Active() || p.gCFSThrot.Active()
}

func (p *OverviewPage) StepAnimations() bool {
	active := false
	for _, g := range []*bt.SmoothGauge{
		&p.gHealth, &p.gNodes, &p.gPods, &p.gDeploys,
		&p.gCPUStall, &p.gMemStall, &p.gIOStall, &p.gCFSThrot,
	} {
		if g.Step() {
			active = true
		}
	}
	return active
}

func (p *OverviewPage) SnapAnimations() {
	for _, g := range []*bt.SmoothGauge{
		&p.gHealth, &p.gNodes, &p.gPods, &p.gDeploys,
		&p.gCPUStall, &p.gMemStall, &p.gIOStall, &p.gCFSThrot,
	} {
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

func (p *OverviewPage) HandleMouseClick(x, y, bodyW, bodyH int) tea.Cmd {
	lay := p.computeLayout(bodyW, bodyH)

	switch {
	case lay.healthRect.Contains(x, y):
		p.focus = focusHealth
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
	case lay.psiRect.Contains(x, y):
		p.focus = focusPSI
	case lay.hotRect.Contains(x, y):
		p.focus = focusHotspots
		rowIdx := y - lay.hotRect.Y - 1 // inside top border
		if rowIdx >= 0 && rowIdx < len(p.hotspots) {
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
	return []bt.KeyHint{
		{Key: "tab", Label: "focus"},
		{Key: "t", Label: "window:" + overviewTimeWindows[p.windowIdx].label},
		{Key: "g", Label: "overlay"},
		{Key: "enter", Label: "inspect"},
	}
}

func (p *OverviewPage) computeLayout(w, availH int) overviewLayout {
	if w < 92 {
		// Single-column stacked layout for narrow terminals.
		h1 := clampInt(availH/5, 5, 6)
		h2 := clampInt(availH/3, 5, 10)
		h3 := clampInt(availH/3, 5, 10)
		h4 := max(4, availH-h1-h2-h3)
		return overviewLayout{
			singleCol:  true,
			healthRect: Rect{0, 0, w, h1},
			cpuRect:    Rect{0, h1, w, h2},
			memRect:    Rect{0, h1 + h2, w, h3},
			hotRect:    Rect{0, h1 + h2 + h3, w, h4},
		}
	}

	leftW := w / 2
	rightW := w - leftW

	row1H := clampInt(availH*18/100, 5, 6)
	row4H := clampInt(availH*22/100, 5, 8)
	remH := max(6, availH-row1H-row4H)

	if p.hasNetDisk {
		row2H := max(5, remH*60/100)
		row3H := max(4, remH-row2H)
		if row1H+row2H+row3H+row4H > availH {
			row4H = max(4, availH-row1H-row2H-row3H)
		}
		return overviewLayout{
			healthRect: Rect{0, 0, leftW, row1H},
			fleetRect:  Rect{leftW, 0, rightW, row1H},
			cpuRect:    Rect{0, row1H, leftW, row2H},
			memRect:    Rect{leftW, row1H, rightW, row2H},
			netRect:    Rect{0, row1H + row2H, leftW, row3H},
			diskRect:   Rect{leftW, row1H + row2H, rightW, row3H},
			psiRect:    Rect{0, row1H + row2H + row3H, leftW, row4H},
			hotRect:    Rect{leftW, row1H + row2H + row3H, rightW, row4H},
		}
	}

	// Metrics-server / no-metrics mode: collapse Net/Disk so CPU/Mem expand cleanly.
	row2H := remH
	return overviewLayout{
		healthRect: Rect{0, 0, leftW, row1H},
		fleetRect:  Rect{leftW, 0, rightW, row1H},
		cpuRect:    Rect{0, row1H, leftW, row2H},
		memRect:    Rect{leftW, row1H, rightW, row2H},
		psiRect:    Rect{0, row1H + row2H, leftW, row4H},
		hotRect:    Rect{leftW, row1H + row2H, rightW, row4H},
	}
}

func (p *OverviewPage) View(theme bt.Theme, w, h int, snap *snapshot.Snapshot, hist *history.Store) string {
	win := overviewTimeWindows[p.windowIdx]
	var series history.SeriesSet
	if hist != nil {
		series = hist.Extract(win.dur, 4)
	}

	lay := p.computeLayout(w, h)
	if lay.singleCol {
		return strings.Join([]string{
			p.renderHealthPanel(theme, lay.healthRect.W, lay.healthRect.H, snap),
			p.renderCPUPanel(theme, lay.cpuRect.W, lay.cpuRect.H, snap, series),
			p.renderMemPanel(theme, lay.memRect.W, lay.memRect.H, snap, series),
			p.renderHotspotsPanel(theme, lay.hotRect.W, lay.hotRect.H),
		}, "\n")
	}

	rows := []string{
		lipgloss.JoinHorizontal(lipgloss.Top,
			p.renderHealthPanel(theme, lay.healthRect.W, lay.healthRect.H, snap),
			p.renderFleetPanel(theme, lay.fleetRect.W, lay.fleetRect.H, snap),
		),
		lipgloss.JoinHorizontal(lipgloss.Top,
			p.renderCPUPanel(theme, lay.cpuRect.W, lay.cpuRect.H, snap, series),
			p.renderMemPanel(theme, lay.memRect.W, lay.memRect.H, snap, series),
		),
	}

	if p.hasNetDisk && lay.netRect.H > 0 {
		rows = append(rows, lipgloss.JoinHorizontal(lipgloss.Top,
			p.renderNetPanel(theme, lay.netRect.W, lay.netRect.H, snap, series),
			p.renderDiskPanel(theme, lay.diskRect.W, lay.diskRect.H, snap, series),
		))
	}

	rows = append(rows, lipgloss.JoinHorizontal(lipgloss.Top,
		p.renderPSIPanel(theme, lay.psiRect.W, lay.psiRect.H, snap),
		p.renderHotspotsPanel(theme, lay.hotRect.W, lay.hotRect.H),
	))

	return strings.Join(rows, "\n")
}

func (p *OverviewPage) renderHealthPanel(theme bt.Theme, w, h int, snap *snapshot.Snapshot) string {
	s := snap.Summary
	score := s.HealthScore
	statusLabel := "HEALTHY"
	glyph := "●"
	if score < 50 {
		statusLabel = "CRITICAL"
		glyph = "✕"
	} else if score < 80 {
		statusLabel = "DEGRADED"
		glyph = "▲"
	}

	hc := theme.HealthColor(score)
	barW := clampInt(w-32, 8, 22)
	scoreLine := fmt.Sprintf(" %s %s  %s  %s",
		theme.StyleFG(hc).Bold(true).Render(glyph),
		theme.StyleFG(theme.Text).Bold(true).Render(fmt.Sprintf("%d / 100", score)),
		theme.StyleFG(hc).Bold(true).Render(statusLabel),
		bt.RenderMeter(theme, p.gHealth.Value(), barW, false, hc),
	)

	sliText := "n/a"
	if s.SLIAvailable {
		if s.SLIUnhealthyComponents > 0 {
			sliText = theme.StyleFG(theme.Crit).Render(fmt.Sprintf("%d fail", s.SLIUnhealthyComponents))
		} else {
			sliText = theme.StyleFG(theme.OK).Render("OK")
		}
	}
	ksmText := "off"
	if s.KSMAvailable {
		ksmText = theme.StyleFG(theme.OK).Render("active")
	}

	srcName := snap.Cluster.MetricsSource
	if srcName == "" {
		srcName = "none"
	}
	metaLine := fmt.Sprintf(" %s %s · %s %s · %s %s · %s %s",
		theme.StyleFG(theme.Muted).Render("Up"),
		theme.StyleFG(theme.Text).Render(format.Uptime(s.Uptime)),
		theme.StyleFG(theme.Muted).Render("Src"),
		theme.StyleFG(theme.Accent).Render(srcName),
		theme.StyleFG(theme.Muted).Render("SLIs"),
		sliText,
		theme.StyleFG(theme.Muted).Render("KSM"),
		ksmText,
	)

	signalsLine := " " + theme.StyleFG(theme.Muted).Render("Signals: ") + p.buildSignalPills(theme, snap)

	body := strings.Join([]string{scoreLine, metaLine, signalsLine}, "\n")
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:      "Cluster Health",
		RightTitle: fmt.Sprintf("%d ns", s.Namespaces),
		Width:      w,
		Height:     h,
		Focused:    p.focus == focusHealth,
	}, body)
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
	if s.AvgNodeCPUStallPct >= 5.0 {
		pills = append(pills, theme.StyleFG(theme.Warn).Render(fmt.Sprintf("▲ CPU Stall %.1f%%", s.AvgNodeCPUStallPct)))
	}
	if len(pills) == 0 {
		return theme.StyleFG(theme.OK).Render("● All clear")
	}
	return strings.Join(pills, theme.StyleFG(theme.Subtle).Render(" · "))
}

func (p *OverviewPage) renderFleetPanel(theme bt.Theme, w, h int, snap *snapshot.Snapshot) string {
	s := snap.Summary
	barW := clampInt(w-34, 8, 22)

	rows := []string{
		p.renderFleetRow(theme, "Nodes", fmt.Sprintf("%d/%d Ready", s.NodesReady, s.NodesCount), p.gNodes.Value(), barW, theme.OK),
		p.renderFleetRow(theme, "Pods", fmt.Sprintf("%d/%d Run", s.PodsRunning, s.PodsAvailable), p.gPods.Value(), barW, theme.Accent),
		p.renderFleetRow(theme, "Deploys", fmt.Sprintf("%d/%d Ready", s.DeploymentsReady, s.DeploymentsTotal), p.gDeploys.Value(), barW, theme.OK),
		fmt.Sprintf(" %-8s %s",
			theme.StyleFG(theme.Muted).Render("Extra"),
			theme.StyleFG(theme.Text).Render(fmt.Sprintf("Jobs %d · Cron %d · STS %d · DS %d/%d",
				s.JobsCount, s.CronJobsCount, s.StatefulSetsReady, s.DaemonSetsReady, s.DaemonSetsDesired)),
		),
	}

	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:      "Fleet Status",
		RightTitle: fmt.Sprintf("%d ctrs · %d rst", s.ContainerCount, s.ContainerRestarts),
		Width:      w,
		Height:     h,
	}, strings.Join(rows, "\n"))
}

func (p *OverviewPage) renderFleetRow(theme bt.Theme, label, counts string, ratio float64, barW int, col color.Color) string {
	pct := int(math.Round(ratio * 100))
	return fmt.Sprintf(" %-8s %-13s %s %s",
		theme.StyleFG(theme.Muted).Render(label),
		theme.StyleFG(theme.Text).Render(counts),
		bt.RenderMeter(theme, ratio, barW, false, col),
		theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%3d%%", pct)),
	)
}

func (p *OverviewPage) renderCPUPanel(theme bt.Theme, w, h int, snap *snapshot.Snapshot, series history.SeriesSet) string {
	s := snap.Summary
	cpuPct := safeRatio(float64(s.UsageCPUMillis), float64(s.AllocatableCPUMillis)) * 100
	reqPct := safeRatio(float64(s.RequestedCPUMillis), float64(s.AllocatableCPUMillis)) * 100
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

	chart := bt.RenderAreaChart(theme, series.CPU, bt.AreaChartOpts{
		Width:       max(10, w-2),
		Height:      max(2, h-2),
		MaxValue:    100,
		YTopLabel:   "100%",
		YMidLabel:   "50%",
		YBotLabel:   "0%",
		XStartLabel: win.label,
		XEndLabel:   "now",
		Overlays:    overlays,
	})

	modeTag := ""
	if p.nodeOverlay {
		modeTag = " [nodes]"
	}
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:       fmt.Sprintf("CPU %.1f%%%s", cpuPct, modeTag),
		RightTitle:  fmt.Sprintf("%s / %s cores", format.Cores(s.UsageCPUMillis), format.Cores(s.AllocatableCPUMillis)),
		FooterLeft:  fmt.Sprintf("req %sc (%.0f%%) · peak %.0f%% · throt %.1f%%", format.Cores(s.RequestedCPUMillis), reqPct, series.PeakCPU, clusterCFSThrottlePct(snap)),
		FooterRight: win.label,
		Width:       w,
		Height:      h,
		Focused:     p.focus == focusCPU,
	}, chart)
}

func (p *OverviewPage) renderMemPanel(theme bt.Theme, w, h int, snap *snapshot.Snapshot, series history.SeriesSet) string {
	s := snap.Summary
	memPct := safeRatio(float64(s.UsageMemoryBytes), float64(s.AllocatableMemoryBytes)) * 100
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

	chart := bt.RenderAreaChart(theme, series.Mem, bt.AreaChartOpts{
		Width:       max(10, w-2),
		Height:      max(2, h-2),
		MaxValue:    100,
		YTopLabel:   "100%",
		YMidLabel:   "50%",
		YBotLabel:   "0%",
		XStartLabel: win.label,
		XEndLabel:   "now",
		Overlays:    overlays,
	})

	modeTag := ""
	if p.nodeOverlay {
		modeTag = " [nodes]"
	}
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:       fmt.Sprintf("Memory %.1f%%%s", memPct, modeTag),
		RightTitle:  fmt.Sprintf("%s / %s", format.Bytes(s.UsageMemoryBytes), format.Bytes(s.AllocatableMemoryBytes)),
		FooterLeft:  fmt.Sprintf("req %s (%.0f%%) · peak %.0f%% · OOMs %d", format.Bytes(s.RequestedMemoryBytes), reqPct, series.PeakMem, s.OOMKillCount),
		FooterRight: win.label,
		Width:       w,
		Height:      h,
		Focused:     p.focus == focusMem,
	}, chart)
}

func (p *OverviewPage) renderNetPanel(theme bt.Theme, w, h int, snap *snapshot.Snapshot, series history.SeriesSet) string {
	s := snap.Summary
	chart := bt.RenderMirrorChart(theme, series.NetRx, series.NetTx, bt.MirrorChartOpts{
		Width:       max(10, w-2),
		Height:      max(2, h-2),
		TopLabel:    "RX",
		BottomLabel: "TX",
		TopColor:    theme.RxColor,
		BottomColor: theme.TxColor,
	})
	footerLeft := fmt.Sprintf("peak ↓%s ↑%s", format.BytesRate(series.PeakRx), format.BytesRate(series.PeakTx))
	if snap.Network != nil && (snap.Network.Summary.DropsPerSec > 0 || snap.Network.Summary.ErrorsPerSec > 0) {
		footerLeft += fmt.Sprintf(" · drops %.1f/s", snap.Network.Summary.DropsPerSec)
	}
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:      "Network I/O",
		RightTitle: fmt.Sprintf("↓%s  ↑%s", format.BytesRate(s.NetworkRxRateBytesPerS), format.BytesRate(s.NetworkTxRateBytesPerS)),
		FooterLeft: footerLeft,
		Width:      w,
		Height:     h,
	}, chart)
}

func (p *OverviewPage) renderDiskPanel(theme bt.Theme, w, h int, snap *snapshot.Snapshot, series history.SeriesSet) string {
	s := snap.Summary
	chart := bt.RenderMirrorChart(theme, series.DiskRd, series.DiskWr, bt.MirrorChartOpts{
		Width:       max(10, w-2),
		Height:      max(2, h-2),
		TopLabel:    "RD",
		BottomLabel: "WR",
		TopColor:    theme.DiskRead,
		BottomColor: theme.DiskWrite,
	})
	footerLeft := fmt.Sprintf("PVs: %d · PVCs: %d · Vols: %d", s.PVCount, s.PVCCount, s.VolumesInUse)
	if snap.Storage != nil && snap.Storage.Summary.HighFillCount > 0 {
		footerLeft += fmt.Sprintf(" · %d high-fill PVCs", snap.Storage.Summary.HighFillCount)
	}
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:      "Disk I/O",
		RightTitle: fmt.Sprintf("R:%s  W:%s", format.BytesRate(s.DiskReadRateBytesPerS), format.BytesRate(s.DiskWriteRateBytesPerS)),
		FooterLeft: footerLeft,
		Width:      w,
		Height:     h,
	}, chart)
}

func (p *OverviewPage) renderPSIPanel(theme bt.Theme, w, h int, snap *snapshot.Snapshot) string {
	barW := clampInt(w-32, 8, 22)
	rows := []string{
		p.renderPressureRow(theme, "CPU Stall", p.gCPUStall.Value(), barW, 5, 15),
		p.renderPressureRow(theme, "MEM Stall", p.gMemStall.Value(), barW, 5, 15),
		p.renderPressureRow(theme, "I/O Stall", p.gIOStall.Value(), barW, 5, 15),
		p.renderPressureRow(theme, "CFS Throt", p.gCFSThrot.Value(), barW, 10, 25),
	}
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:      "Kernel Pressure (PSI & CFS)",
		RightTitle: fmt.Sprintf("avg %d nodes", snap.Summary.NodesCount),
		Width:      w,
		Height:     h,
		Focused:    p.focus == focusPSI,
	}, strings.Join(rows, "\n"))
}

func (p *OverviewPage) renderPressureRow(theme bt.Theme, label string, ratio float64, barW int, warnPct, critPct float64) string {
	pct := ratio * 100
	status := theme.StyleFG(theme.OK).Render("● ok")
	if pct >= critPct {
		status = theme.StyleFG(theme.Crit).Bold(true).Render("✕ crit")
	} else if pct >= warnPct {
		status = theme.StyleFG(theme.Warn).Render("▲ elev")
	}
	return fmt.Sprintf(" %-10s %s %5.1f%%  %s",
		theme.StyleFG(theme.Muted).Render(label),
		bt.RenderMeter(theme, ratio, barW, true, nil),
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

	var lines []string
	limit := min(maxRows, len(p.hotspots))
	for i := 0; i < limit; i++ {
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

		nameBudget := clampInt(innerW-28, 12, 30)
		label := format.Truncate(item.name, nameBudget)
		prefix := " "
		if selected {
			prefix = "▸"
		}

		if selected {
			raw := fmt.Sprintf("%s %s %-*s  %s", prefix, glyph, nameBudget, label, item.detail)
			selStyle := lipgloss.NewStyle().Bold(true)
			if theme.Monochrome {
				selStyle = selStyle.Reverse(true)
			} else {
				selStyle = selStyle.Background(theme.SelectBg).Foreground(theme.SelectFg)
			}
			lines = append(lines, selStyle.Render(bt.FitLine(raw, innerW)))
		} else {
			line := fmt.Sprintf(" %s %s  %s",
				theme.StyleFG(col).Bold(item.severity >= 2).Render(glyph),
				theme.StyleFG(theme.Text).Render(fmt.Sprintf("%-*s", nameBudget, label)),
				theme.StyleFG(theme.Muted).Render(item.detail),
			)
			lines = append(lines, bt.FitLine(line, innerW))
		}
	}

	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:      "Hotspots (Enter to inspect)",
		RightTitle: fmt.Sprintf("%d/%d", p.hotspotIdx+1, len(p.hotspots)),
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
			detail := fmt.Sprintf("%s (%d rst)", pod.Status, pod.Restarts)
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
			detail := fmt.Sprintf("%dm CPU · %s MEM", pod.UsageCPUMillis, format.Bytes(pod.UsageMemoryBytes))
			sev := 1
			if pod.CPUThrottledPct >= 15 {
				detail = fmt.Sprintf("%dm CPU · %.0f%% throt", pod.UsageCPUMillis, pod.CPUThrottledPct)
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
			detail := fmt.Sprintf("CPU %.0f%% · MEM %.0f%%", cpuPct, memPct)
			if len(n.Pressures) > 0 {
				detail = strings.Join(n.Pressures, ",") + " · " + detail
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
