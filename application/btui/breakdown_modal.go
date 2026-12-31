package btui

import (
	"fmt"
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

// BreakdownModal renders a floating contextual drill-down modal for [1] Overview
// telemetry panels (CPU, Memory, and Kernel Pressure PSI & CFS).
//
// Users can inspect expanded charts (with per-node overlays), browse ranked
// Top Pods / Top Nodes / Throttled Pods tables, and press Enter on any row to
// inspect that Pod or Node via InspectorModal (Esc unwinds back to BreakdownModal).
type BreakdownModal struct {
	kind        BreakdownKind
	tabIdx      int // 0 = primary table, 1 = secondary table
	selectedIdx int
	windowIdx   int
	nodeOverlay bool

	lastClickRow int
	lastClickAt  time.Time
}

// NewBreakdownModal constructs a BreakdownModal for the given telemetry panel kind.
func NewBreakdownModal(kind BreakdownKind) *BreakdownModal {
	return &BreakdownModal{
		kind:         kind,
		tabIdx:       0,
		nodeOverlay:  true, // show per-node breakdown traces by default inside modal
		lastClickRow: -1,
	}
}

func (bm *BreakdownModal) title() string {
	switch bm.kind {
	case BreakdownCPU:
		return "CPU Breakdown"
	case BreakdownMemory:
		return "Memory Breakdown"
	case BreakdownPressure:
		return "Kernel Pressure Breakdown (PSI & CFS)"
	default:
		return "Telemetry Breakdown"
	}
}

func (bm *BreakdownModal) tabLabels() []string {
	switch bm.kind {
	case BreakdownCPU:
		return []string{"Top Pods", "Top Nodes"}
	case BreakdownMemory:
		return []string{"Top Pods", "Top Nodes"}
	case BreakdownPressure:
		return []string{"Nodes (PSI & Conditions)", "Throttled Pods (CFS)"}
	default:
		return []string{"Items"}
	}
}

func (bm *BreakdownModal) KeyHints() []bt.KeyHint {
	hints := []bt.KeyHint{
		{Key: "tab/1-2", Label: "view"},
		{Key: "↑/↓", Label: "select"},
		{Key: "↵", Label: "inspect"},
	}
	if bm.kind == BreakdownCPU || bm.kind == BreakdownMemory {
		ovLbl := "cluster"
		if !bm.nodeOverlay {
			ovLbl = "nodes"
		}
		hints = append(hints,
			bt.KeyHint{Key: "t", Label: overviewTimeWindows[bm.windowIdx].label},
			bt.KeyHint{Key: "g", Label: ovLbl},
		)
	}
	hints = append(hints, bt.KeyHint{Key: "esc", Label: "close"})
	return hints
}

func (bm *BreakdownModal) modalRect(screenW, screenH int) Rect {
	mw := clampInt(screenW*86/100, 62, min(132, max(62, screenW-4)))
	mh := clampInt(screenH*82/100, 16, min(38, max(16, screenH-4)))
	mx := max(0, (screenW-mw)/2)
	my := max(0, (screenH-mh)/2)
	return Rect{X: mx, Y: my, W: mw, H: mh}
}

// HandleKey processes keyboard input while the BreakdownModal is open.
// Returns closed=true when Esc closes the modal.
func (bm *BreakdownModal) HandleKey(msg tea.KeyPressMsg, snap *snapshot.Snapshot) (closed bool, cmd tea.Cmd) {
	k := msg.String()
	tabs := bm.tabLabels()

	switch k {
	case "esc":
		return true, nil
	case "tab", "right", "l":
		if len(tabs) > 1 {
			bm.tabIdx = (bm.tabIdx + 1) % len(tabs)
			bm.selectedIdx = 0
		}
		return false, nil
	case "shift+tab", "left", "h":
		if len(tabs) > 1 {
			bm.tabIdx = (bm.tabIdx - 1 + len(tabs)) % len(tabs)
			bm.selectedIdx = 0
		}
		return false, nil
	case "1":
		bm.tabIdx = 0
		bm.selectedIdx = 0
		return false, nil
	case "2":
		if len(tabs) > 1 {
			bm.tabIdx = 1
			bm.selectedIdx = 0
		}
		return false, nil
	case "t":
		if bm.kind == BreakdownCPU || bm.kind == BreakdownMemory {
			bm.windowIdx = (bm.windowIdx + 1) % len(overviewTimeWindows)
		}
		return false, nil
	case "g":
		if bm.kind == BreakdownCPU || bm.kind == BreakdownMemory {
			bm.nodeOverlay = !bm.nodeOverlay
		}
		return false, nil
	case "up", "k":
		if bm.selectedIdx > 0 {
			bm.selectedIdx--
		}
		return false, nil
	case "down", "j":
		if n := bm.rowCount(snap); bm.selectedIdx < n-1 {
			bm.selectedIdx++
		}
		return false, nil
	case "pgup":
		bm.selectedIdx = max(0, bm.selectedIdx-6)
		return false, nil
	case "pgdown":
		if n := bm.rowCount(snap); n > 0 {
			bm.selectedIdx = min(n-1, bm.selectedIdx+6)
		}
		return false, nil
	case "enter":
		if target, ok := bm.selectedTarget(snap); ok {
			return false, func() tea.Msg {
				return OpenInspectorMsg{Target: target}
			}
		}
		return false, nil
	}
	return false, nil
}

// HandleMouseClick handles clicks on the backdrop, close button, sub-tabs, and table rows.
func (bm *BreakdownModal) HandleMouseClick(x, y, screenW, screenH int, snap *snapshot.Snapshot) (closed bool, cmd tea.Cmd) {
	mr := bm.modalRect(screenW, screenH)
	if !mr.Contains(x, y) {
		return true, nil
	}
	// Top-right close '✕'.
	if y == mr.Y && x >= mr.X+mr.W-6 {
		return true, nil
	}

	chartH := bm.topSectionHeight(mr.H - 2)
	tabRowY := mr.Y + 1 + chartH

	// Clicking the sub-tab strip switches tabs.
	if y == tabRowY {
		relX := x - (mr.X + 1)
		tabs := bm.tabLabels()
		curX := 1
		for i, lbl := range tabs {
			pillW := len(fmt.Sprintf(" %d %s ", i+1, lbl))
			if relX >= curX && relX < curX+pillW {
				bm.tabIdx = i
				bm.selectedIdx = 0
				return false, nil
			}
			curX += pillW + 1
		}
		return false, nil
	}

	// Table rows start below tabRowY + 1 (table header row is at tabRowY+1).
	tableStartY := tabRowY + 2
	if y >= tableStartY && y < mr.Y+mr.H-1 {
		rowIdx := y - tableStartY
		n := bm.rowCount(snap)
		if rowIdx >= 0 && rowIdx < n {
			now := time.Now()
			isDouble := rowIdx == bm.lastClickRow && now.Sub(bm.lastClickAt) <= doubleClickWindow
			bm.selectedIdx = rowIdx
			bm.lastClickRow = rowIdx
			bm.lastClickAt = now
			if isDouble {
				if target, ok := bm.selectedTarget(snap); ok {
					return false, func() tea.Msg {
						return OpenInspectorMsg{Target: target}
					}
				}
			}
		}
	}
	return false, nil
}

// HandleMouseWheel scrolls selection inside the active breakdown table.
func (bm *BreakdownModal) HandleMouseWheel(up bool, snap *snapshot.Snapshot) {
	if up {
		if bm.selectedIdx > 0 {
			bm.selectedIdx--
		}
	} else {
		if n := bm.rowCount(snap); bm.selectedIdx < n-1 {
			bm.selectedIdx++
		}
	}
}

func (bm *BreakdownModal) topSectionHeight(innerH int) int {
	if bm.kind == BreakdownPressure {
		return 6 // 2 summary rows + 3-row bordered Insight box + 1 blank separator
	}
	return clampInt(innerH*38/100, 6, 11)
}

func (bm *BreakdownModal) rowCount(snap *snapshot.Snapshot) int {
	if snap == nil {
		return 0
	}
	switch bm.kind {
	case BreakdownCPU:
		if bm.tabIdx == 0 {
			return len(snap.Pods)
		}
		return len(snap.Nodes)
	case BreakdownMemory:
		if bm.tabIdx == 0 {
			return len(snap.Pods)
		}
		return len(snap.Nodes)
	case BreakdownPressure:
		if bm.tabIdx == 0 {
			return len(snap.Nodes)
		}
		return len(sortedThrottledPods(snap))
	}
	return 0
}

func (bm *BreakdownModal) selectedTarget(snap *snapshot.Snapshot) (InspectorTarget, bool) {
	if snap == nil || bm.selectedIdx < 0 {
		return InspectorTarget{}, false
	}
	switch bm.kind {
	case BreakdownCPU:
		if bm.tabIdx == 0 {
			pods := sortedPodsByCPU(snap)
			if bm.selectedIdx < len(pods) {
				p := pods[bm.selectedIdx]
				return InspectorTarget{Kind: InspectorPod, Namespace: p.Namespace, Name: p.Name}, true
			}
		} else {
			nodes := sortedNodesByCPU(snap)
			if bm.selectedIdx < len(nodes) {
				return InspectorTarget{Kind: InspectorNode, Name: nodes[bm.selectedIdx].Name}, true
			}
		}
	case BreakdownMemory:
		if bm.tabIdx == 0 {
			pods := sortedPodsByMem(snap)
			if bm.selectedIdx < len(pods) {
				p := pods[bm.selectedIdx]
				return InspectorTarget{Kind: InspectorPod, Namespace: p.Namespace, Name: p.Name}, true
			}
		} else {
			nodes := sortedNodesByMem(snap)
			if bm.selectedIdx < len(nodes) {
				return InspectorTarget{Kind: InspectorNode, Name: nodes[bm.selectedIdx].Name}, true
			}
		}
	case BreakdownPressure:
		if bm.tabIdx == 0 {
			nodes := sortedNodesByPressure(snap)
			if bm.selectedIdx < len(nodes) {
				return InspectorTarget{Kind: InspectorNode, Name: nodes[bm.selectedIdx].Name}, true
			}
		} else {
			pods := sortedThrottledPods(snap)
			if bm.selectedIdx < len(pods) {
				p := pods[bm.selectedIdx]
				return InspectorTarget{Kind: InspectorPod, Namespace: p.Namespace, Name: p.Name}, true
			}
		}
	}
	return InspectorTarget{}, false
}

// View renders the centered floating BreakdownModal panel.
func (bm *BreakdownModal) View(theme bt.Theme, screenW, screenH int, snap *snapshot.Snapshot, hist *history.Store) string {
	mr := bm.modalRect(screenW, screenH)
	innerW := max(24, mr.W-2)
	innerH := max(10, mr.H-2)
	topH := bm.topSectionHeight(innerH)
	tableH := max(4, innerH-topH-1) // 1 row for sub-tab strip

	if n := bm.rowCount(snap); n == 0 {
		bm.selectedIdx = 0
	} else if bm.selectedIdx >= n {
		bm.selectedIdx = n - 1
	}

	topBlock := bm.renderTopSection(theme, innerW, topH, snap, hist)
	tabStrip := bm.renderTabStrip(theme, innerW, snap)
	tableBlock := bm.renderTableSection(theme, innerW, tableH, snap)

	body := topBlock + "\n" + tabStrip + "\n" + tableBlock
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:      bm.title(),
		RightTitle: "✕",
		Width:      mr.W,
		Height:     mr.H,
		Focused:    true,
	}, body)
}

