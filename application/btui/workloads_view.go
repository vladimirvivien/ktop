package btui

import (
	"fmt"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/vladimirvivien/ktop/internal/format"
	"github.com/vladimirvivien/ktop/internal/history"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	"github.com/vladimirvivien/ktop/ui/bt"
)

type workloadPane int

const (
	wlDeployments workloadPane = iota
	wlStatefulSets
	wlDaemonSets
	wlJobs
	wlPaneCount
)

// WorkloadsPage implements [4] Workloads as a 1-line summary bar + 2x2 interactive
// grid (Deployments, StatefulSets, DaemonSets, Jobs) with live CPU/MEM, KSM badges,
// '/' filter per panel, 'y' copy, '[x]' per-table expand, and Workload Inspector drill-down.
type WorkloadsPage struct {
	tables    [wlPaneCount]*bt.TableModel
	focus     workloadPane
	expanded  bool
	namespace string
	lastSnap  *snapshot.Snapshot
	lastTheme bt.Theme
	hasTheme  bool
}

// NewWorkloadsPage constructs a WorkloadsPage with 4 configured TableModels.
func NewWorkloadsPage() *WorkloadsPage {
	commonCols := func(hasMetrics bool) []bt.ColumnDef {
		cols := []bt.ColumnDef{
			{ID: "NS", Title: "NS", Width: 11, Priority: 1, SortHotkey: "n", DefaultVisible: true},
			{ID: "NAME", Title: "NAME", Width: 18, FlexWeight: 2, Priority: 0, DefaultVisible: true},
			{ID: "READY", Title: "READY", Width: 7, AlignRight: true, Priority: 0, DefaultVisible: true},
		}
		if hasMetrics {
			cols = append(cols,
				bt.ColumnDef{ID: "CPU", Title: "CPU", Width: 7, AlignRight: true, Priority: 1, SortHotkey: "c", DefaultVisible: true},
				bt.ColumnDef{ID: "MEM", Title: "MEM", Width: 8, AlignRight: true, Priority: 1, SortHotkey: "m", DefaultVisible: true},
			)
		}
		cols = append(cols,
			bt.ColumnDef{ID: "AGE", Title: "AGE", Width: 5, AlignRight: true, Priority: 2, SortHotkey: "a", DefaultVisible: true},
			bt.ColumnDef{ID: "STATUS", Title: "STATUS", Width: 11, Priority: 0, SortHotkey: "s", DefaultVisible: true},
		)
		return cols
	}

	jobCols := []bt.ColumnDef{
		{ID: "NS", Title: "NS", Width: 11, Priority: 1, SortHotkey: "n", DefaultVisible: true},
		{ID: "NAME", Title: "NAME", Width: 18, FlexWeight: 2, Priority: 0, DefaultVisible: true},
		{ID: "COMP", Title: "COMP", Width: 7, AlignRight: true, Priority: 0, DefaultVisible: true},
		{ID: "ACTIVE", Title: "ACT", Width: 4, AlignRight: true, Priority: 1, DefaultVisible: true},
		{ID: "AGE", Title: "AGE", Width: 5, AlignRight: true, Priority: 2, SortHotkey: "a", DefaultVisible: true},
		{ID: "STATUS", Title: "STATUS", Width: 11, Priority: 0, SortHotkey: "s", DefaultVisible: true},
	}

	return &WorkloadsPage{
		tables: [wlPaneCount]*bt.TableModel{
			bt.NewTableModel(commonCols(true), "NAME", true),
			bt.NewTableModel(commonCols(true), "NAME", true),
			bt.NewTableModel(commonCols(true), "NAME", true),
			bt.NewTableModel(jobCols, "NAME", true),
		},
		focus: wlDeployments,
	}
}

func (p *WorkloadsPage) ID() string         { return "workloads" }
func (p *WorkloadsPage) Title() string      { return "Workloads" }
func (p *WorkloadsPage) ShortTitle() string { return "Wrk" }
func (p *WorkloadsPage) Key() string        { return "4" }

