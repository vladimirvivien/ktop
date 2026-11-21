package btui

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	"github.com/vladimirvivien/ktop/ui/bt"
)

// Messages pushed into the Bubble Tea v2 event loop.
type (
	SnapshotMsg struct {
		Snapshot *snapshot.Snapshot
	}
	StatusMsg struct {
		Text string
		Err  error
	}
	animTickMsg time.Time
)

type pageID int

const (
	pageOverview pageID = iota
	pageNodes
	pageActiveCount // POC implements Overview (0) and Nodes (1)
)

type focusPanel int

const (
	panelHotspots focusPanel = iota
	panelHealth
	panelFleet
	panelCPU
	panelMem
	panelNet
	panelDisk
	panelPSI
	panelCount
)

type hotspotKind int

const (
	hotspotPod hotspotKind = iota
	hotspotNode
)

type hotspotItem struct {
	kind     hotspotKind
	severity int // 3=crit, 2=warn, 1=hot, 0=normal
	glyph    string
	name     string
	detail   string
	pod      *snapshot.PodData
	node     *snapshot.NodeData
}

var (
	windowDurations = []time.Duration{5 * time.Minute, 15 * time.Minute, 1 * time.Hour}
	windowLabels    = []string{"5m", "15m", "1h"}
	overviewTabs    = []bt.TabItem{
		{Key: "1", Label: "Overview"},
		{Key: "2", Label: "Nodes"},
		{Key: "3", Label: "Pods"},
		{Key: "4", Label: "Workloads"},
	}
)

// OverviewModel implements Bubble Tea v2's tea.Model for the v0.8 POC
// (Overview Telemetry Wall + dedicated Nodes page + unified floating Inspector Modal).
type OverviewModel struct {
	width  int
	height int

	activePage pageID

	themePreset bt.ThemeName
	isDark      bool
	theme       bt.Theme
	animations  bool
	demoMode    bool
	namespace   string

	statusText string
	lastErr    error

	snap    *snapshot.Snapshot
	history *HistoryStore

	// Overview state
	windowIdx   int
	nodeOverlay bool
	focus       focusPanel
	hotspots    []hotspotItem
	hotspotIdx  int

	// Nodes page state
	nodeIdx       int
	nodeSort      nodeSortKey
	nodeFilter    string
	nodeFiltering bool

	// Shared floating Inspector Modal state (Node / Pod + inline swap)
	inspector inspectorState

	// Mouse interaction state
	mouseEnabled    bool
	lastClickTarget string
	lastClickAt     time.Time

	// Harmonica spring-smoothed gauges (idle-zero CPU when settled).
	gHealth     bt.SmoothGauge
	gNodes      bt.SmoothGauge
	gPods       bt.SmoothGauge
	gDeploys    bt.SmoothGauge
	gClusterCPU bt.SmoothGauge
	gClusterMem bt.SmoothGauge
	gCPUStall   bt.SmoothGauge
	gMemStall   bt.SmoothGauge
	gIOStall    bt.SmoothGauge
	gCFSThrot   bt.SmoothGauge
	animating   bool
}

// NewOverviewModel builds an initialized OverviewModel.
func NewOverviewModel(themePreset bt.ThemeName, namespace string, demoMode bool, history *HistoryStore, initialSnap *snapshot.Snapshot) *OverviewModel {
	if history == nil {
		history = NewHistoryStore()
	}
	if namespace == "" {
		namespace = "all"
	}
	m := &OverviewModel{
		width:        120,
		height:       36,
		activePage:   pageOverview,
		themePreset:  themePreset,
		isDark:       true,
		animations:   true,
		demoMode:     demoMode,
		namespace:    namespace,
		statusText:   "Connecting to cluster...",
		history:      history,
		focus:        panelHotspots,
		mouseEnabled: true,
		gHealth:      bt.NewSmoothGauge(),
		gNodes:       bt.NewSmoothGauge(),
		gPods:        bt.NewSmoothGauge(),
		gDeploys:     bt.NewSmoothGauge(),
		gClusterCPU:  bt.NewSmoothGauge(),
		gClusterMem:  bt.NewSmoothGauge(),
		gCPUStall:    bt.NewSmoothGauge(),
		gMemStall:    bt.NewSmoothGauge(),
		gIOStall:     bt.NewSmoothGauge(),
		gCFSThrot:    bt.NewSmoothGauge(),
	}
	m.theme = bt.ResolveTheme(m.themePreset, m.isDark)
	if initialSnap != nil {
		m.applySnapshot(initialSnap, false)
	}
	return m
}

// Init requests terminal background polarity for automatic dark/light theme resolution.
func (m *OverviewModel) Init() tea.Cmd {
	return tea.RequestBackgroundColor
}

// Update processes keyboard input, resize events, snapshots, and spring animation frames.
func (m *OverviewModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tea.BackgroundColorMsg:
		m.isDark = msg.IsDark()
		m.theme = bt.ResolveTheme(m.themePreset, m.isDark)
		return m, nil

	case StatusMsg:
		m.statusText = msg.Text
		m.lastErr = msg.Err
		return m, nil

	case SnapshotMsg:
		if msg.Snapshot != nil {
			m.statusText = ""
			m.lastErr = nil
			shouldAnimate := m.animations && !m.theme.Monochrome
			m.applySnapshot(msg.Snapshot, shouldAnimate)
			if shouldAnimate && m.anyGaugeActive() && !m.animating {
				m.animating = true
				return m, scheduleAnimTick()
			}
		}
		return m, nil

	case animTickMsg:
		if !m.animations || m.theme.Monochrome {
			m.snapAllGauges()
			m.animating = false
			return m, nil
		}
		if m.stepAllGauges() {
			return m, scheduleAnimTick()
		}
		m.animating = false
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKey(msg)

	case tea.MouseClickMsg:
		if m.mouseEnabled {
			return m.handleMouseClick(msg)
		}
		return m, nil

	case tea.MouseWheelMsg:
		if m.mouseEnabled {
			return m.handleMouseWheel(msg)
		}
		return m, nil
	}

	return m, nil
}