func (bm *BreakdownModal) renderTabStrip(theme bt.Theme, w int, snap *snapshot.Snapshot) string {
	tabs := bm.tabLabels()
	var parts []string
	for i, lbl := range tabs {
		text := fmt.Sprintf(" %d %s ", i+1, lbl)
		if i == bm.tabIdx {
			if theme.Monochrome {
				parts = append(parts, lipgloss.NewStyle().Reverse(true).Bold(true).Render(text))
			} else {
				parts = append(parts, lipgloss.NewStyle().Background(theme.PillActiveBg).Foreground(theme.PillActiveFg).Bold(true).Render(text))
			}
		} else {
			parts = append(parts, theme.StyleFG(theme.Muted).Render(text))
		}
	}
	hint := theme.StyleFG(theme.Subtle).Render("Enter to inspect selected resource")
	left := " " + strings.Join(parts, " ")
	gap := max(1, w-lipgloss.Width(left)-lipgloss.Width(hint)-1)
	return bt.FitLine(left+strings.Repeat(" ", gap)+hint, w)
}

func (bm *BreakdownModal) renderTopSection(theme bt.Theme, w, h int, snap *snapshot.Snapshot, hist *history.Store) string {
	if snap == nil {
		return normalizeBlockHeight(" "+theme.StyleFG(theme.Muted).Render("Waiting for cluster telemetry..."), w, h)
	}
	s := snap.Summary

	if bm.kind == BreakdownPressure {
		pressNodes := 0
		psiSupportedNodes := 0
		maxFullMem, maxFullIO := 0.0, 0.0
		for _, n := range snap.Nodes {
			if len(n.Pressures) > 0 {
				pressNodes++
			}
			if n.PSIKernelSupported || maxPSIPct(n.PSI) > 0 {
				psiSupportedNodes++
			}
			if n.PSI.MemStalledPct > maxFullMem {
				maxFullMem = n.PSI.MemStalledPct
			}
			if n.PSI.IOStalledPct > maxFullIO {
				maxFullIO = n.PSI.IOStalledPct
			}
		}
		throtPods := 0
		for _, p := range snap.Pods {
			if p.CPUThrottledPct >= 10 {
				throtPods++
			}
		}
		cfsPct := clusterCFSThrottlePct(snap)
		psiNA := psiSupportedNodes == 0 && !strings.EqualFold(snap.Cluster.MetricsSource, "prometheus")

		cpuPSI := stylePSIPct(theme, s.AvgNodeCPUStallPct)
		memPSI := stylePSIPct(theme, s.AvgNodeMemStallPct)
		ioPSI := stylePSIPct(theme, s.AvgNodeIOStallPct)
		if psiNA {
			na := theme.StyleFG(theme.Muted).Render("n/a")
			cpuPSI, memPSI, ioPSI = na, na, na
		}

		line1 := fmt.Sprintf(" %s %s  ·  %s %s  ·  %s %s  ·  %s %s",
			theme.StyleFG(theme.Muted).Render("Avg CPU Stall"), cpuPSI,
			theme.StyleFG(theme.Muted).Render("MEM Stall"), memPSI,
			theme.StyleFG(theme.Muted).Render("I/O Stall"), ioPSI,
			theme.StyleFG(theme.Muted).Render("CFS Throttle"), styleThrottlePct(theme, cfsPct),
		)
		if maxFullMem >= 0.5 || maxFullIO >= 0.5 {
			line1 += fmt.Sprintf("  ·  %s MEM %.1f%% / IO %.1f%%",
				theme.StyleFG(theme.Crit).Bold(true).Render("Full Stall"), maxFullMem, maxFullIO)
		}

		pressCol := theme.OK
		if pressNodes > 0 {
			pressCol = theme.Crit
		}
		throtCol := theme.OK
		if throtPods > 0 {
			throtCol = theme.Warn
		}
		oomCol := theme.OK
		if s.OOMKillCount > 0 {
			oomCol = theme.Crit
		}
		line2 := fmt.Sprintf(" %s %s  ·  %s %s  ·  %s %s  ·  %s %d nodes",
			theme.StyleFG(theme.Muted).Render("Pressured Nodes"), theme.StyleFG(pressCol).Bold(pressNodes > 0).Render(fmt.Sprintf("%d", pressNodes)),
			theme.StyleFG(theme.Muted).Render("Throttled Pods (≥10%)"), theme.StyleFG(throtCol).Bold(throtPods > 0).Render(fmt.Sprintf("%d", throtPods)),
			theme.StyleFG(theme.Muted).Render("OOMKills"), theme.StyleFG(oomCol).Bold(s.OOMKillCount > 0).Render(fmt.Sprintf("%d", s.OOMKillCount)),
			theme.StyleFG(theme.Muted).Render("Cluster"), len(snap.Nodes),
		)

		insightBox := renderPressureInsightBox(theme, w, snap, pressNodes, throtPods, cfsPct, psiNA)
		return normalizeBlockHeight(line1+"\n"+line2+"\n"+insightBox+"\n", w, h)
	}

	win := overviewTimeWindows[bm.windowIdx]
	var series history.SeriesSet
	if hist != nil {
		series = hist.Extract(win.dur, 6)
	}

	var (
		summaryLine string
		chartSeries []float64
		overlays    []bt.OverlaySeries
		peak        float64
		reqPct      float64
	)

	if bm.kind == BreakdownCPU {
		cpuPct := safeRatio(float64(s.UsageCPUMillis), float64(s.AllocatableCPUMillis)) * 100
		reqPct = safeRatio(float64(s.RequestedCPUMillis), float64(s.AllocatableCPUMillis)) * 100
		effPct := safeRatio(float64(s.UsageCPUMillis), float64(s.RequestedCPUMillis)) * 100
		peak = math.Max(series.PeakCPU, cpuPct)
		chartSeries = series.CPU
		if bm.nodeOverlay && len(series.TopNodes) > 0 {
			for i, name := range series.TopNodes {
				overlays = append(overlays, bt.OverlaySeries{
					Label:  shortNodeName(name),
					Values: series.NodeCPU[name],
					Color:  theme.NodePalette[i%len(theme.NodePalette)],
				})
			}
		}
		summaryLine = fmt.Sprintf(" %s %s (%s / %s cores) · %s %sc (%.0f%%) · %s %.0f%% · %s %.0f%% · %s %s",
			theme.StyleFG(theme.Muted).Render("Usage"),
			theme.StyleFG(theme.Text).Bold(true).Render(fmt.Sprintf("%.1f%%", cpuPct)),
			format.Cores(s.UsageCPUMillis), format.Cores(s.AllocatableCPUMillis),
			theme.StyleFG(theme.Muted).Render("Requested"), format.Cores(s.RequestedCPUMillis), reqPct,
			theme.StyleFG(theme.Muted).Render("Peak"), peak,
			theme.StyleFG(theme.Muted).Render("Eff"), effPct,
			theme.StyleFG(theme.Muted).Render("CFS Throt"), styleThrottlePct(theme, clusterCFSThrottlePct(snap)),
		)
	} else {
		memPct := safeRatio(float64(s.UsageMemoryBytes), float64(s.AllocatableMemoryBytes)) * 100
		reqPct = safeRatio(float64(s.RequestedMemoryBytes), float64(s.AllocatableMemoryBytes)) * 100
		peak = math.Max(series.PeakMem, memPct)
		chartSeries = series.Mem
		if bm.nodeOverlay && len(series.TopNodes) > 0 {
			for i, name := range series.TopNodes {
				overlays = append(overlays, bt.OverlaySeries{
					Label:  shortNodeName(name),
					Values: series.NodeMem[name],
					Color:  theme.NodePalette[i%len(theme.NodePalette)],
				})
			}
		}
		oomStyle := theme.StyleFG(theme.OK)
		if s.OOMKillCount > 0 {
			oomStyle = theme.StyleFG(theme.Crit).Bold(true)
		}
		summaryLine = fmt.Sprintf(" %s %s (%s / %s) · %s %s (%.0f%%) · %s %.0f%% · %s %s",
			theme.StyleFG(theme.Muted).Render("Usage"),
			theme.StyleFG(theme.Text).Bold(true).Render(fmt.Sprintf("%.1f%%", memPct)),
			format.Bytes(s.UsageMemoryBytes), format.Bytes(s.AllocatableMemoryBytes),
			theme.StyleFG(theme.Muted).Render("Requested"), format.Bytes(s.RequestedMemoryBytes), reqPct,
			theme.StyleFG(theme.Muted).Render("Peak"), peak,
			theme.StyleFG(theme.Muted).Render("OOMKills"), oomStyle.Render(fmt.Sprintf("%d", s.OOMKillCount)),
		)
	}

	maxY := choosePercentCeiling(peak, reqPct, len(overlays) == 0)
	refVal := 0.0
	refLbl := ""
	if reqPct > 3 {
		refVal = reqPct
		refLbl = fmt.Sprintf("req %.0f%%", reqPct)
	}

	chartH := max(3, h-2)
	chart := bt.RenderAreaChart(theme, chartSeries, bt.AreaChartOpts{
		Width:         w,
		Height:        chartH,
		MaxValue:      maxY,
		ColorScaleMax: 100,
		YTopLabel:     fmt.Sprintf("%.0f%%", maxY),
		YMidLabel:     fmt.Sprintf("%.0f%%", maxY/2),
		YBotLabel:     "0%",
		XStartLabel:   win.label,
		XEndLabel:     "now",
		ShowGrid:      true,
		RefLineValue:  refVal,
		RefLineLabel:  refLbl,
		Overlays:      overlays,
	})
	return normalizeBlockHeight(summaryLine+"\n"+chart+"\n", w, h)
}