func (p *WorkloadsPage) SetNamespace(ns string) {
	p.namespace = ns
	p.syncRows()
}

func (p *WorkloadsPage) IsEditing() bool {
	return p.tables[p.focus].IsEditing()
}

func (p *WorkloadsPage) HandleEscape() bool {
	tm := p.tables[p.focus]
	if tm.IsEditing() {
		tm.HandleKey(tea.KeyPressMsg{Code: tea.KeyEsc})
		return true
	}
	if tm.FilterQuery() != "" {
		tm.SetFilter("")
		return true
	}
	if p.expanded {
		p.expanded = false
		return true
	}
	return false
}

func (p *WorkloadsPage) ApplySnapshot(snap *snapshot.Snapshot, _ *history.Store, _ bool) {
	p.lastSnap = snap
	p.syncRows()
}

func (p *WorkloadsPage) HasActiveAnimations() bool { return false }
func (p *WorkloadsPage) StepAnimations() bool      { return false }
func (p *WorkloadsPage) SnapAnimations()           {}

func (p *WorkloadsPage) HandleKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	tm := p.tables[p.focus]
	if !tm.IsEditing() {
		switch msg.String() {
		case "tab":
			p.expanded = false
			p.focus = (p.focus + 1) % wlPaneCount
			return true, nil
		case "shift+tab":
			p.expanded = false
			p.focus = (p.focus - 1 + wlPaneCount) % wlPaneCount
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
		p.syncRows()
	}
	return true, p.handleAction(action)
}

func (p *WorkloadsPage) handleAction(action bt.TableAction) tea.Cmd {
	tm := p.tables[p.focus]
	switch action {
	case bt.TableActionExpand:
		p.expanded = !p.expanded
	case bt.TableActionSelect:
		if item, ok := tm.Selected(); ok {
			ns, name, _ := strings.Cut(item.Key, "/")
			return func() tea.Msg {
				return OpenInspectorMsg{Target: InspectorTarget{
					Kind:         InspectorWorkload,
					WorkloadKind: workloadKindName(p.focus),
					Namespace:    ns,
					Name:         name,
				}}
			}
		}
	case bt.TableActionYank:
		if item, ok := tm.Selected(); ok {
			return copyAndToastCmd(strings.ToLower(workloadKindName(p.focus))+"/"+item.Key, item.Key)
		}
	}
	return nil
}

func (p *WorkloadsPage) paneRects(w, h int) [wlPaneCount]Rect {
	sumH := 3
	if p.expanded {
		var rects [wlPaneCount]Rect
		rects[p.focus] = Rect{0, 0, w, h}
		return rects
	}
	gridH := max(6, h-sumH)

	leftW := w / 2
	rightW := w - leftW
	topH := gridH / 2
	botH := gridH - topH
	return [wlPaneCount]Rect{
		wlDeployments:  {0, sumH, leftW, topH},
		wlStatefulSets: {leftW, sumH, rightW, topH},
		wlDaemonSets:   {0, sumH + topH, leftW, botH},
		wlJobs:         {leftW, sumH + topH, rightW, botH},
	}
}

func (p *WorkloadsPage) HandleMouseClick(x, y, bodyW, bodyH int) tea.Cmd {
	rects := p.paneRects(bodyW, bodyH)
	for i := workloadPane(0); i < wlPaneCount; i++ {
		if rects[i].Contains(x, y) {
			p.focus = i
			tableH := max(3, rects[i].H-2)
			relY := y - rects[i].Y - 1
			act := p.tables[i].HandleMouseClick(relY, tableH, true)
			return p.handleAction(act)
		}
	}
	return nil
}

func (p *WorkloadsPage) HandleMouseWheel(x, y, bodyW, bodyH int, up bool) tea.Cmd {
	rects := p.paneRects(bodyW, bodyH)
	for i := workloadPane(0); i < wlPaneCount; i++ {
		if rects[i].Contains(x, y) {
			p.focus = i
			p.tables[i].HandleMouseWheel(up)
			return nil
		}
	}
	return nil
}