func (m *OverviewModel) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := msg.String()

	if m.inspector.open {
		return m.handleModalKey(k)
	}

	if m.activePage == pageNodes && m.nodeFiltering {
		return m.handleNodeFilterKey(msg)
	}

	// Global navigation & view controls
	switch k {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "1":
		m.activePage = pageOverview
		return m, nil
	case "2":
		m.activePage = pageNodes
		return m, nil
	case "[":
		m.activePage = (m.activePage - 1 + pageActiveCount) % pageActiveCount
		return m, nil
	case "]":
		m.activePage = (m.activePage + 1) % pageActiveCount
		return m, nil
	case "m":
		m.cycleTheme()
		return m, nil
	case "a":
		m.animations = !m.animations
		if !m.animations {
			m.snapAllGauges()
			m.animating = false
		}
		return m, nil
	}

	if m.activePage == pageNodes {
		return m.handleNodesKey(k)
	}
	return m.handleOverviewKey(k)
}

func (m *OverviewModel) handleOverviewKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "tab":
		m.focus = (m.focus + 1) % panelCount
		if !m.showNetDisk() && (m.focus == panelNet || m.focus == panelDisk) {
			m.focus = panelPSI
		}
	case "shift+tab":
		m.focus = (m.focus - 1 + panelCount) % panelCount
		if !m.showNetDisk() && (m.focus == panelNet || m.focus == panelDisk) {
			m.focus = panelMem
		}
	case "t":
		m.windowIdx = (m.windowIdx + 1) % len(windowDurations)
	case "g":
		m.nodeOverlay = !m.nodeOverlay
	case "up", "k":
		if len(m.hotspots) > 0 {
			m.focus = panelHotspots
			m.hotspotIdx = max(0, m.hotspotIdx-1)
		}
	case "down", "j":
		if len(m.hotspots) > 0 {
			m.focus = panelHotspots
			m.hotspotIdx = min(len(m.hotspots)-1, m.hotspotIdx+1)
		}
	case "enter":
		if len(m.hotspots) > 0 && m.hotspotIdx >= 0 && m.hotspotIdx < len(m.hotspots) {
			item := m.hotspots[m.hotspotIdx]
			if item.kind == hotspotNode && item.node != nil {
				m.inspector = inspectorState{
					open:     true,
					kind:     hotspotNode,
					nodeName: item.node.Name,
				}
			} else if item.kind == hotspotPod && item.pod != nil {
				m.inspector = inspectorState{
					open:    true,
					kind:    hotspotPod,
					podNS:   item.pod.Namespace,
					podName: item.pod.Name,
				}
			}
		}
	}
	return m, nil
}

func (m *OverviewModel) handleNodesKey(k string) (tea.Model, tea.Cmd) {
	nodes := m.filteredSortedNodes()
	switch k {
	case "up", "k":
		if len(nodes) > 0 {
			m.nodeIdx = max(0, m.nodeIdx-1)
		}
	case "down", "j":
		if len(nodes) > 0 {
			m.nodeIdx = min(len(nodes)-1, m.nodeIdx+1)
		}
	case "s":
		m.nodeSort = (m.nodeSort + 1) % sortNodeCount
	case "/":
		m.nodeFiltering = true
	case "esc":
		if m.nodeFilter != "" {
			m.nodeFilter = ""
			m.nodeIdx = 0
		}
	case "enter":
		if len(nodes) > 0 && m.nodeIdx >= 0 && m.nodeIdx < len(nodes) {
			m.inspector = inspectorState{
				open:     true,
				kind:     hotspotNode,
				nodeName: nodes[m.nodeIdx].Name,
			}
		}
	}
	return m, nil
}

func (m *OverviewModel) handleNodeFilterKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "enter":
		m.nodeFiltering = false
	case "esc":
		m.nodeFiltering = false
		m.nodeFilter = ""
		m.nodeIdx = 0
	case "backspace":
		if len(m.nodeFilter) > 0 {
			runes := []rune(m.nodeFilter)
			m.nodeFilter = string(runes[:len(runes)-1])
			m.nodeIdx = 0
		}
	default:
		if msg.Text != "" {
			m.nodeFilter += msg.Text
			m.nodeIdx = 0
		}
	}
	return m, nil
}