func (bm *BreakdownModal) renderTableSection(theme bt.Theme, w, h int, snap *snapshot.Snapshot) string {
	if snap == nil {
		return normalizeBlockHeight(" "+theme.StyleFG(theme.Muted).Render("No cluster data yet."), w, h)
	}
	reqOnly := isMetricsDisabled(snap)

	switch bm.kind {
	case BreakdownCPU:
		if bm.tabIdx == 0 {
			pods := sortedPodsByCPU(snap)
			cols := []bt.TableColumn{
				{Title: "NAMESPACE", Width: 14, Priority: 1},
				{Title: "POD", Width: 24, FlexWeight: 2, Priority: 0},
				{Title: "NODE", Width: 16, FlexWeight: 1, Priority: 2},
				{Title: "CPU", Width: 8, AlignRight: true, Priority: 0},
				{Title: "REQ", Width: 8, AlignRight: true, Priority: 0},
				{Title: "EFF", Width: 6, AlignRight: true, Priority: 1},
				{Title: "THROTTLE", Width: 9, AlignRight: true, Priority: 0},
				{Title: "STATUS", Width: 12, Priority: 1},
			}
			rows := make([]bt.TableRow, len(pods))
			for i, p := range pods {
				cpuStr := fmt.Sprintf("%dm", p.UsageCPUMillis)
				if reqOnly {
					cpuStr = theme.StyleFG(theme.Muted).Render("n/a")
				}
				reqStr := theme.StyleFG(theme.Muted).Render("—")
				effStr := theme.StyleFG(theme.Muted).Render("—")
				if p.RequestedCPUMillis > 0 {
					reqStr = fmt.Sprintf("%dm", p.RequestedCPUMillis)
					if !reqOnly {
						eff := float64(p.UsageCPUMillis) / float64(p.RequestedCPUMillis) * 100
						effStyle := theme.StyleFG(theme.OK)
						if eff >= 120 {
							effStyle = theme.StyleFG(theme.Warn)
						}
						effStr = effStyle.Render(fmt.Sprintf("%.0f%%", eff))
					}
				}
				rows[i] = bt.TableRow{
					Cells: []string{
						theme.StyleFG(theme.Muted).Render(p.Namespace),
						theme.StyleFG(theme.Text).Render(p.Name),
						theme.StyleFG(theme.Muted).Render(emptyDash(p.Node)),
						theme.StyleFG(theme.Text).Bold(true).Render(cpuStr),
						reqStr,
						effStr,
						styleThrottlePct(theme, p.CPUThrottledPct),
						stylePodStatus(theme, p.Status),
					},
				}
			}
			return bt.RenderTable(theme, cols, rows, bt.TableOpts{
				Width: w, Height: h, Selected: bm.selectedIdx, Focused: true, SortCol: -1, EmptyText: "No pods",
			})
		}

		nodes := sortedNodesByCPU(snap)
		cols := []bt.TableColumn{
			{Title: "NODE", Width: 20, FlexWeight: 2, Priority: 0},
			{Title: "STATUS", Width: 10, Priority: 0},
			{Title: "CPU %", Width: 13, Priority: 0},
			{Title: "USED / ALLOC", Width: 15, AlignRight: true, Priority: 0},
			{Title: "REQ %", Width: 7, AlignRight: true, Priority: 1},
			{Title: "PSI CPU", Width: 8, AlignRight: true, Priority: 1},
			{Title: "PODS", Width: 5, AlignRight: true, Priority: 2},
		}
		rows := make([]bt.TableRow, len(nodes))
		for i, n := range nodes {
			ratio := safeRatio(float64(n.UsageCPUMillis), float64(n.AllocatableCPUMillis))
			reqRatio := safeRatio(float64(n.RequestedCPUMillis), float64(n.AllocatableCPUMillis))
			if reqOnly {
				ratio = reqRatio
			}
			usedAlloc := fmt.Sprintf("%s/%sc", format.Cores(n.UsageCPUMillis), format.Cores(n.AllocatableCPUMillis))
			if reqOnly {
				usedAlloc = fmt.Sprintf("%s/%sc", format.Cores(n.RequestedCPUMillis), format.Cores(n.AllocatableCPUMillis))
			}
			rows[i] = bt.TableRow{
				Cells: []string{
					theme.StyleFG(theme.Text).Render(n.Name),
					styleNodeStatus(theme, n),
					bt.RenderMeter(theme, ratio, 6, true, nil) + fmt.Sprintf(" %3.0f%%", ratio*100),
					usedAlloc,
					fmt.Sprintf("%.0f%%", reqRatio*100),
					stylePSIPct(theme, n.PSI.CPUStallPct),
					fmt.Sprintf("%d", n.PodsCount),
				},
			}
		}
		return bt.RenderTable(theme, cols, rows, bt.TableOpts{
			Width: w, Height: h, Selected: bm.selectedIdx, Focused: true, SortCol: -1, EmptyText: "No nodes",
		})

	case BreakdownMemory:
		if bm.tabIdx == 0 {
			pods := sortedPodsByMem(snap)
			cols := []bt.TableColumn{
				{Title: "NAMESPACE", Width: 14, Priority: 1},
				{Title: "POD", Width: 24, FlexWeight: 2, Priority: 0},
				{Title: "NODE", Width: 16, FlexWeight: 1, Priority: 2},
				{Title: "MEMORY", Width: 9, AlignRight: true, Priority: 0},
				{Title: "REQ", Width: 9, AlignRight: true, Priority: 0},
				{Title: "USED/REQ", Width: 9, AlignRight: true, Priority: 1},
				{Title: "RST", Width: 5, AlignRight: true, Priority: 1},
				{Title: "STATUS", Width: 12, Priority: 0},
			}
			rows := make([]bt.TableRow, len(pods))
			for i, p := range pods {
				memStr := format.Bytes(p.UsageMemoryBytes)
				if reqOnly {
					memStr = theme.StyleFG(theme.Muted).Render("n/a")
				}
				reqStr := theme.StyleFG(theme.Muted).Render("—")
				ratioStr := theme.StyleFG(theme.Muted).Render("—")
				if p.RequestedMemoryBytes > 0 {
					reqStr = format.Bytes(p.RequestedMemoryBytes)
					if !reqOnly {
						pct := float64(p.UsageMemoryBytes) / float64(p.RequestedMemoryBytes) * 100
						st := theme.StyleFG(theme.OK)
						if pct >= 150 {
							st = theme.StyleFG(theme.Crit).Bold(true)
						} else if pct > 100 {
							st = theme.StyleFG(theme.Warn)
						}
						ratioStr = st.Render(fmt.Sprintf("%.0f%%", pct))
					}
				}
				rstStr := fmt.Sprintf("%d", p.Restarts)
				if p.Restarts >= 5 {
					rstStr = theme.StyleFG(theme.Crit).Bold(true).Render(rstStr)
				} else if p.Restarts > 0 {
					rstStr = theme.StyleFG(theme.Warn).Render(rstStr)
				}
				rows[i] = bt.TableRow{
					Cells: []string{
						theme.StyleFG(theme.Muted).Render(p.Namespace),
						theme.StyleFG(theme.Text).Render(p.Name),
						theme.StyleFG(theme.Muted).Render(emptyDash(p.Node)),
						theme.StyleFG(theme.Text).Bold(true).Render(memStr),
						reqStr,
						ratioStr,
						rstStr,
						stylePodStatus(theme, p.Status),
					},
				}
			}
			return bt.RenderTable(theme, cols, rows, bt.TableOpts{
				Width: w, Height: h, Selected: bm.selectedIdx, Focused: true, SortCol: -1, EmptyText: "No pods",
			})
		}

		nodes := sortedNodesByMem(snap)
		cols := []bt.TableColumn{
			{Title: "NODE", Width: 20, FlexWeight: 2, Priority: 0},
			{Title: "STATUS", Width: 10, Priority: 0},
			{Title: "MEM %", Width: 13, Priority: 0},
			{Title: "USED / ALLOC", Width: 15, AlignRight: true, Priority: 0},
			{Title: "REQ %", Width: 7, AlignRight: true, Priority: 1},
			{Title: "PSI MEM", Width: 8, AlignRight: true, Priority: 1},
			{Title: "PODS", Width: 5, AlignRight: true, Priority: 2},
		}
		rows := make([]bt.TableRow, len(nodes))
		for i, n := range nodes {
			ratio := safeRatio(float64(n.UsageMemoryBytes), float64(n.AllocatableMemoryBytes))
			reqRatio := safeRatio(float64(n.RequestedMemoryBytes), float64(n.AllocatableMemoryBytes))
			if reqOnly {
				ratio = reqRatio
			}
			usedAlloc := fmt.Sprintf("%s/%s", format.Bytes(n.UsageMemoryBytes), format.Bytes(n.AllocatableMemoryBytes))
			if reqOnly {
				usedAlloc = fmt.Sprintf("%s/%s", format.Bytes(n.RequestedMemoryBytes), format.Bytes(n.AllocatableMemoryBytes))
			}
			rows[i] = bt.TableRow{
				Cells: []string{
					theme.StyleFG(theme.Text).Render(n.Name),
					styleNodeStatus(theme, n),
					bt.RenderMeter(theme, ratio, 6, true, nil) + fmt.Sprintf(" %3.0f%%", ratio*100),
					usedAlloc,
					fmt.Sprintf("%.0f%%", reqRatio*100),
					stylePSIPct(theme, n.PSI.MemStallPct),
					fmt.Sprintf("%d", n.PodsCount),
				},
			}
		}
		return bt.RenderTable(theme, cols, rows, bt.TableOpts{
			Width: w, Height: h, Selected: bm.selectedIdx, Focused: true, SortCol: -1, EmptyText: "No nodes",
		})

	case BreakdownPressure:
		if bm.tabIdx == 0 {
			nodes := sortedNodesByPressure(snap)
			nodeThrot := nodeCFSStats(snap)
			isProm := strings.EqualFold(snap.Cluster.MetricsSource, "prometheus")
			// Left-aligned text columns grouped on left; right-aligned numeric metrics grouped on right.
			cols := []bt.TableColumn{
				{Title: "NODE", Width: 18, FlexWeight: 2, Priority: 0},
				{Title: "STATUS", Width: 10, Priority: 0},
				{Title: "CONDITIONS", Width: 14, FlexWeight: 1, Priority: 0},
				{Title: "CPU", Width: 6, AlignRight: true, Priority: 1},
				{Title: "MEM", Width: 6, AlignRight: true, Priority: 1},
				{Title: "CPU PSI", Width: 8, AlignRight: true, Priority: 0},
				{Title: "MEM PSI", Width: 8, AlignRight: true, Priority: 0},
				{Title: "I/O PSI", Width: 8, AlignRight: true, Priority: 1},
				{Title: "CFS MAX", Width: 8, AlignRight: true, Priority: 0},
				{Title: "THROT", Width: 6, AlignRight: true, Priority: 0},
			}
			rows := make([]bt.TableRow, len(nodes))
			for i, n := range nodes {
				cond := theme.StyleFG(theme.OK).Render("none")
				if len(n.Pressures) > 0 {
					cond = theme.StyleFG(theme.Crit).Bold(true).Render(strings.Join(n.Pressures, ", "))
				}
				cpuCell := theme.StyleFG(theme.Muted).Render("—")
				if !reqOnly && (n.HasUsageCPU || n.UsageCPUMillis > 0) {
					r := safeRatio(float64(n.UsageCPUMillis), float64(n.AllocatableCPUMillis))
					cpuCell = theme.StyleFG(theme.ThermalColor(r)).Render(fmt.Sprintf("%.0f%%", r*100))
				}
				memCell := theme.StyleFG(theme.Muted).Render("—")
				if !reqOnly && (n.HasUsageMemory || n.UsageMemoryBytes > 0) {
					r := safeRatio(float64(n.UsageMemoryBytes), float64(n.AllocatableMemoryBytes))
					memCell = theme.StyleFG(theme.ThermalColor(r)).Render(fmt.Sprintf("%.0f%%", r*100))
				}

				psiAvail := isProm || n.PSIKernelSupported || maxPSIPct(n.PSI) > 0
				cpuPSI := theme.StyleFG(theme.Muted).Render("n/a")
				memPSI := theme.StyleFG(theme.Muted).Render("n/a")
				ioPSI := theme.StyleFG(theme.Muted).Render("n/a")
				if psiAvail {
					cpuPSI = stylePSIPct(theme, n.PSI.CPUStallPct)
					memPSI = stylePSIPct(theme, n.PSI.MemStallPct)
					ioPSI = stylePSIPct(theme, n.PSI.IOStallPct)
				}

				st := nodeThrot[n.Name]
				throtCnt := theme.StyleFG(theme.Muted).Render(fmt.Sprintf("0/%d", n.PodsCount))
				if st.throttledCount > 0 {
					col := theme.Warn
					if st.maxThrottlePct >= 25 {
						col = theme.Crit
					}
					throtCnt = theme.StyleFG(col).Bold(true).Render(fmt.Sprintf("%d/%d", st.throttledCount, n.PodsCount))
				}

				rows[i] = bt.TableRow{
					Cells: []string{
						theme.StyleFG(theme.Text).Render(n.Name),
						styleNodeStatus(theme, n),
						cond,
						cpuCell,
						memCell,
						cpuPSI,
						memPSI,
						ioPSI,
						styleThrottlePct(theme, st.maxThrottlePct),
						throtCnt,
					},
				}
			}
			return bt.RenderTable(theme, cols, rows, bt.TableOpts{
				Width: w, Height: h, Selected: bm.selectedIdx, Focused: true, SortCol: -1, EmptyText: "No nodes",
			})
		}

		pods := sortedThrottledPods(snap)
		// Group left-aligned text columns on the left and right-aligned numeric metrics on the right.
		cols := []bt.TableColumn{
			{Title: "NAMESPACE", Width: 14, Priority: 1},
			{Title: "POD", Width: 24, FlexWeight: 2, Priority: 0},
			{Title: "NODE", Width: 16, FlexWeight: 1, Priority: 1},
			{Title: "STATUS", Width: 12, Priority: 1},
			{Title: "THROTTLE", Width: 9, AlignRight: true, Priority: 0},
			{Title: "CPU", Width: 8, AlignRight: true, Priority: 0},
			{Title: "REQ", Width: 8, AlignRight: true, Priority: 1},
			{Title: "PSI CPU", Width: 8, AlignRight: true, Priority: 1},
		}
		rows := make([]bt.TableRow, len(pods))
		for i, p := range pods {
			reqStr := theme.StyleFG(theme.Muted).Render("—")
			if p.RequestedCPUMillis > 0 {
				reqStr = fmt.Sprintf("%dm", p.RequestedCPUMillis)
			}
			rows[i] = bt.TableRow{
				Cells: []string{
					theme.StyleFG(theme.Muted).Render(p.Namespace),
					theme.StyleFG(theme.Text).Render(p.Name),
					theme.StyleFG(theme.Muted).Render(emptyDash(p.Node)),
					stylePodStatus(theme, p.Status),
					styleThrottlePct(theme, p.CPUThrottledPct),
					fmt.Sprintf("%dm", p.UsageCPUMillis),
					reqStr,
					stylePSIPct(theme, p.PSI.CPUStallPct),
				},
			}
		}
		return bt.RenderTable(theme, cols, rows, bt.TableOpts{
			Width: w, Height: h, Selected: bm.selectedIdx, Focused: true, SortCol: -1, EmptyText: "No throttled pods",
		})
	}
	return ""
}

