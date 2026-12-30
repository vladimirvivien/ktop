package btui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/vladimirvivien/ktop/config"
	"github.com/vladimirvivien/ktop/internal/format"
	"github.com/vladimirvivien/ktop/internal/history"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	"github.com/vladimirvivien/ktop/ui/bt"
)

// PodsPage implements [3] Pods with a proportional 25% Summary / 75% Table layout,
// identity-based selection, column picker ('='), sort hotkeys, '/' filter, and '[x]' expand.
type PodsPage struct {
	table      *bt.TableModel
	expanded   bool
	lastSnap   *snapshot.Snapshot
	lastTheme  bt.Theme
	hasTheme   bool
	persistCol bool
	namespace  string

	gRunning bt.SmoothGauge
	gCPU     bt.SmoothGauge
	gMem     bt.SmoothGauge
}

func newPodTableModel(showAll bool, visibleCols []string, sortCol string, sortAsc bool) *bt.TableModel {
	cols := []bt.ColumnDef{
		{ID: "NAMESPACE", Title: "NAMESPACE", Description: config.ColumnDescriptions["NAMESPACE"], Width: 13, Priority: 0, SortHotkey: "n", DefaultVisible: true},
		{ID: "POD", Title: "POD", Description: config.ColumnDescriptions["POD"], Width: 24, FlexWeight: 2, Priority: 0, SortHotkey: "p", DefaultVisible: true},
		{ID: "READY", Title: "READY", Description: config.ColumnDescriptions["READY"], Width: 6, AlignRight: true, Priority: 1, DefaultVisible: true},
		{ID: "STATUS", Title: "STATUS", Description: "Pod phase or waiting reason", Width: 14, Priority: 0, SortHotkey: "s", DefaultVisible: true},
		{ID: "RST", Title: "RST", Description: "Container restart count", Width: 5, AlignRight: true, Priority: 1, SortHotkey: "r", DefaultVisible: true},
		{ID: "AGE", Title: "AGE", Description: config.ColumnDescriptions["AGE"], Width: 6, AlignRight: true, Priority: 1, SortHotkey: "a", DefaultVisible: true},
		{ID: "VOLS", Title: "VOLS", Description: "Mounted volumes count", Width: 5, AlignRight: true, Priority: 2, DefaultVisible: false},
		{ID: "IP", Title: "IP", Description: "Pod IP address", Width: 14, Priority: 2, DefaultVisible: false},
		{ID: "NODE", Title: "NODE", Description: config.ColumnDescriptions["NODE"], Width: 15, Priority: 2, DefaultVisible: false},
		{ID: "CPU", Title: "CPU", Description: "Live pod CPU usage", Width: 8, AlignRight: true, Priority: 0, SortHotkey: "c", DefaultVisible: true},
		{ID: "MEMORY", Title: "MEM", Description: config.ColumnDescriptions["MEMORY"], Width: 9, AlignRight: true, Priority: 0, SortHotkey: "m", DefaultVisible: true},
		{ID: "STALL", Title: "STALL", Description: "Pod PSI stall percentage", Width: 7, AlignRight: true, Priority: 2, DefaultVisible: false},
		{ID: "THROTTLE", Title: "THROT", Description: config.ColumnDescriptions["THROTTLE"], Width: 7, AlignRight: true, Priority: 2, DefaultVisible: false},
	}

	if sortCol == "" {
		sortCol = "POD"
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

// NewPodsPage constructs a PodsPage honoring CLI/config column and sort preferences.
func NewPodsPage(showAll bool, visibleCols []string, sortCol string, sortAsc bool, persist bool) *PodsPage {
	return &PodsPage{
		table:      newPodTableModel(showAll, visibleCols, sortCol, sortAsc),
		persistCol: persist,
		gRunning:   bt.NewSmoothGauge(),
		gCPU:       bt.NewSmoothGauge(),
		gMem:       bt.NewSmoothGauge(),
	}
}

func (p *PodsPage) ID() string         { return "pods" }
func (p *PodsPage) Title() string      { return "Pods" }
func (p *PodsPage) ShortTitle() string { return "Pod" }
func (p *PodsPage) Key() string        { return "3" }

func (p *PodsPage) IsEditing() bool { return p.table.IsEditing() }

// SetNamespace scopes displayed pods to ns ("" or "all" shows all namespaces).
func (p *PodsPage) SetNamespace(ns string) {
	p.namespace = ns
	p.syncRows()
}

func (p *PodsPage) HandleEscape() bool {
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

func (p *PodsPage) ApplySnapshot(snap *snapshot.Snapshot, _ *history.Store, animate bool) {
	p.lastSnap = snap
	if snap == nil {
		return
	}
	s := snap.Summary
	p.gRunning.SetTarget(safeRatio(float64(s.PodsRunning), float64(max(s.PodsAvailable, len(snap.Pods)))), animate)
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

func (p *PodsPage) HasActiveAnimations() bool {
	return p.gRunning.Active() || p.gCPU.Active() || p.gMem.Active()
}

func (p *PodsPage) StepAnimations() bool {
	a := p.gRunning.Step()
	a = p.gCPU.Step() || a
	a = p.gMem.Step() || a
	return a
}

func (p *PodsPage) SnapAnimations() {
	p.gRunning.Snap()
	p.gCPU.Snap()
	p.gMem.Snap()
}

func (p *PodsPage) HandleKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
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

func (p *PodsPage) handleAction(action bt.TableAction) tea.Cmd {
	switch action {
	case bt.TableActionExpand:
		p.expanded = !p.expanded
	case bt.TableActionSelect:
		if item, ok := p.table.Selected(); ok {
			ns, name, _ := strings.Cut(item.Key, "/")
			return func() tea.Msg {
				return OpenInspectorMsg{Target: InspectorTarget{Kind: InspectorPod, Namespace: ns, Name: name}}
			}
		}
	case bt.TableActionYank:
		if item, ok := p.table.Selected(); ok {
			return copyAndToastCmd("pod/"+item.Key, item.Key)
		}
	case bt.TableActionColumnsChanged:
		if p.persistCol {
			cols := p.table.VisibleColumnIDs()
			_ = config.SaveOverviewColumns(nil, cols)
		}
		return toastCmd(bt.ToastInfo, "Pods Columns", "Updated visible pod columns", 1500*time.Millisecond)
	}
	return nil
}

func (p *PodsPage) summaryHeight(bodyH int) int {
	if p.expanded || bodyH < 12 {
		return 0
	}
	return 5 // Exact 3 inner rows + 2 borders: zero wasted blank space
}

func (p *PodsPage) HandleMouseClick(_, y, _, bodyH int) tea.Cmd {
	if p.table.IsPickerOpen() {
		return nil
	}
	sumH := p.summaryHeight(bodyH)
	if y < sumH {
		return nil
	}
	tableH := max(3, bodyH-sumH-2)
	relY := y - sumH - 1
	action := p.table.HandleMouseClick(relY, tableH, false)
	return p.handleAction(action)
}

func (p *PodsPage) HandleMouseWheel(_, y, _, bodyH int, up bool) tea.Cmd {
	if p.table.IsPickerOpen() {
		return nil
	}
	if y >= p.summaryHeight(bodyH) {
		p.table.HandleMouseWheel(up)
	}
	return nil
}

func (p *PodsPage) RenderOverlay(theme bt.Theme, w, h int) string {
	if p.table.IsPickerOpen() {
		return p.table.RenderColumnPicker(theme, "Pods", w, h)
	}
	return ""
}

func (p *PodsPage) KeyHints() []bt.KeyHint {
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
		{Key: "n/p/s/r/c/m", Label: "sort"},
		{Key: "/", Label: "filter"},
		{Key: "=", Label: "cols"},
		{Key: "x", Label: "expand"},
		{Key: "y", Label: "copy"},
		{Key: "↵", Label: "inspect"},
	}
}

func (p *PodsPage) View(theme bt.Theme, w, h int, snap *snapshot.Snapshot, _ *history.Store) string {
	if !p.hasTheme || p.lastTheme.Name != theme.Name || p.lastTheme.Monochrome != theme.Monochrome {
		p.lastTheme = theme
		p.hasTheme = true
		p.syncRows()
	}

	sumH := p.summaryHeight(h)
	listH := max(4, h-sumH)

	vis, total := p.table.Count()
	title := fmt.Sprintf("Pods (%d)", total)
	if vis != total {
		title = fmt.Sprintf("Pods (%d/%d)", vis, total)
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
	}, p.table.View(theme, max(16, w-2), max(2, listH-2), true, false, "No pods matching filter"))

	if sumH == 0 {
		return listPanel
	}
	return p.renderSummary(theme, w, sumH, snap) + "\n" + listPanel
}

func (p *PodsPage) renderSummary(theme bt.Theme, w, h int, snap *snapshot.Snapshot) string {
	s := snap.Summary
	var scopedTotal, running, pending, failed, crashLoop, throttled, restarts, containers, probeFails int
	for _, pod := range snap.Pods {
		if !matchesNamespace(p.namespace, pod.Namespace) {
			continue
		}
		scopedTotal++
		restarts += pod.Restarts
		containers += pod.TotalContainers
		if len(pod.FailingProbes) > 0 {
			probeFails++
		}
		switch pod.Status {
		case "Running":
			running++
		case "Pending", "ContainerCreating", "PodInitializing":
			pending++
		case "CrashLoopBackOff":
			crashLoop++
		default:
			if isUnhealthyPodStatus(pod.Status) {
				failed++
			}
		}
		if pod.CPUThrottledPct >= 10 {
			throttled++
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
	runGlyph, runCol := "●", theme.OK
	switch {
	case scopedTotal == 0:
		runGlyph, runCol = "○", theme.Muted
	case failed+crashLoop > 0 || s.OOMKillCount > 0:
		runGlyph, runCol = "✕", theme.Crit
	case running < scopedTotal || pending > 0 || probeFails > 0:
		runGlyph, runCol = "▲", theme.Warn
	}
	runPct := safeRatio(float64(running), float64(scopedTotal)) * 100

	failText := theme.StyleFG(theme.OK).Render("0")
	if failed+crashLoop > 0 {
		failText = theme.StyleFG(theme.Crit).Bold(true).Render(fmt.Sprintf("%d", failed+crashLoop))
	}
	oomText := theme.StyleFG(theme.OK).Render("0")
	if s.OOMKillCount > 0 {
		oomText = theme.StyleFG(theme.Crit).Bold(true).Render(fmt.Sprintf("%d", s.OOMKillCount))
	}
	rstStyle := theme.StyleFG(theme.Muted)
	if restarts >= 10 {
		rstStyle = theme.StyleFG(theme.Crit).Bold(true)
	} else if restarts > 0 {
		rstStyle = theme.StyleFG(theme.Warn)
	}

	left := []string{
		fmt.Sprintf(" %s %s %s %s · %s %d",
			theme.StyleFG(theme.Muted).Render("Running"),
			theme.StyleFG(runCol).Bold(true).Render(runGlyph),
			theme.StyleFG(theme.Text).Bold(true).Render(fmt.Sprintf("%d/%d", running, scopedTotal)),
			theme.StyleFG(runCol).Render(fmt.Sprintf("(%.0f%%)", runPct)),
			theme.StyleFG(theme.Muted).Render("Pending"), pending),
		fmt.Sprintf(" %s %s · %s %s · %s %s",
			theme.StyleFG(theme.Muted).Render("Failed"), failText,
			theme.StyleFG(theme.Muted).Render("OOMs"), oomText,
			theme.StyleFG(theme.Muted).Render("Restarts"), rstStyle.Render(fmt.Sprintf("%d", restarts))),
		fmt.Sprintf(" %s %d · %s %d · %s %d",
			theme.StyleFG(theme.Muted).Render("Throttled ≥10%"), throttled,
			theme.StyleFG(theme.Muted).Render("ProbeFail"), probeFails,
			theme.StyleFG(theme.Muted).Render("Containers"), containers),
	}

	reqOnly := isMetricsDisabled(snap)
	useReqCPU := reqOnly || (!s.HasUsageCPU && s.UsageCPUMillis == 0)
	useReqMem := reqOnly || (!s.HasUsageMemory && s.UsageMemoryBytes == 0)

	cpuLine := fmt.Sprintf(" %s %s %s %s",
		theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-7s", "CPU")),
		theme.StyleFG(theme.Text).Render(fmt.Sprintf("%-11s", format.Cores(s.UsageCPUMillis)+"/"+format.Cores(s.RequestedCPUMillis)+"c")),
		bt.RenderMeter(theme, p.gCPU.Value(), barW, true, nil),
		theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%3.0f%%", p.gCPU.Value()*100)))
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
		theme.StyleFG(theme.Text).Render(fmt.Sprintf("%-11s", format.Bytes(s.UsageMemoryBytes)+"/"+format.Bytes(s.RequestedMemoryBytes))),
		bt.RenderMeter(theme, p.gMem.Value(), barW, true, nil),
		theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%3.0f%%", p.gMem.Value()*100)))
	if useReqMem {
		reqMemRatio := safeRatio(float64(s.RequestedMemoryBytes), float64(s.AllocatableMemoryBytes))
		memLine = fmt.Sprintf(" %s %s %s %s",
			theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-7s", "MEM Req")),
			theme.StyleFG(theme.Text).Render(fmt.Sprintf("%-11s", format.Bytes(s.RequestedMemoryBytes)+"/"+format.Bytes(s.AllocatableMemoryBytes))),
			bt.RenderMeter(theme, reqMemRatio, barW, true, nil),
			theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%3.0f%%", reqMemRatio*100)))
	}
	scopeLabel := fmt.Sprintf("%d namespaces", s.Namespaces)
	if p.namespace != "" && p.namespace != "all" {
		scopeLabel = "namespace " + p.namespace
	}
	metricsLabel := emptyDash(snap.Cluster.MetricsSource)
	if useReqCPU && useReqMem {
		metricsLabel = "none (requests)"
	}

	right := []string{
		cpuLine,
		memLine,
		fmt.Sprintf(" %s %s · %s %s",
			theme.StyleFG(theme.Muted).Render("Scope"), scopeLabel,
			theme.StyleFG(theme.Muted).Render("Metrics"), metricsLabel),
	}

	lines := make([]string, len(left))
	for i := range left {
		lines[i] = bt.FitLine(left[i], leftW) + div + bt.FitLine(right[i], rightW)
	}

	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:  "Pods Summary",
		Width:  w,
		Height: h,
	}, strings.Join(lines, "\n"))
}

func (p *PodsPage) syncRows() {
	if p.lastSnap == nil {
		return
	}
	theme := p.lastTheme
	if !p.hasTheme {
		theme = bt.ResolveTheme(bt.ThemeDark, true)
	}
	populatePodTable(p.table, p.lastSnap, p.namespace, theme)
}

func populatePodTable(tm *bt.TableModel, snap *snapshot.Snapshot, namespace string, theme bt.Theme) {
	if snap == nil {
		tm.SetItems(nil)
		return
	}

	reqOnly := isMetricsDisabled(snap)
	if reqOnly {
		tm.SetColumnTitle("CPU", "CPU(REQ)")
		tm.SetColumnTitle("MEMORY", "MEM(REQ)")
	} else {
		tm.SetColumnTitle("CPU", "CPU")
		tm.SetColumnTitle("MEMORY", "MEM")
	}

	nsFilter := strings.TrimSpace(namespace)
	if strings.EqualFold(nsFilter, "all") {
		nsFilter = ""
	}

	pods := make([]snapshot.PodData, 0, len(snap.Pods))
	for _, pod := range snap.Pods {
		if nsFilter != "" && pod.Namespace != nsFilter {
			continue
		}
		pods = append(pods, pod)
	}

	sortCol, sortAsc := tm.SortState()
	sort.SliceStable(pods, func(i, j int) bool {
		a, b := pods[i], pods[j]
		var less bool
		switch sortCol {
		case "NAMESPACE":
			if a.Namespace != b.Namespace {
				less = a.Namespace < b.Namespace
			} else {
				less = a.Name < b.Name
			}
		case "STATUS":
			less = a.Status < b.Status
		case "RST":
			less = a.Restarts < b.Restarts
		case "AGE":
			less = a.CreationTime.After(b.CreationTime)
		case "NODE":
			less = a.Node < b.Node
		case "CPU":
			if reqOnly {
				less = a.RequestedCPUMillis < b.RequestedCPUMillis
			} else {
				less = a.UsageCPUMillis < b.UsageCPUMillis
			}
		case "MEMORY":
			if reqOnly {
				less = a.RequestedMemoryBytes < b.RequestedMemoryBytes
			} else {
				less = a.UsageMemoryBytes < b.UsageMemoryBytes
			}
		case "STALL":
			less = maxPSIPct(a.PSI) < maxPSIPct(b.PSI)
		case "THROTTLE":
			less = a.CPUThrottledPct < b.CPUThrottledPct
		default:
			less = a.Name < b.Name
		}
		if sortAsc {
			return less
		}
		return !less
	})

	items := make([]bt.TableItem, len(pods))
	for i, pod := range pods {
		stCol := theme.OK
		stGlyph := "● "
		if isUnhealthyPodStatus(pod.Status) {
			stCol = theme.Crit
			stGlyph = "✕ "
		} else if pod.Status != "Running" && pod.Status != "Succeeded" && pod.Status != "Completed" {
			stCol = theme.Warn
			stGlyph = "▲ "
		}

		rstCell := fmt.Sprintf("%d", pod.Restarts)
		if pod.Restarts >= 5 {
			rstCell = theme.StyleFG(theme.Crit).Bold(true).Render(rstCell)
		} else if pod.Restarts > 0 {
			rstCell = theme.StyleFG(theme.Warn).Render(rstCell)
		}

		throtCell := theme.StyleFG(theme.Muted).Render("·")
		if pod.CPUThrottledPct >= 0.1 {
			col := theme.OK
			if pod.CPUThrottledPct >= 25 {
				col = theme.Crit
			} else if pod.CPUThrottledPct >= 10 {
				col = theme.Warn
			}
			throtCell = theme.StyleFG(col).Render(fmt.Sprintf("%.1f%%", pod.CPUThrottledPct))
		}

		stallVal := maxPSIPct(pod.PSI)
		stallCell := theme.StyleFG(theme.Muted).Render("·")
		if stallVal >= 0.1 {
			stallCell = theme.StyleFG(theme.Warn).Render(fmt.Sprintf("%.1f%%", stallVal))
		}

		cpuCell := fmt.Sprintf("%dm", pod.UsageCPUMillis)
		memCell := format.Bytes(pod.UsageMemoryBytes)
		if reqOnly {
			if pod.RequestedCPUMillis > 0 {
				cpuCell = fmt.Sprintf("%dm", pod.RequestedCPUMillis)
			} else {
				cpuCell = theme.StyleFG(theme.Muted).Render("—")
			}
			if pod.RequestedMemoryBytes > 0 {
				memCell = format.Bytes(pod.RequestedMemoryBytes)
			} else {
				memCell = theme.StyleFG(theme.Muted).Render("—")
			}
		}

		key := pod.Namespace + "/" + pod.Name
		items[i] = bt.TableItem{
			Key:      key,
			CopyText: key,
			SearchText: strings.ToLower(strings.Join([]string{
				pod.Namespace, pod.Name, pod.Status, pod.Node, pod.IP,
			}, " ")),
			Cells: map[string]string{
				"NAMESPACE": theme.StyleFG(theme.Muted).Render(pod.Namespace),
				"POD":       theme.StyleFG(theme.Text).Render(pod.Name),
				"READY":     fmt.Sprintf("%d/%d", pod.ReadyContainers, pod.TotalContainers),
				"STATUS":    theme.StyleFG(stCol).Render(stGlyph + pod.Status),
				"RST":       rstCell,
				"AGE":       emptyDash(pod.TimeSince),
				"VOLS":      fmt.Sprintf("%d", pod.Volumes),
				"IP":        emptyDash(pod.IP),
				"NODE":      emptyDash(pod.Node),
				"CPU":       cpuCell,
				"MEMORY":    memCell,
				"STALL":     stallCell,
				"THROTTLE":  throtCell,
			},
		}
	}
	tm.SetItems(items)
}