func (p *WorkloadsPage) RenderOverlay(theme bt.Theme, w, h int) string {
	if p.tables[p.focus].IsPickerOpen() {
		return p.tables[p.focus].RenderColumnPicker(theme, workloadTitle(p.focus), w, h)
	}
	return ""
}

func (p *WorkloadsPage) KeyHints() []bt.KeyHint {
	tm := p.tables[p.focus]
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
	if p.expanded {
		expLbl = "restore"
	}
	return []bt.KeyHint{
		{Key: "tab", Label: "pane"},
		{Key: "n/c/m/s", Label: "sort"},
		{Key: "/", Label: "filter"},
		{Key: "x", Label: expLbl},
		{Key: "y", Label: "copy"},
		{Key: "↵", Label: "inspect"},
	}
}

func (p *WorkloadsPage) View(theme bt.Theme, w, h int, snap *snapshot.Snapshot, _ *history.Store) string {
	if !p.hasTheme || p.lastTheme.Name != theme.Name || p.lastTheme.Monochrome != theme.Monochrome {
		p.lastTheme = theme
		p.hasTheme = true
		p.syncRows()
	}

	rects := p.paneRects(w, h)
	if p.expanded {
		r := rects[p.focus]
		return p.renderPane(theme, p.focus, r.W, r.H)
	}

	summaryPanel := p.renderSummaryBar(theme, w, 3, snap)
	topRow := lipgloss.JoinHorizontal(lipgloss.Top,
		p.renderPane(theme, wlDeployments, rects[wlDeployments].W, rects[wlDeployments].H),
		p.renderPane(theme, wlStatefulSets, rects[wlStatefulSets].W, rects[wlStatefulSets].H),
	)
	botRow := lipgloss.JoinHorizontal(lipgloss.Top,
		p.renderPane(theme, wlDaemonSets, rects[wlDaemonSets].W, rects[wlDaemonSets].H),
		p.renderPane(theme, wlJobs, rects[wlJobs].W, rects[wlJobs].H),
	)
	return summaryPanel + "\n" + topRow + "\n" + botRow
}

func (p *WorkloadsPage) renderSummaryBar(theme bt.Theme, w, h int, snap *snapshot.Snapshot) string {
	s := snap.Summary
	depText := renderReadyFraction(theme, s.DeploymentsReady, s.DeploymentsTotal)
	dsText := renderReadyFraction(theme, s.DaemonSetsReady, s.DaemonSetsDesired)
	parts := []string{
		fmt.Sprintf("%s %s", theme.StyleFG(theme.Muted).Render("Deployments"), depText),
		fmt.Sprintf("%s %d", theme.StyleFG(theme.Muted).Render("StatefulSets"), s.StatefulSetsReady),
		fmt.Sprintf("%s %s", theme.StyleFG(theme.Muted).Render("DaemonSets"), dsText),
		fmt.Sprintf("%s %d", theme.StyleFG(theme.Muted).Render("Jobs"), s.JobsCount),
		fmt.Sprintf("%s %d", theme.StyleFG(theme.Muted).Render("CronJobs"), s.CronJobsCount),
	}
	if snap.Governance != nil && snap.Governance.Available {
		parts = append(parts,
			theme.StyleFG(theme.Accent).Render(fmt.Sprintf("HPAs %d · PDBs %d", len(snap.Governance.HPAs), len(snap.Governance.PDBs))))
	}
	if snap.Workloads != nil && !snap.Workloads.HasMetrics {
		parts = append(parts, theme.StyleFG(theme.Warn).Render("CPU/MEM unavailable"))
	}
	sep := theme.StyleFG(theme.Subtle).Render(" · ")
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:  "Workloads Summary",
		Width:  w,
		Height: h,
	}, " "+strings.Join(parts, sep))
}