func sortedPodsByCPU(snap *snapshot.Snapshot) []snapshot.PodData {
	if snap == nil {
		return nil
	}
	reqOnly := isMetricsDisabled(snap)
	pods := append([]snapshot.PodData(nil), snap.Pods...)
	sort.SliceStable(pods, func(i, j int) bool {
		if reqOnly {
			if pods[i].RequestedCPUMillis != pods[j].RequestedCPUMillis {
				return pods[i].RequestedCPUMillis > pods[j].RequestedCPUMillis
			}
		} else if pods[i].UsageCPUMillis != pods[j].UsageCPUMillis {
			return pods[i].UsageCPUMillis > pods[j].UsageCPUMillis
		}
		return pods[i].Name < pods[j].Name
	})
	return pods
}

func sortedPodsByMem(snap *snapshot.Snapshot) []snapshot.PodData {
	if snap == nil {
		return nil
	}
	reqOnly := isMetricsDisabled(snap)
	pods := append([]snapshot.PodData(nil), snap.Pods...)
	sort.SliceStable(pods, func(i, j int) bool {
		if reqOnly {
			if pods[i].RequestedMemoryBytes != pods[j].RequestedMemoryBytes {
				return pods[i].RequestedMemoryBytes > pods[j].RequestedMemoryBytes
			}
		} else if pods[i].UsageMemoryBytes != pods[j].UsageMemoryBytes {
			return pods[i].UsageMemoryBytes > pods[j].UsageMemoryBytes
		}
		return pods[i].Name < pods[j].Name
	})
	return pods
}