func (m *OverviewModel) handleModalKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "ctrl+c":
		return m, tea.Quit
	case "esc":
		// Inline back-step: if drilled into a Pod from a Node's [Pods] tab, swap back to the Node.
		if m.inspector.kind == hotspotPod && m.inspector.parentNode != "" {
			parent := m.inspector.parentNode
			m.inspector = inspectorState{
				open:      true,
				kind:      hotspotNode,
				nodeName:  parent,
				activeTab: modalTabSecond,
			}
			return m, nil
		}
		m.inspector = inspectorState{}
		return m, nil
	case "q":
		m.inspector = inspectorState{}
		return m, nil
	case "m":
		m.cycleTheme()
		return m, nil
	case "1":
		m.inspector.activeTab = modalTabInfo
		m.inspector.scrollLines = 0
	case "2":
		m.inspector.activeTab = modalTabSecond
		m.inspector.scrollLines = 0
	case "3":
		m.inspector.activeTab = modalTabEvents
		m.inspector.scrollLines = 0
	case "4":
		m.inspector.activeTab = modalTabYAML
		m.inspector.scrollLines = 0
	case "tab", "right", "l":
		m.inspector.activeTab = (m.inspector.activeTab + 1) % modalTabCount
		m.inspector.scrollLines = 0
	case "shift+tab", "left", "h":
		m.inspector.activeTab = (m.inspector.activeTab - 1 + modalTabCount) % modalTabCount
		m.inspector.scrollLines = 0
	case "up", "k":
		if m.inspector.kind == hotspotNode && m.inspector.activeTab == modalTabSecond {
			m.inspector.podRowIdx = max(0, m.inspector.podRowIdx-1)
		} else {
			m.inspector.scrollLines = max(0, m.inspector.scrollLines-1)
		}
	case "down", "j":
		if m.inspector.kind == hotspotNode && m.inspector.activeTab == modalTabSecond {
			pods := m.snap.PodsOnNode(m.inspector.nodeName)
			if len(pods) > 0 {
				m.inspector.podRowIdx = min(len(pods)-1, m.inspector.podRowIdx+1)
			}
		} else {
			m.inspector.scrollLines++
		}
	case "enter":
		if m.inspector.kind == hotspotNode && m.inspector.activeTab == modalTabSecond && m.snap != nil {
			pods := m.snap.PodsOnNode(m.inspector.nodeName)
			sort.Slice(pods, func(i, j int) bool {
				if pods[i].UsageCPUMillis != pods[j].UsageCPUMillis {
					return pods[i].UsageCPUMillis > pods[j].UsageCPUMillis
				}
				return pods[i].Name < pods[j].Name
			})
			if len(pods) > 0 && m.inspector.podRowIdx >= 0 && m.inspector.podRowIdx < len(pods) {
				p := pods[m.inspector.podRowIdx]
				m.inspector = inspectorState{
					open:       true,
					kind:       hotspotPod,
					podNS:      p.Namespace,
					podName:    p.Name,
					parentNode: m.inspector.nodeName,
					activeTab:  modalTabInfo,
				}
			}
		}
	}
	return m, nil
}

func (m *OverviewModel) cycleTheme() {
	m.themePreset = bt.NextTheme(m.theme.Name)
	m.theme = bt.ResolveTheme(m.themePreset, m.isDark)
	if m.theme.Monochrome {
		m.snapAllGauges()
		m.animating = false
	}
}

func (m *OverviewModel) applySnapshot(snap *snapshot.Snapshot, animate bool) {
	m.snap = snap
	m.history.PushSnapshot(snap)
	m.hotspots = buildHotspots(snap)
	if m.hotspotIdx >= len(m.hotspots) {
		m.hotspotIdx = max(0, len(m.hotspots)-1)
	}

	s := snap.Summary
	m.gHealth.SetTarget(float64(s.HealthScore)/100.0, animate)
	m.gNodes.SetTarget(safeRatio(float64(s.NodesReady), float64(s.NodesCount)), animate)
	m.gPods.SetTarget(safeRatio(float64(s.PodsRunning), float64(max(s.PodsAvailable, len(snap.Pods)))), animate)
	m.gDeploys.SetTarget(safeRatio(float64(s.DeploymentsReady), float64(s.DeploymentsTotal)), animate)
	m.gClusterCPU.SetTarget(safeRatio(float64(s.UsageCPUMillis), float64(s.AllocatableCPUMillis)), animate)
	m.gClusterMem.SetTarget(safeRatio(float64(s.UsageMemoryBytes), float64(s.AllocatableMemoryBytes)), animate)
	m.gCPUStall.SetTarget(clampFloat(s.AvgNodeCPUStallPct/100.0, 0, 1), animate)
	m.gMemStall.SetTarget(clampFloat(s.AvgNodeMemStallPct/100.0, 0, 1), animate)
	m.gIOStall.SetTarget(clampFloat(s.AvgNodeIOStallPct/100.0, 0, 1), animate)
	m.gCFSThrot.SetTarget(clampFloat(clusterCFSThrottlePct(snap)/100.0, 0, 1), animate)
}

func (m *OverviewModel) anyGaugeActive() bool {
	return m.gHealth.Active() || m.gNodes.Active() || m.gPods.Active() || m.gDeploys.Active() ||
		m.gClusterCPU.Active() || m.gClusterMem.Active() ||
		m.gCPUStall.Active() || m.gMemStall.Active() || m.gIOStall.Active() || m.gCFSThrot.Active()
}

func (m *OverviewModel) stepAllGauges() bool {
	active := false
	active = m.gHealth.Step() || active
	active = m.gNodes.Step() || active
	active = m.gPods.Step() || active
	active = m.gDeploys.Step() || active
	active = m.gClusterCPU.Step() || active
	active = m.gClusterMem.Step() || active
	active = m.gCPUStall.Step() || active
	active = m.gMemStall.Step() || active
	active = m.gIOStall.Step() || active
	active = m.gCFSThrot.Step() || active
	return active
}

func (m *OverviewModel) snapAllGauges() {
	m.gHealth.Snap()
	m.gNodes.Snap()
	m.gPods.Snap()
	m.gDeploys.Snap()
	m.gClusterCPU.Snap()
	m.gClusterMem.Snap()
	m.gCPUStall.Snap()
	m.gMemStall.Snap()
	m.gIOStall.Snap()
	m.gCFSThrot.Snap()
}

func scheduleAnimTick() tea.Cmd {
	return tea.Tick(time.Second/30, func(t time.Time) tea.Msg {
		return animTickMsg(t)
	})
}

func (m *OverviewModel) showNetDisk() bool {
	if m.snap == nil {
		return true
	}
	return m.snap.Cluster.MetricsSource == "prometheus"
}

