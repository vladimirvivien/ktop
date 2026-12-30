package btui

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/vladimirvivien/ktop/config"
	"github.com/vladimirvivien/ktop/internal/format"
	"github.com/vladimirvivien/ktop/internal/history"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	"github.com/vladimirvivien/ktop/ui"
	"github.com/vladimirvivien/ktop/ui/bt"
)

// NodesPage implements [2] Nodes with a proportional 25% Summary / 75% Table layout,
// identity-based selection, column picker ('='), sort hotkeys, '/' filter, and '[x]' expand.
type NodesPage struct {
	table      *bt.TableModel
	expanded   bool
	lastSnap   *snapshot.Snapshot
	lastTheme  bt.Theme
	hasTheme   bool
	persistCol bool

	gReady bt.SmoothGauge
	gCPU   bt.SmoothGauge
	gMem   bt.SmoothGauge
}

func newNodeTableModel(showAll bool, visibleCols []string, sortCol string, sortAsc bool) *bt.TableModel {
	cols := []bt.ColumnDef{
		{ID: "NAME", Title: "NAME", Description: config.ColumnDescriptions["NAME"], Width: 18, FlexWeight: 2, Priority: 0, SortHotkey: "n", DefaultVisible: true},
		{ID: "STATUS", Title: "STATUS", Description: config.ColumnDescriptions["STATUS"], Width: 10, Priority: 0, SortHotkey: "s", DefaultVisible: true},
		{ID: "RST", Title: "RST", Description: config.ColumnDescriptions["RST"], Width: 5, AlignRight: true, Priority: 1, SortHotkey: "r", DefaultVisible: true},
		{ID: "PODS", Title: "PODS", Description: config.ColumnDescriptions["PODS"], Width: 6, AlignRight: true, Priority: 1, SortHotkey: "p", DefaultVisible: true},
		{ID: "TAINTS", Title: "TAINTS", Description: config.ColumnDescriptions["TAINTS"], Width: 6, AlignRight: true, Priority: 2, SortHotkey: "t", DefaultVisible: false},
		{ID: "PRESSURE", Title: "PRESSURE", Description: config.ColumnDescriptions["PRESSURE"], Width: 12, Priority: 2, DefaultVisible: false},
		{ID: "IP", Title: "IP", Description: config.ColumnDescriptions["IP"], Width: 14, Priority: 2, SortHotkey: "i", DefaultVisible: false},
		{ID: "VOLS", Title: "VOLS", Description: config.ColumnDescriptions["VOLS"], Width: 5, AlignRight: true, Priority: 2, SortHotkey: "v", DefaultVisible: false},
		{ID: "DISK", Title: "DISK", Description: config.ColumnDescriptions["DISK"], Width: 8, AlignRight: true, Priority: 1, SortHotkey: "d", DefaultVisible: true},
		{ID: "CPU", Title: "CPU", Description: config.ColumnDescriptions["CPU"], Width: 16, AlignRight: true, Priority: 0, SortHotkey: "c", DefaultVisible: true},
		{ID: "MEM", Title: "MEM", Description: config.ColumnDescriptions["MEM"], Width: 16, AlignRight: true, Priority: 0, SortHotkey: "m", DefaultVisible: true},
		{ID: "STALL", Title: "STALL", Description: config.ColumnDescriptions["STALL"], Width: 8, AlignRight: true, Priority: 1, DefaultVisible: false},
	}

	if sortCol == "" {
		sortCol = "NAME"
		sortAsc = true
	}
	tm := bt.NewTableModel(cols, sortCol, sortAsc)
	if showAll {
		tm.ShowAllColumns()
	} else if len(visibleCols) > 0 {
		tm.SetVisibleColumns(visibleCols)
	}
	return tm
}

// NewNodesPage constructs a NodesPage honoring CLI/config column and sort preferences.
func NewNodesPage(showAll bool, visibleCols []string, sortCol string, sortAsc bool, persist bool) *NodesPage {
	return &NodesPage{
		table:      newNodeTableModel(showAll, visibleCols, sortCol, sortAsc),
		persistCol: persist,
		gReady:     bt.NewSmoothGauge(),
		gCPU:       bt.NewSmoothGauge(),
		gMem:       bt.NewSmoothGauge(),
	}
}