func sortedThrottledPods(snap *snapshot.Snapshot) []snapshot.PodData {
	if snap == nil {
		return nil
	}
	pods := append([]snapshot.PodData(nil), snap.Pods...)
	sort.SliceStable(pods, func(i, j int) bool {
		if pods[i].CPUThrottledPct != pods[j].CPUThrottledPct {
			return pods[i].CPUThrottledPct > pods[j].CPUThrottledPct
		}
		if pods[i].UsageCPUMillis != pods[j].UsageCPUMillis {
			return pods[i].UsageCPUMillis > pods[j].UsageCPUMillis
		}
		return pods[i].Name < pods[j].Name
	})
	return pods
}

func sortedNodesByCPU(snap *snapshot.Snapshot) []snapshot.NodeData {
	if snap == nil {
		return nil
	}
	reqOnly := isMetricsDisabled(snap)
	nodes := append([]snapshot.NodeData(nil), snap.Nodes...)
	sort.SliceStable(nodes, func(i, j int) bool {
		var ri, rj float64
		if reqOnly {
			ri = safeRatio(float64(nodes[i].RequestedCPUMillis), float64(nodes[i].AllocatableCPUMillis))
			rj = safeRatio(float64(nodes[j].RequestedCPUMillis), float64(nodes[j].AllocatableCPUMillis))
		} else {
			ri = safeRatio(float64(nodes[i].UsageCPUMillis), float64(nodes[i].AllocatableCPUMillis))
			rj = safeRatio(float64(nodes[j].UsageCPUMillis), float64(nodes[j].AllocatableCPUMillis))
		}
		if ri != rj {
			return ri > rj
		}
		return nodes[i].Name < nodes[j].Name
	})
	return nodes
}