func (p *WorkloadsPage) renderPane(theme bt.Theme, pane workloadPane, w, h int) string {
	tm := p.tables[pane]
	vis, tot := tm.Count()
	title := fmt.Sprintf("%s (%d)", workloadTitle(pane), tot)
	if vis != tot {
		title = fmt.Sprintf("%s (%d/%d)", workloadTitle(pane), vis, tot)
	}
	if tm.FilterQuery() != "" {
		title += fmt.Sprintf(" [/%s]", tm.FilterQuery())
	}
	if p.expanded && p.focus == pane {
		title += " [expanded]"
	}
	sortCol, sortAsc := tm.SortState()
	arrow := "▲"
	if !sortAsc {
		arrow = "▼"
	}
	footerLeft := ""
	if p.focus == pane && tm.IsEditing() && !tm.IsPickerOpen() {
		footerLeft = "filter: /" + tm.FilterQuery() + "█"
	}
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:      title,
		RightTitle: fmt.Sprintf("%s %s", sortCol, arrow),
		FooterLeft: footerLeft,
		Width:      w,
		Height:     h,
		Focused:    p.focus == pane,
	}, tm.View(theme, max(16, w-2), max(2, h-2), p.focus == pane, true, "No "+strings.ToLower(workloadTitle(pane))))
}