func (p *NodesPage) ID() string         { return "nodes" }
func (p *NodesPage) Title() string      { return "Nodes" }
func (p *NodesPage) ShortTitle() string { return "Nod" }
func (p *NodesPage) Key() string        { return "2" }

func (p *NodesPage) IsEditing() bool { return p.table.IsEditing() }

func (p *NodesPage) HandleEscape() bool {
	if p.table.IsEditing() {
		p.table.HandleKey(tea.KeyPressMsg{Code: tea.KeyEsc})
		return true
	}
	if p.table.FilterQuery() != "" {
		p.table.SetFilter("")
		return true
	}
	if p.expanded {
		p.expanded = false
		return true
	}
	return false
}

func isMetricsDisabled(snap *snapshot.Snapshot) bool {
	if snap == nil {
		return false
	}
	if strings.EqualFold(snap.Cluster.MetricsSource, "none") {
		return true
	}
	return !snap.Summary.HasUsageCPU && !snap.Summary.HasUsageMemory &&
		snap.Summary.UsageCPUMillis == 0 && snap.Summary.UsageMemoryBytes == 0 &&
		snap.Cluster.MetricsSource != ""
}

func (p *NodesPage) ApplySnapshot(snap *snapshot.Snapshot, _ *history.Store, animate bool) {
	p.lastSnap = snap
	if snap == nil {
		return
	}
	s := snap.Summary
	p.gReady.SetTarget(safeRatio(float64(s.NodesReady), float64(s.NodesCount)), animate)
	if isMetricsDisabled(snap) || (!s.HasUsageCPU && s.UsageCPUMillis == 0) {
		p.gCPU.SetTarget(safeRatio(float64(s.RequestedCPUMillis), float64(s.AllocatableCPUMillis)), animate)
	} else {
		p.gCPU.SetTarget(safeRatio(float64(s.UsageCPUMillis), float64(s.AllocatableCPUMillis)), animate)
	}
	if isMetricsDisabled(snap) || (!s.HasUsageMemory && s.UsageMemoryBytes == 0) {
		p.gMem.SetTarget(safeRatio(float64(s.RequestedMemoryBytes), float64(s.AllocatableMemoryBytes)), animate)
	} else {
		p.gMem.SetTarget(safeRatio(float64(s.UsageMemoryBytes), float64(s.AllocatableMemoryBytes)), animate)
	}
	p.syncRows()
}

func (p *NodesPage) HasActiveAnimations() bool {
	return p.gReady.Active() || p.gCPU.Active() || p.gMem.Active()
}

func (p *NodesPage) StepAnimations() bool {
	a := p.gReady.Step()
	a = p.gCPU.Step() || a
	a = p.gMem.Step() || a
	return a
}

func (p *NodesPage) SnapAnimations() {
	p.gReady.Snap()
	p.gCPU.Snap()
	p.gMem.Snap()
}

func (p *NodesPage) HandleKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	prevSort, prevAsc := p.table.SortState()
	handled, action := p.table.HandleKey(msg)
	if !handled {
		return false, nil
	}
	newSort, newAsc := p.table.SortState()
	if newSort != prevSort || newAsc != prevAsc {
		p.syncRows()
	}
	return true, p.handleAction(action)
}

func (p *NodesPage) handleAction(action bt.TableAction) tea.Cmd {
	switch action {
	case bt.TableActionExpand:
		p.expanded = !p.expanded
	case bt.TableActionSelect:
		if item, ok := p.table.Selected(); ok {
			return func() tea.Msg {
				return OpenInspectorMsg{Target: InspectorTarget{Kind: InspectorNode, Name: item.Key}}
			}
		}
	case bt.TableActionYank:
		if item, ok := p.table.Selected(); ok {
			return copyAndToastCmd("node/"+item.Key, item.Key)
		}
	case bt.TableActionColumnsChanged:
		if p.persistCol {
			cols := p.table.VisibleColumnIDs()
			_ = config.SaveOverviewColumns(cols, nil)
		}
		return toastCmd(bt.ToastInfo, "Nodes Columns", "Updated visible node columns", 1500*time.Millisecond)
	}
	return nil
}

func (p *NodesPage) summaryHeight(bodyH int) int {
	if p.expanded || bodyH < 12 {
		return 0
	}
	return 5 // Exact 3 inner rows + 2 borders: zero wasted blank space
}