func sortedNodesByMem(snap *snapshot.Snapshot) []snapshot.NodeData {
	if snap == nil {
		return nil
	}
	reqOnly := isMetricsDisabled(snap)
	nodes := append([]snapshot.NodeData(nil), snap.Nodes...)
	sort.SliceStable(nodes, func(i, j int) bool {
		var ri, rj float64
		if reqOnly {
			ri = safeRatio(float64(nodes[i].RequestedMemoryBytes), float64(nodes[i].AllocatableMemoryBytes))
			rj = safeRatio(float64(nodes[j].RequestedMemoryBytes), float64(nodes[j].AllocatableMemoryBytes))
		} else {
			ri = safeRatio(float64(nodes[i].UsageMemoryBytes), float64(nodes[i].AllocatableMemoryBytes))
			rj = safeRatio(float64(nodes[j].UsageMemoryBytes), float64(nodes[j].AllocatableMemoryBytes))
		}
		if ri != rj {
			return ri > rj
		}
		return nodes[i].Name < nodes[j].Name
	})
	return nodes
}

type nodeCFSStat struct {
	maxThrottlePct float64
	throttledCount int
}

func nodeCFSStats(snap *snapshot.Snapshot) map[string]nodeCFSStat {
	out := make(map[string]nodeCFSStat)
	if snap == nil {
		return out
	}
	for _, p := range snap.Pods {
		if p.Node == "" {
			continue
		}
		st := out[p.Node]
		if p.CPUThrottledPct > st.maxThrottlePct {
			st.maxThrottlePct = p.CPUThrottledPct
		}
		if p.CPUThrottledPct >= 10 {
			st.throttledCount++
		}
		out[p.Node] = st
	}
	return out
}