// View renders the full-screen Bubble Tea v2 view in alt-screen mode.
func (m *OverviewModel) View() tea.View {
	w := max(m.width, 40)
	h := max(m.height, 16)

	content := m.renderBase(w, h)
	if m.inspector.open && m.snap != nil {
		modal := m.renderInspectorModal(w, h)
		content = bt.CompositeModal(m.theme, content, modal, w, h)
	}

	v := tea.NewView(content)
	v.AltScreen = true
	if m.mouseEnabled {
		v.MouseMode = tea.MouseModeCellMotion
	}
	v.WindowTitle = "ktop — v0.8 Bubble Tea POC"
	return v
}

func (m *OverviewModel) renderBase(w, h int) string {
	tabsBar := bt.RenderTabs(m.theme, w, overviewTabs, int(m.activePage), m.renderTopMeta())
	keyBar := bt.RenderKeyBar(m.theme, w, m.keyHints(), m.renderRightNote())

	// 3 rows for joined Lip Gloss tabs + 1 row for bottom keybar.
	availH := max(8, h-4)

	if m.snap == nil {
		loading := m.renderLoadingState(w, availH)
		return tabsBar + "\n" + loading + "\n" + keyBar
	}

	var body string
	switch m.activePage {
	case pageNodes:
		body = m.renderNodesPage(w, availH)
	default:
		series := m.history.Extract(windowDurations[m.windowIdx])
		if w < 92 {
			body = m.renderSingleColumn(w, availH, series)
		} else {
			body = m.renderDualColumn(w, availH, series)
		}
	}

	return tabsBar + "\n" + body + "\n" + keyBar
}

func (m *OverviewModel) renderDualColumn(w, availH int, series SeriesSet) string {
	leftW := w / 2
	rightW := w - leftW

	showND := m.showNetDisk() && availH >= 20

	var r1H, r2H, r3H, r4H int
	if showND {
		r1H = clampInt(int(math.Round(float64(availH)*0.18)), 5, 7)
		r4H = clampInt(int(math.Round(float64(availH)*0.22)), 6, 9)
		rem := max(6, availH-r1H-r4H)
		r2H = max(5, int(math.Round(float64(rem)*0.60)))
		r3H = max(4, rem-r2H)
		diff := availH - (r1H + r2H + r3H + r4H)
		r2H = max(4, r2H+diff)
	} else {
		r1H = clampInt(int(math.Round(float64(availH)*0.20)), 5, 7)
		r4H = clampInt(int(math.Round(float64(availH)*0.30)), 6, 12)
		r2H = max(5, availH-r1H-r4H)
	}

	row1 := lipgloss.JoinHorizontal(lipgloss.Top,
		m.renderHealthPanel(leftW, r1H),
		m.renderFleetPanel(rightW, r1H),
	)
	row2 := lipgloss.JoinHorizontal(lipgloss.Top,
		m.renderCPUPanel(leftW, r2H, series),
		m.renderMemPanel(rightW, r2H, series),
	)

	rows := []string{row1, row2}
	if showND {
		row3 := lipgloss.JoinHorizontal(lipgloss.Top,
			m.renderNetPanel(leftW, r3H, series),
			m.renderDiskPanel(rightW, r3H, series),
		)
		rows = append(rows, row3)
	}

	row4 := lipgloss.JoinHorizontal(lipgloss.Top,
		m.renderPSIPanel(leftW, r4H),
		m.renderHotspotsPanel(rightW, r4H),
	)
	rows = append(rows, row4)

	return strings.Join(rows, "\n")
}

func (m *OverviewModel) renderSingleColumn(w, availH int, series SeriesSet) string {
	h1 := clampInt(availH/5, 5, 6)
	h2 := clampInt(availH/4, 5, 9)
	h3 := clampInt(availH/4, 5, 9)
	h4 := max(5, availH-h1-h2-h3)
	return strings.Join([]string{
		m.renderHealthPanel(w, h1),
		m.renderCPUPanel(w, h2, series),
		m.renderMemPanel(w, h3, series),
		m.renderHotspotsPanel(w, h4),
	}, "\n")
}

func (m *OverviewModel) renderHealthPanel(w, h int) string {
	s := m.snap.Summary
	score := int(math.Round(m.gHealth.Value() * 100))
	healthCol := m.theme.HealthColor(s.HealthScore)

	label := "HEALTHY"
	glyph := "●"
	switch {
	case s.HealthScore < 50:
		label = "CRITICAL"
		glyph = "✕"
	case s.HealthScore < 80:
		label = "DEGRADED"
		glyph = "▲"
	}

	scoreLine := fmt.Sprintf(" %s %s  %s",
		m.theme.StyleFG(healthCol).Bold(true).Render(glyph),
		m.theme.StyleFG(healthCol).Bold(true).Render(fmt.Sprintf("%d / 100", score)),
		m.theme.StyleFG(healthCol).Bold(true).Render(label),
	)
	barW := max(8, w-4)
	barLine := " " + bt.RenderMeter(m.theme, m.gHealth.Value(), barW, false, healthCol)

	uptimeStr := formatUptime(s.Uptime)
	srcLabel := strings.ToUpper(m.snap.Cluster.MetricsSource)
	if srcLabel == "" {
		srcLabel = "NONE"
	}
	metaLine := " " + m.theme.StyleFG(m.theme.Muted).Render(fmt.Sprintf("Uptime %s · Metrics: %s · NS: %d", uptimeStr, srcLabel, s.Namespaces))

	signals := m.buildSignalPills()
	sigLine := " " + signals

	lines := []string{scoreLine, barLine, metaLine}
	if h >= 6 {
		lines = append(lines, sigLine)
	}

	return bt.RenderPanel(m.theme, bt.PanelOpts{
		Title:      "Cluster Health",
		RightTitle: fmt.Sprintf("%d containers", s.ContainerCount),
		Width:      w,
		Height:     h,
		Focused:    m.focus == panelHealth,
	}, strings.Join(lines, "\n"))
}