func (p *NodesPage) HandleMouseClick(x, y, bodyW, bodyH int) tea.Cmd {
	if p.table.IsPickerOpen() {
		return nil
	}
	sumH := p.summaryHeight(bodyH)
	if y < sumH {
		return nil
	}
	tableH := max(3, bodyH-sumH-2) // inside panel borders
	relY := y - sumH - 1
	action := p.table.HandleMouseClick(relY, tableH, false)
	return p.handleAction(action)
}

func (p *NodesPage) HandleMouseWheel(_, y, _, bodyH int, up bool) tea.Cmd {
	if p.table.IsPickerOpen() {
		return nil
	}
	if y >= p.summaryHeight(bodyH) {
		p.table.HandleMouseWheel(up)
	}
	return nil
}

func (p *NodesPage) RenderOverlay(theme bt.Theme, w, h int) string {
	if p.table.IsPickerOpen() {
		return p.table.RenderColumnPicker(theme, "Nodes", w, h)
	}
	return ""
}

func (p *NodesPage) KeyHints() []bt.KeyHint {
	if p.table.IsPickerOpen() {
		return []bt.KeyHint{
			{Key: "space", Label: "toggle"},
			{Key: "a/d", Label: "all/def"},
			{Key: "↵", Label: "apply"},
			{Key: "esc", Label: "close"},
		}
	}
	if p.table.IsEditing() {
		return []bt.KeyHint{
			{Key: "type", Label: "filter"},
			{Key: "↵", Label: "apply"},
			{Key: "esc", Label: "clear"},
		}
	}
	return []bt.KeyHint{
		{Key: "n/s/c/m", Label: "sort"},
		{Key: "/", Label: "filter"},
		{Key: "=", Label: "cols"},
		{Key: "x", Label: "expand"},
		{Key: "y", Label: "copy"},
		{Key: "↵", Label: "inspect"},
	}
}

func (p *NodesPage) View(theme bt.Theme, w, h int, snap *snapshot.Snapshot, _ *history.Store) string {
	if !p.hasTheme || p.lastTheme.Name != theme.Name || p.lastTheme.Monochrome != theme.Monochrome {
		p.lastTheme = theme
		p.hasTheme = true
		p.syncRows()
	}

	sumH := p.summaryHeight(h)
	listH := max(4, h-sumH)

	vis, total := p.table.Count()
	title := fmt.Sprintf("Nodes (%d)", total)
	if vis != total {
		title = fmt.Sprintf("Nodes (%d/%d)", vis, total)
	}
	if p.table.FilterQuery() != "" {
		title += fmt.Sprintf(" [/%s]", p.table.FilterQuery())
	}
	if p.expanded {
		title += " [expanded]"
	}

	sortCol, sortAsc := p.table.SortState()
	arrow := "▲"
	if !sortAsc {
		arrow = "▼"
	}
	footerLeft := ""
	if p.table.IsEditing() && !p.table.IsPickerOpen() {
		footerLeft = "filter: /" + p.table.FilterQuery() + "█"
	}
	listPanel := bt.RenderPanel(theme, bt.PanelOpts{
		Title:       title,
		RightTitle:  fmt.Sprintf("sort %s %s", sortCol, arrow),
		FooterLeft:  footerLeft,
		FooterRight: fmt.Sprintf("%d cols", len(p.table.VisibleColumnIDs())),
		Width:       w,
		Height:      listH,
		Focused:     true,
	}, p.table.View(theme, max(16, w-2), max(2, listH-2), true, false, "No nodes matching filter"))

	if sumH == 0 {
		return listPanel
	}
	sumPanel := p.renderSummary(theme, w, sumH, snap)
	return sumPanel + "\n" + listPanel
}