func renderPressureInsightBox(theme bt.Theme, w int, snap *snapshot.Snapshot, pressNodes, throtPods int, cfsPct float64, psiNA bool) string {
	s := snap.Summary
	accent := theme.OK
	glyph := "●"
	text := "All clear — no active kernel pressure or throttling"

	switch {
	case pressNodes > 0:
		accent = theme.Crit
		glyph = "✕"
		text = fmt.Sprintf("%d node(s) under pressure — inspect highlighted nodes", pressNodes)
	case cfsPct >= 25 && s.AvgNodeCPUStallPct < 5:
		accent = theme.Warn
		glyph = "▲"
		text = fmt.Sprintf("High CFS throttling (%.1f%%, %d pods) — pod CPU limits likely too tight", cfsPct, throtPods)
	case s.AvgNodeCPUStallPct >= 5 && cfsPct >= 10:
		accent = theme.Crit
		glyph = "✕"
		text = "Node CPU saturation & throttling — cluster CPU constrained"
	case s.AvgNodeMemStallPct >= 3 || s.OOMKillCount > 0:
		accent = theme.Warn
		glyph = "▲"
		text = "Memory pressure or OOMKills — check high-memory pods"
	case s.AvgNodeIOStallPct >= 5:
		accent = theme.Warn
		glyph = "▲"
		text = "Elevated disk I/O stall — check storage-heavy pods"
	case throtPods > 0:
		accent = theme.Warn
		glyph = "▲"
		text = fmt.Sprintf("%d throttled pod(s) (≥10%%) — press Tab to inspect", throtPods)
	case psiNA:
		accent = theme.Muted
		glyph = "○"
		text = "PSI requires Prometheus — showing node conditions & CFS"
	}

	boxTheme := theme
	if !theme.Monochrome {
		boxTheme.BorderFocus = accent
		boxTheme.TitleFocus = accent
	}
	boxW := max(20, w-2)
	body := " " + theme.StyleFG(accent).Bold(true).Render(glyph) + " " + theme.StyleFG(theme.Text).Bold(accent == theme.Crit).Render(text)
	panel := bt.RenderPanel(boxTheme, bt.PanelOpts{
		Title:   "Insight",
		Width:   boxW,
		Height:  3,
		Focused: true,
	}, body)

	// Indent 1 cell left/right inside the modal for clean visual framing.
	lines := strings.Split(panel, "\n")
	for i, l := range lines {
		lines[i] = " " + l
	}
	return strings.Join(lines, "\n")
}