func (m *OverviewModel) buildSignalPills() string {
	s := m.snap.Summary
	var parts []string
	if s.CrashLoopPods > 0 {
		parts = append(parts, m.theme.StyleFG(m.theme.Crit).Bold(true).Render(fmt.Sprintf("✕ %d CrashLoop", s.CrashLoopPods)))
	}
	if s.OOMKillCount > 0 {
		parts = append(parts, m.theme.StyleFG(m.theme.Crit).Bold(true).Render(fmt.Sprintf("✕ %d OOM", s.OOMKillCount)))
	}
	if s.FailedPods > 0 {
		parts = append(parts, m.theme.StyleFG(m.theme.Warn).Render(fmt.Sprintf("▲ %d Failed", s.FailedPods)))
	}
	if s.NodePressureCount > 0 {
		parts = append(parts, m.theme.StyleFG(m.theme.Warn).Render(fmt.Sprintf("▲ %d NodePress", s.NodePressureCount)))
	}
	if s.AvgNodeCPUStallPct >= 5.0 {
		parts = append(parts, m.theme.StyleFG(m.theme.Warn).Render(fmt.Sprintf("▲ CPU Stall %.1f%%", s.AvgNodeCPUStallPct)))
	}
	if len(parts) == 0 {
		return m.theme.StyleFG(m.theme.OK).Render("● All cluster signals nominal")
	}
	return m.theme.StyleFG(m.theme.Muted).Render("Signals: ") + strings.Join(parts, m.theme.StyleFG(m.theme.Subtle).Render(" · "))
}

func (m *OverviewModel) renderFleetPanel(w, h int) string {
	s := m.snap.Summary
	innerW := max(16, w-4)
	barW := clampInt(innerW-27, 8, 40)

	totalPods := max(s.PodsAvailable, len(m.snap.Pods))
	nodesRow := m.renderFleetRow("Nodes", fmt.Sprintf("%d/%d Ready", s.NodesReady, s.NodesCount), m.gNodes.Value(), barW, m.theme.OK)
	podsRow := m.renderFleetRow("Pods", fmt.Sprintf("%d/%d Run", s.PodsRunning, totalPods), m.gPods.Value(), barW, m.theme.Accent)
	deploysRow := m.renderFleetRow("Deploys", fmt.Sprintf("%d/%d Ready", s.DeploymentsReady, s.DeploymentsTotal), m.gDeploys.Value(), barW, m.theme.OK)

	extraLine := " " + m.theme.StyleFG(m.theme.Muted).Render(fmt.Sprintf(
		"DS %d/%d · STS %d · Jobs %d · Restarts %d",
		s.DaemonSetsReady, s.DaemonSetsDesired, s.StatefulSetsReady, s.JobsCount, s.ContainerRestarts,
	))

	lines := []string{nodesRow, podsRow, deploysRow}
	if h >= 6 {
		lines = append(lines, extraLine)
	}

	return bt.RenderPanel(m.theme, bt.PanelOpts{
		Title:      "Fleet Status",
		RightTitle: fmt.Sprintf("%d pods", totalPods),
		Width:      w,
		Height:     h,
		Focused:    m.focus == panelFleet,
	}, strings.Join(lines, "\n"))
}

func (m *OverviewModel) renderFleetRow(label, counts string, ratio float64, barW int, col interface {
	RGBA() (uint32, uint32, uint32, uint32)
}) string {
	lbl := m.theme.StyleFG(m.theme.Text).Bold(true).Render(fmt.Sprintf("%-8s", label))
	cnt := m.theme.StyleFG(m.theme.Muted).Render(fmt.Sprintf("%-11s", counts))
	bar := bt.RenderMeter(m.theme, ratio, barW, false, col)
	pct := m.theme.StyleFG(m.theme.Text).Render(fmt.Sprintf("%4.0f%%", ratio*100))
	return fmt.Sprintf(" %s %s %s %s", lbl, cnt, bar, pct)
}

func (m *OverviewModel) renderCPUPanel(w, h int, series SeriesSet) string {
	s := m.snap.Summary
	pct := ratioPct(float64(s.UsageCPUMillis), float64(s.AllocatableCPUMillis))
	reqPct := ratioPct(float64(s.RequestedCPUMillis), float64(s.AllocatableCPUMillis))
	throt := clusterCFSThrottlePct(m.snap)

	title := fmt.Sprintf("CPU %.1f%%", pct)
	right := fmt.Sprintf("%s / %s", formatCores(s.UsageCPUMillis), formatCores(s.AllocatableCPUMillis))
	footerL := fmt.Sprintf("req %s (%.0f%%) · peak %.0f%% · throt %.1f%%",
		formatCores(s.RequestedCPUMillis), reqPct, series.PeakCPU, throt)
	footerR := ""
	if m.nodeOverlay {
		footerR = "overlay: nodes"
	}

	var overlays []bt.OverlaySeries
	if m.nodeOverlay {
		for i, name := range series.TopNodes {
			overlays = append(overlays, bt.OverlaySeries{
				Label:  shortNodeName(name),
				Values: series.NodeCPU[name],
				Color:  m.theme.NodePalette[i%len(m.theme.NodePalette)],
			})
		}
	}

	chart := bt.RenderAreaChart(m.theme, series.CPU, bt.AreaChartOpts{
		Width:       w - 2,
		Height:      h - 2,
		MaxValue:    100,
		YTopLabel:   "100%",
		YMidLabel:   "50%",
		YBotLabel:   "0%",
		XStartLabel: windowLabels[m.windowIdx],
		XEndLabel:   "now",
		Overlays:    overlays,
	})

	return bt.RenderPanel(m.theme, bt.PanelOpts{
		Title:       title,
		RightTitle:  right,
		FooterLeft:  footerL,
		FooterRight: footerR,
		Width:       w,
		Height:      h,
		Focused:     m.focus == panelCPU,
	}, chart)
}