func (p *NodesPage) renderSummary(theme bt.Theme, w, h int, snap *snapshot.Snapshot) string {
	s := snap.Summary
	cordoned := 0
	pressured := 0
	for _, n := range snap.Nodes {
		if n.Unschedulable {
			cordoned++
		}
		if len(n.Pressures) > 0 {
			pressured++
		}
	}

	innerW := max(20, w-2)
	leftW := (innerW - 3) / 2
	rightW := innerW - 3 - leftW
	div := theme.StyleFG(theme.Border).Render(" │ ")
	if theme.Monochrome {
		div = " │ "
	}

	barW := clampInt(min(leftW, rightW)-28, 8, 16)
	readyPct := p.gReady.Value() * 100
	cpuPct := p.gCPU.Value() * 100
	memPct := p.gMem.Value() * 100

	readyGlyph, readyCol := "●", theme.OK
	switch {
	case s.NodesCount == 0:
		readyGlyph, readyCol = "○", theme.Muted
	case s.NodesReady == 0:
		readyGlyph, readyCol = "✕", theme.Crit
	case s.NodesReady < s.NodesCount || pressured > 0:
		readyGlyph, readyCol = "▲", theme.Warn
	}

	cordonStr := theme.StyleFG(theme.OK).Render("0")
	if cordoned > 0 {
		cordonStr = theme.StyleFG(theme.Warn).Bold(true).Render(fmt.Sprintf("%d", cordoned))
	}
	pressStr := theme.StyleFG(theme.OK).Render("0")
	if pressured > 0 {
		pressStr = theme.StyleFG(theme.Crit).Bold(true).Render(fmt.Sprintf("%d", pressured))
	}

	left := []string{
		fmt.Sprintf(" %s %s %s %s",
			theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-9s", "Ready")),
			theme.StyleFG(readyCol).Bold(true).Render(readyGlyph),
			theme.StyleFG(theme.Text).Bold(true).Render(fmt.Sprintf("%d/%d", s.NodesReady, s.NodesCount)),
			theme.StyleFG(readyCol).Render(fmt.Sprintf("(%.0f%%)", readyPct))),
		fmt.Sprintf(" %s %s · %s %s · %s %d",
			theme.StyleFG(theme.Muted).Render("Cordoned"), cordonStr,
			theme.StyleFG(theme.Muted).Render("Pressured"), pressStr,
			theme.StyleFG(theme.Muted).Render("Pods"), s.PodsAvailable),
		fmt.Sprintf(" %s CPU %.1f%% · MEM %.1f%% · IO %.1f%% · %d Images",
			theme.StyleFG(theme.Muted).Render("Avg PSI"),
			s.AvgNodeCPUStallPct, s.AvgNodeMemStallPct, s.AvgNodeIOStallPct, s.ImagesCount),
	}

	reqOnly := isMetricsDisabled(snap)
	useReqCPU := reqOnly || (!s.HasUsageCPU && s.UsageCPUMillis == 0)
	useReqMem := reqOnly || (!s.HasUsageMemory && s.UsageMemoryBytes == 0)

	cpuLine := fmt.Sprintf(" %s %s %s %s",
		theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-7s", "CPU")),
		theme.StyleFG(theme.Text).Render(fmt.Sprintf("%-11s", format.Cores(s.UsageCPUMillis)+"/"+format.Cores(s.AllocatableCPUMillis)+"c")),
		bt.RenderMeter(theme, p.gCPU.Value(), barW, true, nil),
		theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%3.0f%%", cpuPct)))
	if useReqCPU {
		reqCPURatio := safeRatio(float64(s.RequestedCPUMillis), float64(s.AllocatableCPUMillis))
		cpuLine = fmt.Sprintf(" %s %s %s %s",
			theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-7s", "CPU Req")),
			theme.StyleFG(theme.Text).Render(fmt.Sprintf("%-11s", format.Cores(s.RequestedCPUMillis)+"/"+format.Cores(s.AllocatableCPUMillis)+"c")),
			bt.RenderMeter(theme, reqCPURatio, barW, true, nil),
			theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%3.0f%%", reqCPURatio*100)))
	}

	memLine := fmt.Sprintf(" %s %s %s %s",
		theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-7s", "MEM")),
		theme.StyleFG(theme.Text).Render(fmt.Sprintf("%-11s", format.Bytes(s.UsageMemoryBytes)+"/"+format.Bytes(s.AllocatableMemoryBytes))),
		bt.RenderMeter(theme, p.gMem.Value(), barW, true, nil),
		theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%3.0f%%", memPct)))
	if useReqMem {
		reqMemRatio := safeRatio(float64(s.RequestedMemoryBytes), float64(s.AllocatableMemoryBytes))
		memLine = fmt.Sprintf(" %s %s %s %s",
			theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-7s", "MEM Req")),
			theme.StyleFG(theme.Text).Render(fmt.Sprintf("%-11s", format.Bytes(s.RequestedMemoryBytes)+"/"+format.Bytes(s.AllocatableMemoryBytes))),
			bt.RenderMeter(theme, reqMemRatio, barW, true, nil),
			theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%3.0f%%", reqMemRatio*100)))
	}

	thirdRight := fmt.Sprintf(" %s CPU %sc · MEM %s · %d Volumes",
		theme.StyleFG(theme.Muted).Render("Requested"),
		format.Cores(s.RequestedCPUMillis), format.Bytes(s.RequestedMemoryBytes), s.VolumesInUse)
	if useReqCPU && useReqMem {
		thirdRight = fmt.Sprintf(" %s none (showing requested allocation) · %d Volumes",
			theme.StyleFG(theme.Muted).Render("Metrics"), s.VolumesInUse)
	}

	right := []string{
		cpuLine,
		memLine,
		thirdRight,
	}

	lines := make([]string, len(left))
	for i := range left {
		lines[i] = bt.FitLine(left[i], leftW) + div + bt.FitLine(right[i], rightW)
	}

	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:  "Nodes Summary",
		Width:  w,
		Height: h,
	}, strings.Join(lines, "\n"))
}

func (p *NodesPage) syncRows() {
	if p.lastSnap == nil {
		return
	}
	theme := p.lastTheme
	if !p.hasTheme {
		theme = bt.ResolveTheme(bt.ThemeDark, true)
	}
	populateNodeTable(p.table, p.lastSnap, theme)
}

func populateNodeTable(tm *bt.TableModel, snap *snapshot.Snapshot, theme bt.Theme) {
	if snap == nil {
		tm.SetItems(nil)
		return
	}

	reqOnly := isMetricsDisabled(snap)
	if reqOnly {
		tm.SetColumnTitle("CPU", "CPU(REQ)")
		tm.SetColumnTitle("MEM", "MEM(REQ)")
	} else {
		tm.SetColumnTitle("CPU", "CPU")
		tm.SetColumnTitle("MEM", "MEM")
	}

	nodes := make([]snapshot.NodeData, len(snap.Nodes))
	copy(nodes, snap.Nodes)

	sortCol, sortAsc := tm.SortState()
	sort.SliceStable(nodes, func(i, j int) bool {
		a, b := nodes[i], nodes[j]
		var less bool
		switch sortCol {
		case "STATUS":
			less = a.Status < b.Status
		case "RST":
			less = a.Restarts < b.Restarts
		case "PODS":
			less = a.PodsCount < b.PodsCount
		case "TAINTS":
			less = a.TaintCount < b.TaintCount
		case "PRESSURE":
			less = len(a.Pressures) < len(b.Pressures)
		case "IP":
			less = a.InternalIP < b.InternalIP
		case "VOLS":
			less = a.VolumesInUse < b.VolumesInUse
		case "DISK":
			less = a.AllocatableStorageBytes < b.AllocatableStorageBytes
		case "CPU":
			if reqOnly {
				less = a.RequestedCPUMillis < b.RequestedCPUMillis
			} else {
				less = a.UsageCPUMillis < b.UsageCPUMillis
			}
		case "MEM":
			if reqOnly {
				less = a.RequestedMemoryBytes < b.RequestedMemoryBytes
			} else {
				less = a.UsageMemoryBytes < b.UsageMemoryBytes
			}
		case "STALL":
			less = maxPSIPct(a.PSI) < maxPSIPct(b.PSI)
		default:
			less = a.Name < b.Name
		}
		if sortAsc {
			return less
		}
		return !less
	})

	items := make([]bt.TableItem, len(nodes))
	for i, n := range nodes {
		cpuRatio := safeRatio(float64(n.UsageCPUMillis), float64(n.AllocatableCPUMillis))
		memRatio := safeRatio(float64(n.UsageMemoryBytes), float64(n.AllocatableMemoryBytes))
		reqCPURatio := safeRatio(float64(n.RequestedCPUMillis), float64(n.AllocatableCPUMillis))
		reqMemRatio := safeRatio(float64(n.RequestedMemoryBytes), float64(n.AllocatableMemoryBytes))

		nameCell := theme.StyleFG(theme.Text).Render(n.Name)
		if n.Unschedulable {
			nameCell = theme.StyleFG(theme.Muted).Render(n.Name + " (cordon)")
		}

		statusCell := theme.StyleFG(theme.OK).Render("● " + n.Status)
		if !strings.EqualFold(n.Status, "Ready") {
			statusCell = theme.StyleFG(theme.Crit).Bold(true).Render("✕ " + n.Status)
		} else if n.Unschedulable {
			statusCell = theme.StyleFG(theme.Warn).Render("○ Cordon")
		}

		pressCell := theme.StyleFG(theme.OK).Render("none")
		if len(n.Pressures) > 0 {
			pressCell = theme.StyleFG(theme.Crit).Bold(true).Render(strings.Join(n.Pressures, ","))
		}

		var cpuCell string
		if !reqOnly && (n.HasUsageCPU || n.UsageCPUMillis > 0) {
			cpuCell = bt.RenderMeter(theme, cpuRatio, 6, true, nil) + " " + fmt.Sprintf("%3.0f%%", cpuRatio*100)
		} else {
			cpuCell = bt.RenderMeter(theme, reqCPURatio, 6, true, nil) + " " + fmt.Sprintf("%3.0f%%", reqCPURatio*100)
		}
		var memCell string
		if !reqOnly && (n.HasUsageMemory || n.UsageMemoryBytes > 0) {
			memCell = bt.RenderMeter(theme, memRatio, 6, true, nil) + " " + fmt.Sprintf("%3.0f%%", memRatio*100)
		} else {
			memCell = bt.RenderMeter(theme, reqMemRatio, 6, true, nil) + " " + fmt.Sprintf("%3.0f%%", reqMemRatio*100)
		}

		stallVal := maxPSIPct(n.PSI)
		stallCell := theme.StyleFG(theme.Muted).Render("0%")
		if stallVal >= 0.1 {
			col := theme.OK
			if stallVal >= 15 {
				col = theme.Crit
			} else if stallVal >= 5 {
				col = theme.Warn
			}
			stallCell = theme.StyleFG(col).Render(fmt.Sprintf("%.1f%%", stallVal))
		}

		items[i] = bt.TableItem{
			Key:      n.Name,
			CopyText: n.Name,
			SearchText: strings.ToLower(strings.Join([]string{
				n.Name, n.Status, n.InternalIP, strings.Join(n.Roles, " "), strings.Join(n.Pressures, " "),
			}, " ")),
			Cells: map[string]string{
				"NAME":     nameCell,
				"STATUS":   statusCell,
				"RST":      fmt.Sprintf("%d", n.Restarts),
				"PODS":     fmt.Sprintf("%d", n.PodsCount),
				"TAINTS":   fmt.Sprintf("%d", n.TaintCount),
				"PRESSURE": pressCell,
				"IP":       emptyDash(n.InternalIP),
				"VOLS":     fmt.Sprintf("%d", n.VolumesInUse),
				"DISK":     format.Bytes(n.AllocatableStorageBytes),
				"CPU":      cpuCell,
				"MEM":      memCell,
				"STALL":    stallCell,
			},
		}
	}
	tm.SetItems(items)
}

func maxPSIPct(p snapshot.PSIData) float64 {
	return math.Max(p.CPUStallPct, math.Max(p.MemStallPct, p.IOStallPct))
}

func toastCmd(level bt.ToastLevel, title, msg string, ttl time.Duration) tea.Cmd {
	return func() tea.Msg {
		return ToastMsg{
			Opts: bt.ToastOpts{Level: level, Title: title, Message: msg},
			TTL:  ttl,
		}
	}
}

func copyAndToastCmd(label, text string) tea.Cmd {
	return func() tea.Msg {
		if err := ui.CopyToClipboard(text); err != nil {
			return ToastMsg{
				Opts: bt.ToastOpts{Level: bt.ToastWarning, Title: "Clipboard", Message: "Copy unavailable (" + label + ")", Hint: "Press Esc or Enter to dismiss"},
				TTL:  0,
			}
		}
		return ToastMsg{
			Opts: bt.ToastOpts{Level: bt.ToastSuccess, Title: "Copied", Message: label},
			TTL:  1500 * time.Millisecond,
		}
	}
}