func sortedNodesByPressure(snap *snapshot.Snapshot) []snapshot.NodeData {
	if snap == nil {
		return nil
	}
	throt := nodeCFSStats(snap)
	nodes := append([]snapshot.NodeData(nil), snap.Nodes...)
	sort.SliceStable(nodes, func(i, j int) bool {
		pi := len(nodes[i].Pressures)
		pj := len(nodes[j].Pressures)
		if pi != pj {
			return pi > pj
		}
		si := maxPSIPct(nodes[i].PSI)
		sj := maxPSIPct(nodes[j].PSI)
		if si != sj {
			return si > sj
		}
		ti := throt[nodes[i].Name].maxThrottlePct
		tj := throt[nodes[j].Name].maxThrottlePct
		if ti != tj {
			return ti > tj
		}
		return nodes[i].Name < nodes[j].Name
	})
	return nodes
}

func styleThrottlePct(theme bt.Theme, pct float64) string {
	txt := fmt.Sprintf("%.1f%%", pct)
	if pct >= 25 {
		return theme.StyleFG(theme.Crit).Bold(true).Render(txt)
	}
	if pct >= 10 {
		return theme.StyleFG(theme.Warn).Render(txt)
	}
	if pct < 0.1 {
		return theme.StyleFG(theme.Muted).Render("0.0%")
	}
	return theme.StyleFG(theme.OK).Render(txt)
}

func stylePSIPct(theme bt.Theme, pct float64) string {
	txt := fmt.Sprintf("%.1f%%", pct)
	if pct >= 15 {
		return theme.StyleFG(theme.Crit).Bold(true).Render(txt)
	}
	if pct >= 5 {
		return theme.StyleFG(theme.Warn).Render(txt)
	}
	if pct < 0.1 {
		return theme.StyleFG(theme.Muted).Render("0.0%")
	}
	return theme.StyleFG(theme.OK).Render(txt)
}

func stylePodStatus(theme bt.Theme, status string) string {
	if isUnhealthyPodStatus(status) {
		return theme.StyleFG(theme.Crit).Bold(true).Render("✕ " + status)
	}
	if status != "Running" && status != "Succeeded" && status != "Completed" {
		return theme.StyleFG(theme.Warn).Render("▲ " + status)
	}
	return theme.StyleFG(theme.OK).Render("● " + status)
}

func styleNodeStatus(theme bt.Theme, n snapshot.NodeData) string {
	if !strings.EqualFold(n.Status, "Ready") {
		return theme.StyleFG(theme.Crit).Bold(true).Render("✕ " + n.Status)
	}
	if n.Unschedulable {
		return theme.StyleFG(theme.Warn).Render("○ Cordon")
	}
	return theme.StyleFG(theme.OK).Render("● " + n.Status)
}