func (p *WorkloadsPage) syncRows() {
	if p.lastSnap == nil || p.lastSnap.Workloads == nil {
		for i := workloadPane(0); i < wlPaneCount; i++ {
			p.tables[i].SetItems(nil)
		}
		return
	}
	theme := p.lastTheme
	if !p.hasTheme {
		theme = bt.ResolveTheme(bt.ThemeDark, true)
	}
	nsFilter := strings.TrimSpace(p.namespace)
	if strings.EqualFold(nsFilter, "all") {
		nsFilter = ""
	}

	// Build HPA/PDB badge lookup by target kind/ns/name when KSM is available.
	hpaTargets := map[string]bool{}
	if p.lastSnap.Governance != nil {
		for _, h := range p.lastSnap.Governance.HPAs {
			hpaTargets[strings.ToLower(h.TargetKind)+"/"+h.Namespace+"/"+h.TargetName] = true
		}
	}

	wl := p.lastSnap.Workloads

	// Deployments
	deploys := make([]snapshot.DeploymentData, 0, len(wl.Deployments))
	for _, d := range wl.Deployments {
		if nsFilter == "" || d.Namespace == nsFilter {
			deploys = append(deploys, d)
		}
	}
	sortCol, sortAsc := p.tables[wlDeployments].SortState()
	sort.SliceStable(deploys, func(i, j int) bool {
		a, b := deploys[i], deploys[j]
		var less bool
		switch sortCol {
		case "NS":
			less = a.Namespace < b.Namespace
		case "CPU":
			less = a.UsageCPUMillis < b.UsageCPUMillis
		case "MEM":
			less = a.UsageMemBytes < b.UsageMemBytes
		case "AGE":
			less = a.CreationTime.After(b.CreationTime)
		case "STATUS":
			less = a.Status < b.Status
		default:
			less = a.Name < b.Name
		}
		if sortAsc {
			return less
		}
		return !less
	})
	dItems := make([]bt.TableItem, len(deploys))
	for i, d := range deploys {
		nameDisplay := d.Name
		if hpaTargets["deployment/"+d.Namespace+"/"+d.Name] {
			nameDisplay += " [HPA]"
		}
		key := d.Namespace + "/" + d.Name
		dItems[i] = bt.TableItem{
			Key:        key,
			CopyText:   key,
			SearchText: strings.ToLower(d.Namespace + " " + d.Name + " " + d.Status),
			Cells: map[string]string{
				"NS":     theme.StyleFG(theme.Muted).Render(d.Namespace),
				"NAME":   theme.StyleFG(theme.Text).Render(nameDisplay),
				"READY":  fmt.Sprintf("%d/%d", d.Ready, d.Desired),
				"CPU":    formatWorkloadCPU(theme, d.UsageCPUMillis, d.HasUsageCPU),
				"MEM":    formatWorkloadMem(theme, d.UsageMemBytes, d.HasUsageMem),
				"AGE":    emptyDash(d.Age),
				"STATUS": styleWorkloadStatus(theme, d.Status),
			},
		}
	}
	p.tables[wlDeployments].SetItems(dItems)

	// StatefulSets
	stsList := make([]snapshot.StatefulSetData, 0, len(wl.StatefulSets))
	for _, s := range wl.StatefulSets {
		if nsFilter == "" || s.Namespace == nsFilter {
			stsList = append(stsList, s)
		}
	}
	sortCol, sortAsc = p.tables[wlStatefulSets].SortState()
	sort.SliceStable(stsList, func(i, j int) bool {
		a, b := stsList[i], stsList[j]
		var less bool
		switch sortCol {
		case "NS":
			less = a.Namespace < b.Namespace
		case "CPU":
			less = a.UsageCPUMillis < b.UsageCPUMillis
		case "MEM":
			less = a.UsageMemBytes < b.UsageMemBytes
		case "AGE":
			less = a.CreationTime.After(b.CreationTime)
		case "STATUS":
			less = a.Status < b.Status
		default:
			less = a.Name < b.Name
		}
		if sortAsc {
			return less
		}
		return !less
	})
	sItems := make([]bt.TableItem, len(stsList))
	for i, s := range stsList {
		key := s.Namespace + "/" + s.Name
		sItems[i] = bt.TableItem{
			Key:        key,
			CopyText:   key,
			SearchText: strings.ToLower(s.Namespace + " " + s.Name + " " + s.Status),
			Cells: map[string]string{
				"NS":     theme.StyleFG(theme.Muted).Render(s.Namespace),
				"NAME":   theme.StyleFG(theme.Text).Render(s.Name),
				"READY":  fmt.Sprintf("%d/%d", s.Ready, s.Desired),
				"CPU":    formatWorkloadCPU(theme, s.UsageCPUMillis, s.HasUsageCPU),
				"MEM":    formatWorkloadMem(theme, s.UsageMemBytes, s.HasUsageMem),
				"AGE":    emptyDash(s.Age),
				"STATUS": styleWorkloadStatus(theme, s.Status),
			},
		}
	}
	p.tables[wlStatefulSets].SetItems(sItems)

	// DaemonSets
	dsList := make([]snapshot.DaemonSetData, 0, len(wl.DaemonSets))
	for _, ds := range wl.DaemonSets {
		if nsFilter == "" || ds.Namespace == nsFilter {
			dsList = append(dsList, ds)
		}
	}
	sortCol, sortAsc = p.tables[wlDaemonSets].SortState()
	sort.SliceStable(dsList, func(i, j int) bool {
		a, b := dsList[i], dsList[j]
		var less bool
		switch sortCol {
		case "NS":
			less = a.Namespace < b.Namespace
		case "CPU":
			less = a.UsageCPUMillis < b.UsageCPUMillis
		case "MEM":
			less = a.UsageMemBytes < b.UsageMemBytes
		case "AGE":
			less = a.CreationTime.After(b.CreationTime)
		case "STATUS":
			less = a.Status < b.Status
		default:
			less = a.Name < b.Name
		}
		if sortAsc {
			return less
		}
		return !less
	})
	dsItems := make([]bt.TableItem, len(dsList))
	for i, ds := range dsList {
		key := ds.Namespace + "/" + ds.Name
		dsItems[i] = bt.TableItem{
			Key:        key,
			CopyText:   key,
			SearchText: strings.ToLower(ds.Namespace + " " + ds.Name + " " + ds.Status),
			Cells: map[string]string{
				"NS":     theme.StyleFG(theme.Muted).Render(ds.Namespace),
				"NAME":   theme.StyleFG(theme.Text).Render(ds.Name),
				"READY":  fmt.Sprintf("%d/%d", ds.Ready, ds.Desired),
				"CPU":    formatWorkloadCPU(theme, ds.UsageCPUMillis, ds.HasUsageCPU),
				"MEM":    formatWorkloadMem(theme, ds.UsageMemBytes, ds.HasUsageMem),
				"AGE":    emptyDash(ds.Age),
				"STATUS": styleWorkloadStatus(theme, ds.Status),
			},
		}
	}
	p.tables[wlDaemonSets].SetItems(dsItems)

	// Jobs
	jobs := make([]snapshot.JobData, 0, len(wl.Jobs))
	for _, j := range wl.Jobs {
		if nsFilter == "" || j.Namespace == nsFilter {
			jobs = append(jobs, j)
		}
	}
	sortCol, sortAsc = p.tables[wlJobs].SortState()
	sort.SliceStable(jobs, func(i, j int) bool {
		a, b := jobs[i], jobs[j]
		var less bool
		switch sortCol {
		case "NS":
			less = a.Namespace < b.Namespace
		case "AGE":
			less = a.CreationTime.After(b.CreationTime)
		case "STATUS":
			less = a.Status < b.Status
		default:
			less = a.Name < b.Name
		}
		if sortAsc {
			return less
		}
		return !less
	})
	jItems := make([]bt.TableItem, len(jobs))
	for i, j := range jobs {
		comp := fmt.Sprintf("%d", j.Succeeded)
		if j.HasCompletions {
			comp = fmt.Sprintf("%d/%d", j.Succeeded, j.CompletionsDesired)
		}
		key := j.Namespace + "/" + j.Name
		jItems[i] = bt.TableItem{
			Key:        key,
			CopyText:   key,
			SearchText: strings.ToLower(j.Namespace + " " + j.Name + " " + j.Status),
			Cells: map[string]string{
				"NS":     theme.StyleFG(theme.Muted).Render(j.Namespace),
				"NAME":   theme.StyleFG(theme.Text).Render(j.Name),
				"COMP":   comp,
				"ACTIVE": fmt.Sprintf("%d", j.Active),
				"AGE":    emptyDash(j.Age),
				"STATUS": styleWorkloadStatus(theme, j.Status),
			},
		}
	}
	p.tables[wlJobs].SetItems(jItems)
}