func (m *OverviewModel) renderMemPanel(w, h int, series SeriesSet) string {
	s := m.snap.Summary
	pct := ratioPct(float64(s.UsageMemoryBytes), float64(s.AllocatableMemoryBytes))
	reqPct := ratioPct(float64(s.RequestedMemoryBytes), float64(s.AllocatableMemoryBytes))

	title := fmt.Sprintf("Memory %.1f%%", pct)
	right := fmt.Sprintf("%s / %s", formatBytes(s.UsageMemoryBytes), formatBytes(s.AllocatableMemoryBytes))
	footerL := fmt.Sprintf("req %s (%.0f%%) · peak %.0f%% · OOMs %d",
		formatBytes(s.RequestedMemoryBytes), reqPct, series.PeakMem, s.OOMKillCount)
	footerR := ""
	if m.nodeOverlay {
		footerR = "overlay: nodes"
	}

	var overlays []bt.OverlaySeries
	if m.nodeOverlay {
		for i, name := range series.TopNodes {
			overlays = append(overlays, bt.OverlaySeries{
				Label:  shortNodeName(name),
				Values: series.NodeMem[name],
				Color:  m.theme.NodePalette[i%len(m.theme.NodePalette)],
			})
		}
	}

	chart := bt.RenderAreaChart(m.theme, series.Mem, bt.AreaChartOpts{
		Width:       w - 2,
		Height:      h - 2,
		MaxValue:    100,
		YTopLabel:   "100%",
		YMidLabel:   "50%",
		YBotLabel:   "0%",
		XStartLabel: windowLabels[m.windowIdx],
		XEndLabel:   "now",
		Overlays:    overlays,
	})

	return bt.RenderPanel(m.theme, bt.PanelOpts{
		Title:       title,
		RightTitle:  right,
		FooterLeft:  footerL,
		FooterRight: footerR,
		Width:       w,
		Height:      h,
		Focused:     m.focus == panelMem,
	}, chart)
}

func (m *OverviewModel) renderNetPanel(w, h int, series SeriesSet) string {
	s := m.snap.Summary
	right := fmt.Sprintf("↓%s  ↑%s", formatRate(s.NetworkRxRateBytesPerS), formatRate(s.NetworkTxRateBytesPerS))
	footerL := fmt.Sprintf("peak ↓%s · ↑%s", formatRate(series.PeakRx), formatRate(series.PeakTx))

	chart := bt.RenderMirrorChart(m.theme, series.NetRx, series.NetTx, bt.MirrorChartOpts{
		Width:       w - 2,
		Height:      h - 2,
		TopColor:    m.theme.RxColor,
		BottomColor: m.theme.TxColor,
		TopLabel:    "RX",
		BottomLabel: "TX",
	})

	return bt.RenderPanel(m.theme, bt.PanelOpts{
		Title:      "Network I/O",
		RightTitle: right,
		FooterLeft: footerL,
		Width:      w,
		Height:     h,
		Focused:    m.focus == panelNet,
	}, chart)
}

func (m *OverviewModel) renderDiskPanel(w, h int, series SeriesSet) string {
	s := m.snap.Summary
	right := fmt.Sprintf("R:%s  W:%s", formatRate(s.DiskReadRateBytesPerS), formatRate(s.DiskWriteRateBytesPerS))
	footerL := fmt.Sprintf("PVs %d · PVCs %d · Vols in use %d", s.PVCount, s.PVCCount, s.VolumesInUse)
	footerR := fmt.Sprintf("peak W:%s", formatRate(series.PeakWr))

	chart := bt.RenderMirrorChart(m.theme, series.DiskRd, series.DiskWr, bt.MirrorChartOpts{
		Width:       w - 2,
		Height:      h - 2,
		TopColor:    m.theme.DiskRead,
		BottomColor: m.theme.DiskWrite,
		TopLabel:    "RD",
		BottomLabel: "WR",
	})

	return bt.RenderPanel(m.theme, bt.PanelOpts{
		Title:       "Disk I/O",
		RightTitle:  right,
		FooterLeft:  footerL,
		FooterRight: footerR,
		Width:       w,
		Height:      h,
		Focused:     m.focus == panelDisk,
	}, chart)
}

func (m *OverviewModel) renderPSIPanel(w, h int) string {
	innerW := max(20, w-4)
	barW := clampInt(innerW-25, 8, 44)

	rows := []string{
		m.renderPressureRow("CPU Stall", m.gCPUStall.Value(), barW, 5, 15),
		m.renderPressureRow("MEM Stall", m.gMemStall.Value(), barW, 3, 10),
		m.renderPressureRow("I/O Stall", m.gIOStall.Value(), barW, 5, 15),
		m.renderPressureRow("CFS Throt", m.gCFSThrot.Value(), barW, 10, 25),
	}

	right := "linux PSI + cgroup v2"
	if m.snap.Cluster.PSIBeta {
		right = "PSI beta"
	}

	return bt.RenderPanel(m.theme, bt.PanelOpts{
		Title:      "Kernel Pressure (PSI & CFS)",
		RightTitle: right,
		Width:      w,
		Height:     h,
		Focused:    m.focus == panelPSI,
	}, strings.Join(rows, "\n"))
}

