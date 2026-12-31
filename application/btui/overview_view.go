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
	"github.com/vladimirvivien/ktop/config"
	"github.com/vladimirvivien/ktop/internal/format"
	"github.com/vladimirvivien/ktop/internal/history"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	"github.com/vladimirvivien/ktop/ui/bt"
)

type overviewFocus int

const (
	focusHotspots overviewFocus = iota
	focusPSI
	focusCPU
	focusMem
	focusNet
	focusDisk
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

type overviewMode uint8

const (
	overviewCharts overviewMode = iota
	overviewTables
)

const (
	ovTableNodes = 0
	ovTablePods  = 1
)

// OverviewPage renders the [1] Overview workspace with two toggleable ('v') layouts:
// - Telemetry Wall (charts): Cluster Summary, Kernel Pressure/Hotspots, CPU/Mem, Net/Disk braille graphs
// - Classic Tabular (tables): Cluster Summary + stacked interactive Nodes and Pods tables
type OverviewPage struct {
	mode        overviewMode
	metricsNone bool
	focus       overviewFocus
	windowIdx   int
	nodeOverlay bool
	autoScaleY  bool

	hotspots   []hotspotItem
	hotspotIdx int
	hasNetDisk bool

	// Classic tabular overview state (shared TableModel builders with [2] Nodes & [3] Pods).
	nodeTable     *bt.TableModel
	podTable      *bt.TableModel
	tableFocus    int
	tableExpanded bool
	persistCols   bool
	namespace     string
	lastSnap      *snapshot.Snapshot
	lastTheme     bt.Theme
	hasTheme      bool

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

// NewOverviewPage constructs an initialized OverviewPage in default charts mode.
func NewOverviewPage() *OverviewPage {
	return NewOverviewPageWithOptions("charts", false, nil, nil, "", true, "", true, false)
}

// NewOverviewPageWithOptions constructs an OverviewPage honoring CLI/config
// overview mode, column visibility, and sort preferences.
func NewOverviewPageWithOptions(mode string, showAll bool, nodeCols, podCols []string, nodeSortCol string, nodeSortAsc bool, podSortCol string, podSortAsc bool, persist bool) *OverviewPage {
	m := overviewCharts
	if strings.EqualFold(strings.TrimSpace(mode), "tables") || strings.EqualFold(strings.TrimSpace(mode), "classic") {
		m = overviewTables
	}
	return &OverviewPage{
		mode:         m,
		focus:        focusHotspots,
		autoScaleY:   true,
		nodeTable:    newNodeTableModel(showAll, nodeCols, nodeSortCol, nodeSortAsc),
		podTable:     newPodTableModel(showAll, podCols, podSortCol, podSortAsc),
		tableFocus:   ovTableNodes,
		persistCols:  persist,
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

// SetNamespace scopes Pods displayed in tabular Overview mode to ns.
func (p *OverviewPage) SetNamespace(ns string) {
	p.namespace = ns
	p.syncTables()
}

// Mode returns the active Overview display mode ("charts" or "tables").
func (p *OverviewPage) Mode() string {
	if p.mode == overviewTables {
		return "tables"
	}
	return "charts"
}

// SetMetricsDisabled locks Overview into tabular mode when live metrics are
// unavailable (metrics-source=none), disabling the 'v' charts toggle.
func (p *OverviewPage) SetMetricsDisabled(disabled bool) {
	p.metricsNone = disabled
	if disabled {
		p.mode = overviewTables
		p.syncTables()
	}
}

func (p *OverviewPage) activeOverviewTable() *bt.TableModel {
	if p.tableFocus == ovTablePods {
		return p.podTable
	}
	return p.nodeTable
}

func (p *OverviewPage) IsEditing() bool {
	if p.mode == overviewTables {
		return p.activeOverviewTable().IsEditing()
	}
	return false
}

func (p *OverviewPage) HandleEscape() bool {
	if p.mode != overviewTables {
		return false
	}
	tm := p.activeOverviewTable()
	if tm.IsEditing() {
		tm.HandleKey(tea.KeyPressMsg{Code: tea.KeyEsc})
		return true
	}
	if tm.FilterQuery() != "" {
		tm.SetFilter("")
		return true
	}
	if p.tableExpanded {
		p.tableExpanded = false
		return true
	}
	return false
}

func (p *OverviewPage) RenderOverlay(theme bt.Theme, w, h int) string {
	if p.mode != overviewTables {
		return ""
	}
	tm := p.activeOverviewTable()
	if tm.IsPickerOpen() {
		title := "Nodes"
		if p.tableFocus == ovTablePods {
			title = "Pods"
		}
		return tm.RenderColumnPicker(theme, title, w, h)
	}
	return ""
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
	p.lastSnap = snap
	s := snap.Summary
	if strings.EqualFold(snap.Cluster.MetricsSource, "none") {
		p.metricsNone = true
		p.mode = overviewTables
	} else if snap.Cluster.MetricsSource != "" {
		p.metricsNone = false
	}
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
	} else {
		matched := false
		if prevKey != "" {
			for i, item := range p.hotspots {
				if item.namespace+"/"+item.name == prevKey {
					p.hotspotIdx = i
					matched = true
					break
				}
			}
		}
		if !matched && p.hotspotIdx >= len(p.hotspots) {
			p.hotspotIdx = len(p.hotspots) - 1
		}
	}
	p.syncTables()
}

func (p *OverviewPage) syncTables() {
	if p.lastSnap == nil {
		return
	}
	theme := p.lastTheme
	if !p.hasTheme {
		theme = bt.ResolveTheme(bt.ThemeDark, true)
	}
	populateNodeTable(p.nodeTable, p.lastSnap, theme)
	populatePodTable(p.podTable, p.lastSnap, p.namespace, theme)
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

func (p *OverviewPage) focusOrder() []overviewFocus {
	// Top-to-bottom, right-to-left across the Telemetry Wall:
	// Hotspots (R2-R) -> Kernel Pressure (R2-L) -> Memory (R3-R) -> CPU (R3-L) -> Disk I/O (R4-R) -> Network I/O (R4-L).
	if p.hasNetDisk {
		return []overviewFocus{focusHotspots, focusPSI, focusMem, focusCPU, focusDisk, focusNet}
	}
	return []overviewFocus{focusHotspots, focusPSI, focusMem, focusCPU}
}

func (p *OverviewPage) cycleFocus(delta int) {
	order := p.focusOrder()
	idx := 0
	for i, f := range order {
		if f == p.focus {
			idx = i
			break
		}
	}
	idx = (idx + delta + len(order)) % len(order)
	p.focus = order[idx]
}

func (p *OverviewPage) activateFocusedPanel() tea.Cmd {
	switch p.focus {
	case focusPSI:
		return func() tea.Msg { return OpenBreakdownMsg{Kind: BreakdownPressure} }
	case focusCPU:
		return func() tea.Msg { return OpenBreakdownMsg{Kind: BreakdownCPU} }
	case focusMem:
		return func() tea.Msg { return OpenBreakdownMsg{Kind: BreakdownMemory} }
	case focusNet:
		return func() tea.Msg { return SwitchTabMsg{TabID: "network"} }
	case focusDisk:
		return func() tea.Msg { return SwitchTabMsg{TabID: "storage"} }
	default:
		return p.openSelectedHotspot()
	}
}

func (p *OverviewPage) HandleKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if !p.IsEditing() && (msg.String() == "v" || msg.String() == "V") {
		if p.metricsNone {
			return true, nil
		}
		if p.mode == overviewCharts {
			p.mode = overviewTables
			p.syncTables()
		} else {
			p.mode = overviewCharts
			p.tableExpanded = false
		}
		return true, nil
	}

	if p.mode == overviewTables {
		return p.handleTableModeKey(msg)
	}

	switch msg.String() {
	case "tab":
		p.cycleFocus(1)
		return true, nil
	case "shift+tab":
		p.cycleFocus(-1)
		return true, nil
	case "c":
		p.focus = focusCPU
		return true, func() tea.Msg { return OpenBreakdownMsg{Kind: BreakdownCPU} }
	case "m":
		p.focus = focusMem
		return true, func() tea.Msg { return OpenBreakdownMsg{Kind: BreakdownMemory} }
	case "p":
		p.focus = focusPSI
		return true, func() tea.Msg { return OpenBreakdownMsg{Kind: BreakdownPressure} }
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
		p.focus = focusHotspots
		if p.hotspotIdx > 0 {
			p.hotspotIdx--
		}
		return true, nil
	case "down", "j":
		p.focus = focusHotspots
		if p.hotspotIdx < len(p.hotspots)-1 {
			p.hotspotIdx++
		}
		return true, nil
	case "enter":
		if cmd := p.activateFocusedPanel(); cmd != nil {
			return true, cmd
		}
		return true, nil
	}
	return false, nil
}

func (p *OverviewPage) handleTableModeKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	tm := p.activeOverviewTable()
	if !tm.IsEditing() {
		switch msg.String() {
		case "tab", "shift+tab":
			p.tableExpanded = false
			if p.tableFocus == ovTableNodes {
				p.tableFocus = ovTablePods
			} else {
				p.tableFocus = ovTableNodes
			}
			return true, nil
		}
	}

	prevSort, prevAsc := tm.SortState()
	handled, action := tm.HandleKey(msg)
	if !handled {
		return false, nil
	}
	newSort, newAsc := tm.SortState()
	if newSort != prevSort || newAsc != prevAsc {
		p.syncTables()
	}
	return true, p.handleTableModeAction(action)
}

func (p *OverviewPage) handleTableModeAction(action bt.TableAction) tea.Cmd {
	tm := p.activeOverviewTable()
	switch action {
	case bt.TableActionExpand:
		p.tableExpanded = !p.tableExpanded
	case bt.TableActionSelect:
		item, ok := tm.Selected()
		if !ok {
			return nil
		}
		if p.tableFocus == ovTableNodes {
			return func() tea.Msg {
				return OpenInspectorMsg{Target: InspectorTarget{Kind: InspectorNode, Name: item.Key}}
			}
		}
		ns, name, _ := strings.Cut(item.Key, "/")
		return func() tea.Msg {
			return OpenInspectorMsg{Target: InspectorTarget{Kind: InspectorPod, Namespace: ns, Name: name}}
		}
	case bt.TableActionYank:
		if item, ok := tm.Selected(); ok {
			val := item.CopyText
			if val == "" {
				val = item.Key
			}
			prefix := "node/"
			if p.tableFocus == ovTablePods {
				prefix = "pod/"
			}
			return copyAndToastCmd(prefix+val, val)
		}
	case bt.TableActionColumnsChanged:
		if p.persistCols {
			if p.tableFocus == ovTableNodes {
				_ = config.SaveOverviewColumns(tm.VisibleColumnIDs(), nil)
			} else {
				_ = config.SaveOverviewColumns(nil, tm.VisibleColumnIDs())
			}
		}
	}
	return nil
}

func (p *OverviewPage) tableModeRects(bodyW, bodyH int) (summaryH int, nodesRect, podsRect Rect) {
	if p.tableExpanded {
		if p.tableFocus == ovTableNodes {
			return 0, Rect{0, 0, bodyW, bodyH}, Rect{}
		}
		return 0, Rect{}, Rect{0, 0, bodyW, bodyH}
	}
	summaryH = 5
	if bodyH < 16 {
		summaryH = 4
	}
	remH := max(6, bodyH-summaryH)
	nodesH := clampInt(remH*38/100, 4, max(4, remH-4))
	podsH := max(3, remH-nodesH)
	return summaryH, Rect{0, summaryH, bodyW, nodesH}, Rect{0, summaryH + nodesH, bodyW, podsH}
}

func (p *OverviewPage) hotspotScrollStart(maxRows int) int {
	if maxRows <= 0 || p.hotspotIdx < maxRows {
		return 0
	}
	return p.hotspotIdx - maxRows + 1
}

func (p *OverviewPage) HandleMouseClick(x, y, bodyW, bodyH int) tea.Cmd {
	if p.mode == overviewTables {
		_, nRect, pRect := p.tableModeRects(bodyW, bodyH)
		if nRect.Contains(x, y) {
			p.tableFocus = ovTableNodes
			act := p.nodeTable.HandleMouseClick(y-nRect.Y-1, max(3, nRect.H-2), false)
			return p.handleTableModeAction(act)
		}
		if pRect.Contains(x, y) {
			p.tableFocus = ovTablePods
			act := p.podTable.HandleMouseClick(y-pRect.Y-1, max(3, pRect.H-2), false)
			return p.handleTableModeAction(act)
		}
		return nil
	}

	lay := p.computeLayout(bodyW, bodyH)

	switch {
	case lay.hotRect.Contains(x, y):
		p.focus = focusHotspots
		// CompactHeader table occupies row 0 inside border, so data rows start at relY >= 2.
		bodyH := max(1, lay.hotRect.H-3)
		start := p.hotspotScrollStart(bodyH)
		relRow := y - lay.hotRect.Y - 2
		rowIdx := start + relRow
		if relRow >= 0 && relRow < bodyH && rowIdx >= 0 && rowIdx < len(p.hotspots) {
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
		p.focus = focusCPU
		return func() tea.Msg { return OpenBreakdownMsg{Kind: BreakdownCPU} }
	case lay.memRect.Contains(x, y):
		p.focus = focusMem
		return func() tea.Msg { return OpenBreakdownMsg{Kind: BreakdownMemory} }
	case lay.psiRect.Contains(x, y):
		p.focus = focusPSI
		return func() tea.Msg { return OpenBreakdownMsg{Kind: BreakdownPressure} }
	case lay.netRect.Contains(x, y):
		p.focus = focusNet
		return func() tea.Msg { return SwitchTabMsg{TabID: "network"} }
	case lay.diskRect.Contains(x, y):
		p.focus = focusDisk
		return func() tea.Msg { return SwitchTabMsg{TabID: "storage"} }
	case lay.summaryRect.Contains(x, y):
		// Signal pills sit on inner row 2 (y == summaryRect.Y + 3).
		if y == lay.summaryRect.Y+3 {
			return p.handleSignalPillClick(x, lay.summaryRect.W)
		}
	}
	return nil
}

func (p *OverviewPage) HandleMouseWheel(x, y, bodyW, bodyH int, up bool) tea.Cmd {
	if p.mode == overviewTables {
		_, nRect, pRect := p.tableModeRects(bodyW, bodyH)
		if nRect.Contains(x, y) {
			p.tableFocus = ovTableNodes
			p.nodeTable.HandleMouseWheel(up)
		} else if pRect.Contains(x, y) {
			p.tableFocus = ovTablePods
			p.podTable.HandleMouseWheel(up)
		}
		return nil
	}

	lay := p.computeLayout(bodyW, bodyH)
	if lay.hotRect.Contains(x, y) && len(p.hotspots) > 0 {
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
	if p.mode == overviewTables {
		tm := p.activeOverviewTable()
		if tm.IsPickerOpen() {
			return []bt.KeyHint{
				{Key: "space", Label: "toggle"},
				{Key: "a/d", Label: "all/def"},
				{Key: "↵", Label: "apply"},
				{Key: "esc", Label: "close"},
			}
		}
		if tm.IsEditing() {
			return []bt.KeyHint{
				{Key: "type", Label: "filter"},
				{Key: "↵", Label: "apply"},
				{Key: "esc", Label: "clear"},
			}
		}
		expLbl := "expand"
		if p.tableExpanded {
			expLbl = "restore"
		}
		var hints []bt.KeyHint
		if !p.metricsNone {
			hints = append(hints, bt.KeyHint{Key: "v", Label: "charts"})
		}
		hints = append(hints,
			bt.KeyHint{Key: "tab", Label: "pane"},
			bt.KeyHint{Key: "/", Label: "filter"},
			bt.KeyHint{Key: "=", Label: "cols"},
			bt.KeyHint{Key: "x", Label: expLbl},
			bt.KeyHint{Key: "↵", Label: "inspect"},
		)
		return hints
	}
	scaleLbl := "100%Y"
	if p.autoScaleY {
		scaleLbl = "autoY"
	}
	enterLbl := "inspect"
	switch p.focus {
	case focusCPU, focusMem, focusPSI:
		enterLbl = "breakdown"
	case focusNet:
		enterLbl = "network"
	case focusDisk:
		enterLbl = "storage"
	}
	return []bt.KeyHint{
		{Key: "tab", Label: "pane"},
		{Key: "↵", Label: enterLbl},
		{Key: "v", Label: "tables"},
		{Key: "t", Label: overviewTimeWindows[p.windowIdx].label},
		{Key: "y", Label: scaleLbl},
		{Key: "g", Label: "nodes"},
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

	const gapX = 1 // 1-column breathing space between paired side-by-side panels
	leftW := (w - gapX) / 2
	rightW := w - gapX - leftW
	rightX := leftW + gapX

	row1H := 5 // Exact 3 inner rows + 2 borders: zero clipping, maximum graph room
	row2H := 7 // 5 inner rows + 2 borders: 1 compact header + 4 Hotspots rows / 4 PSI + 1 status row
	remH := max(6, availH-row1H-row2H)

	if p.hasNetDisk {
		gapY := 0
		if remH >= 11 {
			gapY = 1 // 1-row visual gap between CPU/Memory and Network/Disk panel sets
		}
		chartsH := max(9, remH-gapY)
		row3H := max(5, chartsH*58/100)
		row4H := max(4, chartsH-row3H)
		if row1H+row2H+row3H+gapY+row4H > availH {
			row4H = max(4, availH-row1H-row2H-row3H-gapY)
		}
		netY := row1H + row2H + row3H + gapY
		return overviewLayout{
			summaryRect: Rect{0, 0, w, row1H},
			psiRect:     Rect{0, row1H, leftW, row2H},
			hotRect:     Rect{rightX, row1H, rightW, row2H},
			cpuRect:     Rect{0, row1H + row2H, leftW, row3H},
			memRect:     Rect{rightX, row1H + row2H, rightW, row3H},
			netRect:     Rect{0, netY, leftW, row4H},
			diskRect:    Rect{rightX, netY, rightW, row4H},
		}
	}

	return overviewLayout{
		summaryRect: Rect{0, 0, w, row1H},
		psiRect:     Rect{0, row1H, leftW, row2H},
		hotRect:     Rect{rightX, row1H, rightW, row2H},
		cpuRect:     Rect{0, row1H + row2H, leftW, remH},
		memRect:     Rect{rightX, row1H + row2H, rightW, remH},
	}
}

func (p *OverviewPage) View(theme bt.Theme, w, h int, snap *snapshot.Snapshot, hist *history.Store) string {
	if !p.hasTheme || p.lastTheme.Name != theme.Name || p.lastTheme.Monochrome != theme.Monochrome {
		p.lastTheme = theme
		p.hasTheme = true
		p.syncTables()
	}

	if p.mode == overviewTables {
		return p.renderTableModeView(theme, w, h, snap)
	}

	win := overviewTimeWindows[p.windowIdx]
	var series history.SeriesSet
	if hist != nil {
		series = hist.Extract(win.dur, 4)
	}
	series = p.applySpringLeadingEdge(series)

	lay := p.computeLayout(w, h)
	if lay.singleCol {
		return strings.Join([]string{
			p.renderSummaryPanel(theme, lay.summaryRect.W, lay.summaryRect.H, snap),
			p.renderHotspotsPanel(theme, lay.hotRect.W, lay.hotRect.H),
			p.renderCPUPanel(theme, lay.cpuRect.W, lay.cpuRect.H, snap, series),
			p.renderMemPanel(theme, lay.memRect.W, lay.memRect.H, snap, series),
		}, "\n")
	}

	joinPair := func(left, right string) string {
		return lipgloss.JoinHorizontal(lipgloss.Top, left, " ", right)
	}

	rows := []string{
		p.renderSummaryPanel(theme, lay.summaryRect.W, lay.summaryRect.H, snap),
		joinPair(
			p.renderPSIPanel(theme, lay.psiRect.W, lay.psiRect.H, snap),
			p.renderHotspotsPanel(theme, lay.hotRect.W, lay.hotRect.H),
		),
		joinPair(
			p.renderCPUPanel(theme, lay.cpuRect.W, lay.cpuRect.H, snap, series),
			p.renderMemPanel(theme, lay.memRect.W, lay.memRect.H, snap, series),
		),
	}

	if p.hasNetDisk && lay.netRect.H > 0 {
		if lay.netRect.Y > lay.cpuRect.Y+lay.cpuRect.H {
			rows = append(rows, strings.Repeat(" ", w))
		}
		rows = append(rows, joinPair(
			p.renderNetPanel(theme, lay.netRect.W, lay.netRect.H, snap, series),
			p.renderDiskPanel(theme, lay.diskRect.W, lay.diskRect.H, snap, series),
		))
	}

	return strings.Join(rows, "\n")
}

func (p *OverviewPage) renderTableModeView(theme bt.Theme, w, h int, snap *snapshot.Snapshot) string {
	renderTbl := func(tm *bt.TableModel, baseTitle, emptyText string, focused bool, rw, rh int) string {
		vis, tot := tm.Count()
		title := fmt.Sprintf("%s (%d)", baseTitle, vis)
		if vis != tot {
			title = fmt.Sprintf("%s (%d/%d)", baseTitle, vis, tot)
		}
		if tm.FilterQuery() != "" {
			title += fmt.Sprintf(" [/%s]", tm.FilterQuery())
		}
		if p.tableExpanded && focused {
			title += " [EXPANDED]"
		}
		sortCol, sortAsc := tm.SortState()
		arrow := "▲"
		if !sortAsc {
			arrow = "▼"
		}
		footerLeft := ""
		if tm.IsEditing() && !tm.IsPickerOpen() {
			footerLeft = "filter: /" + tm.FilterQuery() + "█"
		}
		body := tm.View(theme, max(16, rw-2), max(2, rh-2), focused, false, emptyText)
		return bt.RenderPanel(theme, bt.PanelOpts{
			Title:       title,
			RightTitle:  fmt.Sprintf("sort %s %s", sortCol, arrow),
			FooterLeft:  footerLeft,
			FooterRight: fmt.Sprintf("%d/%d", vis, tot),
			Width:       rw,
			Height:      rh,
			Focused:     focused,
		}, body)
	}

	summaryH, nRect, pRect := p.tableModeRects(w, h)
	if p.tableExpanded {
		if p.tableFocus == ovTableNodes {
			return renderTbl(p.nodeTable, "Nodes", "No nodes found", true, nRect.W, nRect.H)
		}
		return renderTbl(p.podTable, "Pods", "No pods found", true, pRect.W, pRect.H)
	}

	summary := p.renderSummaryPanel(theme, w, summaryH, snap)
	nodesPane := renderTbl(p.nodeTable, "Nodes", "No nodes found", p.tableFocus == ovTableNodes, nRect.W, nRect.H)
	podsPane := renderTbl(p.podTable, "Pods", "No pods found", p.tableFocus == ovTablePods, pRect.W, pRect.H)
	return summary + "\n" + nodesPane + "\n" + podsPane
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
	healthGlyph := "●"
	if s.HealthScore < 50 {
		statusLabel = "CRITICAL"
		healthGlyph = "✕"
	} else if s.HealthScore < 80 {
		statusLabel = "DEGRADED"
		healthGlyph = "▲"
	}
	hc := theme.HealthColor(s.HealthScore)

	sliText := theme.StyleFG(theme.Muted).Render("n/a")
	if s.SLIAvailable {
		if s.SLIUnhealthyComponents > 0 {
			sliText = theme.StyleFG(theme.Crit).Bold(true).Render(fmt.Sprintf("%d fail", s.SLIUnhealthyComponents))
		} else {
			sliText = theme.StyleFG(theme.OK).Render("OK")
		}
	}
	ksmText := theme.StyleFG(theme.Muted).Render("off")
	if s.KSMAvailable {
		ksmText = theme.StyleFG(theme.OK).Render("active")
	}

	// Nodes status indicator (colorized dot + ratio, no bulky bar graph).
	nodesGlyph, nodesCol := "●", theme.OK
	switch {
	case s.NodesCount == 0:
		nodesGlyph, nodesCol = "○", theme.Muted
	case s.NodesReady == 0:
		nodesGlyph, nodesCol = "✕", theme.Crit
	case s.NodesReady < s.NodesCount || s.NodePressureCount > 0:
		nodesGlyph, nodesCol = "▲", theme.Warn
	}

	// Pods status indicator.
	podsGlyph, podsCol := "●", theme.OK
	switch {
	case s.PodsAvailable == 0:
		podsGlyph, podsCol = "○", theme.Muted
	case s.CrashLoopPods > 0 || s.OOMKillCount > 0:
		podsGlyph, podsCol = "✕", theme.Crit
	case s.PodsRunning < s.PodsAvailable || s.ProbeFailingPods > 0:
		podsGlyph, podsCol = "▲", theme.Warn
	}

	// Restarts badge colorization.
	rstStyle := theme.StyleFG(theme.Muted)
	if s.ContainerRestarts >= 10 {
		rstStyle = theme.StyleFG(theme.Crit).Bold(true)
	} else if s.ContainerRestarts > 0 {
		rstStyle = theme.StyleFG(theme.Warn)
	}

	sep := theme.StyleFG(theme.Subtle).Render(" · ")
	div := theme.StyleFG(theme.Border).Render(" │ ")
	if theme.Monochrome {
		sep = " · "
		div = " │ "
	}

	formatScopeRow := func(colW int) string {
		nsUnit := "NS"
		if colW >= 44 {
			nsUnit = "Namespaces"
		}
		return fmt.Sprintf(" %s%s%s%s%s",
			theme.StyleFG(theme.Text).Render(fmt.Sprintf("%d %s", s.Namespaces, nsUnit)),
			sep,
			theme.StyleFG(theme.Text).Render(fmt.Sprintf("%d Containers", s.ContainerCount)),
			sep,
			rstStyle.Render(fmt.Sprintf("%d Restarts", s.ContainerRestarts)),
		)
	}

	if w < 84 {
		lines := []string{
			fmt.Sprintf(" %s %s %s  %s %d/%d  %s %d/%d",
				theme.StyleFG(hc).Bold(true).Render(healthGlyph),
				theme.StyleFG(theme.Text).Bold(true).Render(fmt.Sprintf("%d/100", score)),
				theme.StyleFG(hc).Bold(true).Render(statusLabel),
				theme.StyleFG(nodesCol).Render(nodesGlyph+" Nodes"), s.NodesReady, s.NodesCount,
				theme.StyleFG(podsCol).Render(podsGlyph+" Pods"), s.PodsRunning, s.PodsAvailable),
			fmt.Sprintf(" %d NS · %d Containers · %s · Dep %d/%d · SLIs %s",
				s.Namespaces, s.ContainerCount,
				rstStyle.Render(fmt.Sprintf("%d Restarts", s.ContainerRestarts)),
				s.DeploymentsReady, s.DeploymentsTotal, sliText),
			" " + theme.StyleFG(theme.Muted).Render("Signals ") + p.buildSignalPills(theme, snap),
		}
		return bt.RenderPanel(theme, bt.PanelOpts{
			Title:  "Cluster Summary",
			Width:  w,
			Height: h,
		}, strings.Join(lines, "\n"))
	}

	col1 := []string{
		fmt.Sprintf(" %s %s %s %s",
			theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-7s", "Health")),
			theme.StyleFG(hc).Bold(true).Render(healthGlyph),
			theme.StyleFG(theme.Text).Bold(true).Render(fmt.Sprintf("%3d/100", score)),
			theme.StyleFG(hc).Bold(true).Render(statusLabel),
		),
		fmt.Sprintf(" %s %s%s%s %s%s%s %s",
			theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-7s", "Uptime")),
			theme.StyleFG(theme.Text).Render(format.Uptime(s.Uptime)),
			sep,
			theme.StyleFG(theme.Muted).Render("SLIs"), sliText,
			sep,
			theme.StyleFG(theme.Muted).Render("KSM"), ksmText,
		),
		fmt.Sprintf(" %s %s",
			theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-7s", "Signals")),
			p.buildSignalPills(theme, snap),
		),
	}

	if w < 108 {
		leftW := (innerW - 3) / 2
		rightW := innerW - 3 - leftW
		col2 := []string{
			p.renderStatusRatioRow(theme, "Nodes", nodesGlyph, fmt.Sprintf("%d/%d Ready", s.NodesReady, s.NodesCount), p.gNodes.Value(), nodesCol),
			p.renderStatusRatioRow(theme, "Pods", podsGlyph, fmt.Sprintf("%d/%d Run", s.PodsRunning, s.PodsAvailable), p.gPods.Value(), podsCol),
			formatScopeRow(rightW),
		}
		rows := make([]string, len(col1))
		for i := range col1 {
			rows[i] = bt.FitLine(col1[i], leftW) + div + bt.FitLine(col2[i], rightW)
		}
		return bt.RenderPanel(theme, bt.PanelOpts{
			Title:  "Cluster Summary",
			Width:  w,
			Height: h,
		}, strings.Join(rows, "\n"))
	}

	// 3-column layout: Health & Signals | Fleet & Counts | Workloads & Storage.
	avail := innerW - 6 // two " │ " dividers
	w1 := avail * 33 / 100
	w2 := avail * 34 / 100
	w3 := avail - w1 - w2

	col2 := []string{
		p.renderStatusRatioRow(theme, "Nodes", nodesGlyph, fmt.Sprintf("%d/%d Ready", s.NodesReady, s.NodesCount), p.gNodes.Value(), nodesCol),
		p.renderStatusRatioRow(theme, "Pods", podsGlyph, fmt.Sprintf("%d/%d Run", s.PodsRunning, s.PodsAvailable), p.gPods.Value(), podsCol),
		formatScopeRow(w2),
	}

	depText := renderReadyFraction(theme, s.DeploymentsReady, s.DeploymentsTotal)
	dsText := renderReadyFraction(theme, s.DaemonSetsReady, s.DaemonSetsDesired)
	col3 := []string{
		fmt.Sprintf(" %s %s%s%s %s",
			theme.StyleFG(theme.Muted).Render("Deployments"), depText, sep,
			theme.StyleFG(theme.Muted).Render("DaemonSets"), dsText,
		),
		fmt.Sprintf(" %s %d%s%s %d%s%s %d",
			theme.StyleFG(theme.Muted).Render("StatefulSets"), s.StatefulSetsReady, sep,
			theme.StyleFG(theme.Muted).Render("Jobs"), s.JobsCount, sep,
			theme.StyleFG(theme.Muted).Render("CronJobs"), s.CronJobsCount,
		),
		fmt.Sprintf(" %s %d%s%s %d%s%s %d",
			theme.StyleFG(theme.Muted).Render("PVs"), s.PVCount, sep,
			theme.StyleFG(theme.Muted).Render("PVCs"), s.PVCCount, sep,
			theme.StyleFG(theme.Muted).Render("Volumes"), s.VolumesInUse,
		),
	}

	rows := make([]string, len(col1))
	for i := range col1 {
		rows[i] = bt.FitLine(col1[i], w1) + div + bt.FitLine(col2[i], w2) + div + bt.FitLine(col3[i], w3)
	}

	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:  "Cluster Summary",
		Width:  w,
		Height: h,
	}, strings.Join(rows, "\n"))
}

type signalPill struct {
	text       string
	rendered   string
	tabID      string
	breakdown  *BreakdownKind
}

func (p *OverviewPage) signalPills(theme bt.Theme, snap *snapshot.Snapshot) []signalPill {
	if snap == nil {
		return nil
	}
	s := snap.Summary
	var pills []signalPill
	pressKind := BreakdownPressure
	if s.CrashLoopPods > 0 {
		txt := fmt.Sprintf("✕ %d CrashLoop", s.CrashLoopPods)
		pills = append(pills, signalPill{text: txt, rendered: theme.StyleFG(theme.Crit).Bold(true).Render(txt), tabID: "pods"})
	}
	if s.OOMKillCount > 0 {
		txt := fmt.Sprintf("✕ %d OOM", s.OOMKillCount)
		pills = append(pills, signalPill{text: txt, rendered: theme.StyleFG(theme.Crit).Bold(true).Render(txt), tabID: "pods"})
	}
	if s.ProbeFailingPods > 0 {
		txt := fmt.Sprintf("▲ %d ProbeFail", s.ProbeFailingPods)
		pills = append(pills, signalPill{text: txt, rendered: theme.StyleFG(theme.Warn).Render(txt), tabID: "pods"})
	}
	if s.NodePressureCount > 0 {
		txt := fmt.Sprintf("▲ %d Pressured", s.NodePressureCount)
		pills = append(pills, signalPill{text: txt, rendered: theme.StyleFG(theme.Warn).Render(txt), breakdown: &pressKind})
	}
	if s.KSMHPAsLimited > 0 {
		txt := fmt.Sprintf("▲ %d HPA Max", s.KSMHPAsLimited)
		pills = append(pills, signalPill{text: txt, rendered: theme.StyleFG(theme.Warn).Render(txt), tabID: "workloads"})
	}
	if snap.Storage != nil && snap.Storage.Summary.HighFillCount > 0 {
		txt := fmt.Sprintf("▲ %d PVC>=85%%", snap.Storage.Summary.HighFillCount)
		pills = append(pills, signalPill{text: txt, rendered: theme.StyleFG(theme.Warn).Render(txt), tabID: "storage"})
	}
	if snap.Network != nil && snap.Network.Summary.ZeroEndpointServices > 0 {
		txt := fmt.Sprintf("▲ %d 0-EP Svc", snap.Network.Summary.ZeroEndpointServices)
		pills = append(pills, signalPill{text: txt, rendered: theme.StyleFG(theme.Warn).Render(txt), tabID: "network"})
	}
	if snap.Events != nil && snap.Events.Summary.WarningCount > 0 && len(pills) < 3 {
		txt := fmt.Sprintf("▲ %d Warn", snap.Events.Summary.WarningCount)
		pills = append(pills, signalPill{text: txt, rendered: theme.StyleFG(theme.Warn).Render(txt), tabID: "events"})
	}
	if s.AvgNodeCPUStallPct >= 5.0 {
		txt := fmt.Sprintf("▲ CPU Stall %.1f%%", s.AvgNodeCPUStallPct)
		pills = append(pills, signalPill{text: txt, rendered: theme.StyleFG(theme.Warn).Render(txt), breakdown: &pressKind})
	}
	return pills
}

func (p *OverviewPage) buildSignalPills(theme bt.Theme, snap *snapshot.Snapshot) string {
	pills := p.signalPills(theme, snap)
	if len(pills) == 0 {
		return theme.StyleFG(theme.OK).Render("● All clear")
	}
	rendered := make([]string, len(pills))
	for i, sp := range pills {
		rendered[i] = sp.rendered
	}
	return strings.Join(rendered, theme.StyleFG(theme.Subtle).Render(" · "))
}

func (p *OverviewPage) handleSignalPillClick(x, summaryW int) tea.Cmd {
	if p.lastSnap == nil {
		return nil
	}
	theme := p.lastTheme
	if !p.hasTheme {
		theme = bt.ResolveTheme(bt.ThemeDark, true)
	}
	pills := p.signalPills(theme, p.lastSnap)
	if len(pills) == 0 {
		return nil
	}
	// Border (1) + " Signals " (1 + 7 + 1 = 9) => pills start at x = 10.
	curX := 10
	maxX := summaryW - 1
	if summaryW >= 108 {
		maxX = 1 + (summaryW-2-6)*33/100
	} else if summaryW >= 74 {
		maxX = 1 + (summaryW-2-3)/2
	}
	if x < curX || x >= maxX {
		return nil
	}
	const sepW = 3 // " · "
	for i, sp := range pills {
		pw := lipgloss.Width(sp.text)
		endX := min(maxX, curX+pw)
		if x >= curX && x < endX {
			if sp.breakdown != nil {
				k := *sp.breakdown
				return func() tea.Msg { return OpenBreakdownMsg{Kind: k} }
			}
			if sp.tabID != "" {
				id := sp.tabID
				return func() tea.Msg { return SwitchTabMsg{TabID: id} }
			}
			return nil
		}
		curX += pw
		if i < len(pills)-1 {
			curX += sepW
		}
	}
	return nil
}

// renderStatusRatioRow renders an aligned status row with a compact colorized
// status glyph, count ratio, and muted percentage (no bulky bar blocks).
func (p *OverviewPage) renderStatusRatioRow(theme bt.Theme, label, glyph, counts string, ratio float64, col color.Color) string {
	pct := int(math.Round(ratio * 100))
	lbl := theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-7s", label))
	dot := theme.StyleFG(col).Bold(true).Render(glyph)
	cnt := theme.StyleFG(theme.Text).Bold(true).Render(fmt.Sprintf("%-11s", counts))
	pctStr := theme.StyleFG(col).Render(fmt.Sprintf("%3d%%", pct))
	return fmt.Sprintf(" %s %s %s %s", lbl, dot, cnt, pctStr)
}

func renderReadyFraction(theme bt.Theme, ready, total int) string {
	txt := fmt.Sprintf("%d/%d", ready, total)
	if total == 0 {
		return theme.StyleFG(theme.Muted).Render(txt)
	}
	if ready < total {
		return theme.StyleFG(theme.Warn).Bold(true).Render(txt)
	}
	return theme.StyleFG(theme.OK).Render(txt)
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

func (p *OverviewPage) renderCPUPanel(theme bt.Theme, w, h int, snap *snapshot.Snapshot, series history.SeriesSet) string {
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

	refVal := 0.0
	refLbl := ""
	if reqPct > 3 {
		refVal = reqPct
		refLbl = fmt.Sprintf("req %.0f%%", reqPct)
	}

	chart := bt.RenderAreaChart(theme, series.CPU, bt.AreaChartOpts{
		Width:         max(10, w-2),
		Height:        max(2, h-2),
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

func (p *OverviewPage) renderMemPanel(theme bt.Theme, w, h int, snap *snapshot.Snapshot, series history.SeriesSet) string {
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

	refVal := 0.0
	refLbl := ""
	if reqPct > 3 {
		refVal = reqPct
		refLbl = fmt.Sprintf("req %.0f%%", reqPct)
	}

	chart := bt.RenderAreaChart(theme, series.Mem, bt.AreaChartOpts{
		Width:         max(10, w-2),
		Height:        max(2, h-2),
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

func (p *OverviewPage) renderNetPanel(theme bt.Theme, w, h int, snap *snapshot.Snapshot, series history.SeriesSet) string {
	chart := bt.RenderMirrorChart(theme, series.NetRx, series.NetTx, bt.MirrorChartOpts{
		Width:          max(10, w-2),
		Height:         max(2, h-2),
		TopLabel:       "RX",
		BottomLabel:    "TX",
		TopColor:       theme.RxColor,
		BottomColor:    theme.TxColor,
		ShowCenterline: true,
		MinScale:       1024,
	})
	dropsRate := 0.0
	errsRate := 0.0
	if snap.Network != nil {
		dropsRate = snap.Network.Summary.DropsPerSec
		errsRate = snap.Network.Summary.ErrorsPerSec
	}
	footerLeft := fmt.Sprintf("drops %s/s · errs %s/s", formatCompactRate(dropsRate), formatCompactRate(errsRate))
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:      "Network I/O",
		RightTitle: fmt.Sprintf("↓%s · ↑%s", format.BytesRate(p.gChartNetRx.Value()), format.BytesRate(p.gChartNetTx.Value())),
		FooterLeft: footerLeft,
		Width:      w,
		Height:     h,
		Focused:    p.focus == focusNet,
	}, chart)
}

func (p *OverviewPage) renderDiskPanel(theme bt.Theme, w, h int, snap *snapshot.Snapshot, series history.SeriesSet) string {
	s := snap.Summary
	chart := bt.RenderMirrorChart(theme, series.DiskRd, series.DiskWr, bt.MirrorChartOpts{
		Width:          max(10, w-2),
		Height:         max(2, h-2),
		TopLabel:       "RD",
		BottomLabel:    "WR",
		TopColor:       theme.DiskRead,
		BottomColor:    theme.DiskWrite,
		ShowCenterline: true,
		MinScale:       1024,
	})
	footerRight := ""
	if snap.Storage != nil && snap.Storage.Summary.HighFillCount > 0 {
		footerRight = fmt.Sprintf("%d high-fill", snap.Storage.Summary.HighFillCount)
	}
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:       "Disk I/O",
		RightTitle:  fmt.Sprintf("R %s · W %s", format.BytesRate(p.gChartDiskRd.Value()), format.BytesRate(p.gChartDiskWr.Value())),
		FooterLeft:  fmt.Sprintf("PVs: %d · PVCs: %d · Vols: %d", s.PVCount, s.PVCCount, s.VolumesInUse),
		FooterRight: footerRight,
		Width:       w,
		Height:      h,
		Focused:     p.focus == focusDisk,
	}, chart)
}

func (p *OverviewPage) renderPSIPanel(theme bt.Theme, w, h int, snap *snapshot.Snapshot) string {
	barW := clampInt(w-32, 8, 22)
	condStatus := theme.StyleFG(theme.OK).Render("● none")
	if snap.Summary.NodePressureCount > 0 {
		condStatus = theme.StyleFG(theme.Warn).Bold(true).Render(fmt.Sprintf("▲ %d node(s)", snap.Summary.NodePressureCount))
	}
	rows := []string{
		p.renderPressureRow(theme, "CPU Stall", p.gCPUStall.Value(), barW, 5, 15),
		p.renderPressureRow(theme, "MEM Stall", p.gMemStall.Value(), barW, 3, 10),
		p.renderPressureRow(theme, "I/O Stall", p.gIOStall.Value(), barW, 5, 15),
		p.renderPressureRow(theme, "CFS Throt", p.gCFSThrot.Value(), barW, 10, 25),
		fmt.Sprintf(" %s %s", theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-10s", "Conditions")), condStatus),
	}

	nodeCount := snap.Summary.NodesCount
	nodeLbl := fmt.Sprintf("%d nodes", nodeCount)
	if nodeCount == 1 {
		nodeLbl = "1 node"
	}

	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:      "Kernel Pressure (PSI & CFS)",
		RightTitle: nodeLbl,
		Width:      w,
		Height:     h,
		Focused:    p.focus == focusPSI,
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
	innerW := max(16, w-2)
	innerH := max(2, h-2)

	cols := []bt.TableColumn{
		{Title: "ST", Width: 2, Priority: 0},
		{Title: "RESOURCE", Width: 16, FlexWeight: 2, Priority: 0},
		{Title: "NS", Width: 11, Priority: 1},
		{Title: "LOAD / ISSUE", Width: 16, AlignRight: true, Priority: 0},
	}

	rows := make([]bt.TableRow, 0, len(p.hotspots))
	for _, item := range p.hotspots {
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
			glyph = "◆"
			col = theme.Accent
		}

		nsCell := item.namespace
		if item.kind == hotspotNode {
			nsCell = "node"
		}

		rows = append(rows, bt.TableRow{
			Cells: []string{
				theme.StyleFG(col).Bold(item.severity >= 2).Render(glyph),
				theme.StyleFG(theme.Text).Render(item.name),
				theme.StyleFG(theme.Muted).Render(nsCell),
				theme.StyleFG(theme.Muted).Render(item.detail),
			},
		})
	}

	tbl := bt.RenderTable(theme, cols, rows, bt.TableOpts{
		Width:         innerW,
		Height:        innerH,
		Selected:      p.hotspotIdx,
		Focused:       p.focus == focusHotspots,
		SortCol:       -1,
		CompactHeader: true,
		EmptyText:     "No active hotspots",
	})

	rightTitle := ""
	if len(p.hotspots) > 0 {
		bodyH := max(1, innerH-1)
		start := p.hotspotScrollStart(bodyH)
		end := min(len(p.hotspots), start+bodyH)
		rightTitle = fmt.Sprintf("%d/%d", p.hotspotIdx+1, len(p.hotspots))
		if end < len(p.hotspots) {
			rightTitle += " ▼"
		} else if start > 0 {
			rightTitle += " ▲"
		}
	}

	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:      "Hotspots (Enter to inspect)",
		RightTitle: rightTitle,
		Width:      w,
		Height:     h,
		Focused:    p.focus == focusHotspots,
	}, tbl)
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
			cpuStr := fmt.Sprintf("%dm", pod.UsageCPUMillis)
			detail := fmt.Sprintf("%5s · %6s", cpuStr, format.Bytes(pod.UsageMemoryBytes))
			sev := 1
			if pod.CPUThrottledPct >= 15 {
				detail = fmt.Sprintf("%5s · %6s", cpuStr, fmt.Sprintf("%.0f%%thr", pod.CPUThrottledPct))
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
			detail := fmt.Sprintf("C:%3.0f%% · M:%3.0f%%", cpuPct, memPct)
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

func formatCompactRate(v float64) string {
	if v <= 0.05 {
		return "0"
	}
	if v < 10 {
		return fmt.Sprintf("%.1f", v)
	}
	return fmt.Sprintf("%.0f", v)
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