func workloadTitle(pane workloadPane) string {
	switch pane {
	case wlDeployments:
		return "Deployments"
	case wlStatefulSets:
		return "StatefulSets"
	case wlDaemonSets:
		return "DaemonSets"
	default:
		return "Jobs"
	}
}

func workloadKindName(pane workloadPane) string {
	switch pane {
	case wlDeployments:
		return "Deployment"
	case wlStatefulSets:
		return "StatefulSet"
	case wlDaemonSets:
		return "DaemonSet"
	default:
		return "Job"
	}
}

func formatWorkloadCPU(theme bt.Theme, millis int64, has bool) string {
	if !has && millis == 0 {
		return theme.StyleFG(theme.Muted).Render("n/a")
	}
	return fmt.Sprintf("%dm", millis)
}

func formatWorkloadMem(theme bt.Theme, bytes int64, has bool) string {
	if !has && bytes == 0 {
		return theme.StyleFG(theme.Muted).Render("n/a")
	}
	return format.Bytes(bytes)
}

func styleWorkloadStatus(theme bt.Theme, status string) string {
	switch strings.ToLower(status) {
	case "ready", "complete", "completed", "succeeded":
		return theme.StyleFG(theme.OK).Render("● " + status)
	case "progressing", "running", "active":
		return theme.StyleFG(theme.Accent).Render("◐ " + status)
	case "degraded", "failed":
		return theme.StyleFG(theme.Crit).Bold(true).Render("✕ " + status)
	case "scaled 0", "suspended":
		return theme.StyleFG(theme.Muted).Render("○ " + status)
	default:
		return theme.StyleFG(theme.Warn).Render("▲ " + status)
	}
}