func (m *OverviewModel) renderPressureRow(label string, ratio float64, barW int, warnPct, critPct float64) string {
	pct := ratio * 100
	statusGlyph := "● ok"
	statusCol := m.theme.OK
	switch {
	case pct >= critPct:
		statusGlyph = "✕ crit"
		statusCol = m.theme.Crit
	case pct >= warnPct:
		statusGlyph = "▲ elev"
		statusCol = m.theme.Warn
	}

	lbl := m.theme.StyleFG(m.theme.Text).Render(fmt.Sprintf("%-10s", label))
	visualRatio := math.Min(1.0, pct/25.0)
	bar := bt.RenderMeter(m.theme, visualRatio, barW, true, nil)
	val := m.theme.StyleFG(m.theme.Text).Bold(pct >= warnPct).Render(fmt.Sprintf("%5.1f%%", pct))
	st := m.theme.StyleFG(statusCol).Render(fmt.Sprintf("%-6s", statusGlyph))
	return fmt.Sprintf(" %s %s %s %s", lbl, bar, val, st)
}

func (m *OverviewModel) renderHotspotsPanel(w, h int) string {
	innerW := max(16, w-2)
	innerH := max(1, h-2)

	var lines []string
	if len(m.hotspots) == 0 {
		lines = append(lines, " "+m.theme.StyleFG(m.theme.OK).Render("● No active cluster hotspots"))
	} else {
		maxRows := min(len(m.hotspots), innerH)
		for i := 0; i < maxRows; i++ {
			item := m.hotspots[i]
			selected := i == m.hotspotIdx && m.focus == panelHotspots

			glyphCol := m.theme.OK
			switch item.severity {
			case 3:
				glyphCol = m.theme.Crit
			case 2:
				glyphCol = m.theme.Warn
			case 1:
				glyphCol = m.theme.Accent
			}

			nameW := clampInt(innerW/2-3, 12, 30)
			name := truncatePlain(item.name, nameW)
			prefix := " "
			if selected {
				prefix = "▸"
			}

			if selected {
				rowText := fmt.Sprintf(" %s %s %-*s  %s", prefix, item.glyph, nameW, name, item.detail)
				rowStyle := lipgloss.NewStyle().Bold(true)
				if m.theme.Monochrome {
					rowStyle = rowStyle.Reverse(true)
				} else {
					rowStyle = rowStyle.Background(m.theme.SelectBg).Foreground(m.theme.SelectFg)
				}
				lines = append(lines, rowStyle.Render(bt.FitLine(rowText, innerW)))
			} else {
				row := fmt.Sprintf(" %s %s %s  %s",
					" ",
					m.theme.StyleFG(glyphCol).Bold(item.severity >= 2).Render(item.glyph),
					m.theme.StyleFG(m.theme.Text).Render(fmt.Sprintf("%-*s", nameW, name)),
					m.theme.StyleFG(m.theme.Muted).Render(item.detail),
				)
				lines = append(lines, row)
			}
		}
	}

	return bt.RenderPanel(m.theme, bt.PanelOpts{
		Title:      "Hotspots",
		RightTitle: "↑/↓ select · Enter inspect",
		Width:      w,
		Height:     h,
		Focused:    m.focus == panelHotspots,
	}, strings.Join(lines, "\n"))
}

func (m *OverviewModel) renderLoadingState(w, availH int) string {
	msg := m.statusText
	if m.lastErr != nil {
		msg = fmt.Sprintf("Error: %v", m.lastErr)
	}
	if msg == "" {
		msg = "Waiting for initial cluster snapshot..."
	}
	body := "\n  " + m.theme.StyleFG(m.theme.Accent).Bold(true).Render("● ") + m.theme.StyleFG(m.theme.Text).Render(msg) +
		"\n\n  " + m.theme.StyleFG(m.theme.Muted).Render("Press q to quit · m to preview themes")
	return bt.RenderPanel(m.theme, bt.PanelOpts{
		Title:   "ktop v0.8 Bubble Tea POC",
		Width:   w,
		Height:  availH,
		Focused: true,
	}, body)
}

func (m *OverviewModel) renderTopMeta() string {
	muted := m.theme.StyleFG(m.theme.Muted)
	sep := m.theme.StyleFG(m.theme.Subtle).Render(" · ")
	if m.snap == nil {
		return muted.Render("connecting...")
	}
	ctxName := m.snap.Cluster.Context
	if ctxName == "" {
		ctxName = "cluster"
	}
	ver := m.snap.Cluster.KubernetesVersion
	if ver == "" {
		ver = "k8s"
	}
	liveBadge := m.theme.StyleFG(m.theme.OK).Bold(true).Render("● LIVE")
	if m.demoMode {
		liveBadge = m.theme.StyleFG(m.theme.Warn).Bold(true).Render("◆ DEMO")
	}
	return strings.Join([]string{
		liveBadge,
		m.theme.StyleFG(m.theme.Text).Render(ctxName),
		muted.Render(ver),
		muted.Render("ns:" + m.namespace),
	}, sep)
}

func (m *OverviewModel) renderRightNote() string {
	anim := "on"
	if !m.animations || m.theme.Monochrome {
		anim = "off"
	}
	if m.activePage == pageNodes {
		return fmt.Sprintf("theme:%s · spring:%s", m.theme.Name, anim)
	}
	return fmt.Sprintf("theme:%s · win:%s · spring:%s", m.theme.Name, windowLabels[m.windowIdx], anim)
}

func (m *OverviewModel) keyHints() []bt.KeyHint {
	if m.activePage == pageNodes {
		return []bt.KeyHint{
			{Key: "1-2", Label: "page"},
			{Key: "s", Label: "sort"},
			{Key: "/", Label: "filter"},
			{Key: "enter", Label: "inspect"},
			{Key: "m", Label: "theme"},
			{Key: "q", Label: "quit"},
		}
	}
	return []bt.KeyHint{
		{Key: "1-2", Label: "page"},
		{Key: "t", Label: "window"},
		{Key: "g", Label: "overlay"},
		{Key: "m", Label: "theme"},
		{Key: "a", Label: "spring"},
		{Key: "enter", Label: "inspect"},
		{Key: "q", Label: "quit"},
	}
}

func buildHotspots(snap *snapshot.Snapshot) []hotspotItem {
	if snap == nil {
		return nil
	}
	var items []hotspotItem

	for i := range snap.Pods {
		p := snap.Pods[i]
		pCopy := p
		if isUnhealthyPodStatus(p.Status) {
			items = append(items, hotspotItem{
				kind:     hotspotPod,
				severity: 3,
				glyph:    "✕",
				name:     p.Name,
				detail:   fmt.Sprintf("%s (rst %d)", p.Status, p.Restarts),
				pod:      &pCopy,
			})
		}
	}

	podIndices := make([]int, 0, len(snap.Pods))
	for i, p := range snap.Pods {
		if !isUnhealthyPodStatus(p.Status) {
			podIndices = append(podIndices, i)
		}
	}
	sort.Slice(podIndices, func(a, b int) bool {
		pa, pb := snap.Pods[podIndices[a]], snap.Pods[podIndices[b]]
		if pa.UsageCPUMillis != pb.UsageCPUMillis {
			return pa.UsageCPUMillis > pb.UsageCPUMillis
		}
		return pa.UsageMemoryBytes > pb.UsageMemoryBytes
	})
	for i := 0; i < min(3, len(podIndices)); i++ {
		p := snap.Pods[podIndices[i]]
		pCopy := p
		sev := 1
		glyph := "⚡"
		if p.CPUThrottledPct >= 15 {
			sev = 2
			glyph = "▲"
		}
		items = append(items, hotspotItem{
			kind:     hotspotPod,
			severity: sev,
			glyph:    glyph,
			name:     p.Name,
			detail:   fmt.Sprintf("%dm CPU · %s MEM", p.UsageCPUMillis, formatBytes(p.UsageMemoryBytes)),
			pod:      &pCopy,
		})
	}

	if len(snap.Nodes) > 0 {
		bestIdx := 0
		bestScore := -1.0
		for i, n := range snap.Nodes {
			score := ratioPct(float64(n.UsageCPUMillis), float64(n.AllocatableCPUMillis)) +
				ratioPct(float64(n.UsageMemoryBytes), float64(n.AllocatableMemoryBytes))*0.5
			if len(n.Pressures) > 0 {
				score += 50
			}
			if score > bestScore {
				bestScore = score
				bestIdx = i
			}
		}
		n := snap.Nodes[bestIdx]
		nCopy := n
		cpuPct := ratioPct(float64(n.UsageCPUMillis), float64(n.AllocatableCPUMillis))
		memPct := ratioPct(float64(n.UsageMemoryBytes), float64(n.AllocatableMemoryBytes))
		sev := 0
		glyph := "●"
		if len(n.Pressures) > 0 || cpuPct >= 80 {
			sev = 2
			glyph = "▲"
		}
		items = append(items, hotspotItem{
			kind:     hotspotNode,
			severity: sev,
			glyph:    glyph,
			name:     n.Name,
			detail:   fmt.Sprintf("Node CPU %.0f%% · MEM %.0f%%", cpuPct, memPct),
			node:     &nCopy,
		})
	}

	return items
}

func isUnhealthyPodStatus(status string) bool {
	switch status {
	case "Running", "Succeeded", "Completed":
		return false
	default:
		return status != ""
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
	if den <= 0 {
		return 0
	}
	return math.Max(0, math.Min(1, num/den))
}

func formatCores(millis int64) string {
	if millis < 1000 {
		return fmt.Sprintf("%dm", millis)
	}
	return fmt.Sprintf("%.2fc", float64(millis)/1000.0)
}

func formatBytes(b int64) string {
	const (
		ki = 1024.0
		mi = ki * 1024
		gi = mi * 1024
	)
	v := float64(b)
	switch {
	case v >= gi:
		return fmt.Sprintf("%.2fGi", v/gi)
	case v >= mi:
		return fmt.Sprintf("%.0fMi", v/mi)
	case v >= ki:
		return fmt.Sprintf("%.0fKi", v/ki)
	default:
		return fmt.Sprintf("%dB", b)
	}
}

func formatRate(bps float64) string {
	const (
		kb = 1024.0
		mb = kb * 1024
		gb = mb * 1024
	)
	switch {
	case bps >= gb:
		return fmt.Sprintf("%.1fGB/s", bps/gb)
	case bps >= mb:
		return fmt.Sprintf("%.1fMB/s", bps/mb)
	case bps >= kb:
		return fmt.Sprintf("%.0fKB/s", bps/kb)
	default:
		return fmt.Sprintf("%.0fB/s", bps)
	}
}

func formatUptime(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	d := time.Since(t)
	if d < 0 {
		return "0m"
	}
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	if days > 0 {
		return fmt.Sprintf("%dd %dh", days, hours)
	}
	if hours > 0 {
		return fmt.Sprintf("%dh %dm", hours, mins)
	}
	return fmt.Sprintf("%dm", mins)
}

func shortNodeName(name string) string {
	if len(name) <= 12 {
		return name
	}
	if idx := strings.LastIndex(name, "-"); idx > 0 && len(name)-idx <= 10 {
		return name[idx+1:]
	}
	return name[:12]
}

func truncatePlain(s string, maxLen int) string {
	if len(s) <= maxLen || maxLen <= 1 {
		return s
	}
	return s[:maxLen-1] + "…"
}

func emptyDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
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
