package btui

import (
	"fmt"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/vladimirvivien/ktop/internal/history"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	"github.com/vladimirvivien/ktop/ui/bt"
)

type devicesPane int

const (
	devPools devicesPane = iota
	devConsumers
	devPaneCount
)

// DevicesPage implements [8] Devices (Accelerators & Kubernetes DRA).
// Always visible in the tab bar with a clean CPU-only empty state when no
// extended accelerators or DRA slices/claims exist.
type DevicesPage struct {
	tables        [devPaneCount]*bt.TableModel
	focus         devicesPane
	expanded      bool
	namespace     string
	poolByKey     map[string]snapshot.DevicePoolData
	consumerByKey map[string]snapshot.DeviceConsumerData

	lastSnap  *snapshot.Snapshot
	lastTheme bt.Theme
	hasTheme  bool
}

// NewDevicesPage constructs a DevicesPage with Pools and Consumers tables.
func NewDevicesPage() *DevicesPage {
	poolCols := []bt.ColumnDef{
		{ID: "SOURCE", Title: "SOURCE", Width: 9, Priority: 1, SortHotkey: "s", DefaultVisible: true},
		{ID: "NODE", Title: "NODE", Width: 18, FlexWeight: 1, Priority: 0, SortHotkey: "n", DefaultVisible: true},
		{ID: "RESOURCE", Title: "RESOURCE / DRIVER", Width: 22, FlexWeight: 2, Priority: 0, SortHotkey: "r", DefaultVisible: true},
		{ID: "POOL", Title: "POOL", Width: 14, Priority: 2, DefaultVisible: true},
		{ID: "ALLOC", Title: "ALLOC/TOT", Width: 10, AlignRight: true, Priority: 0, SortHotkey: "a", DefaultVisible: true},
		{ID: "TAINT", Title: "TAINT", Width: 6, AlignRight: true, Priority: 2, DefaultVisible: true},
		{ID: "STATUS", Title: "STATUS", Width: 10, Priority: 0, DefaultVisible: true},
		{ID: "AGE", Title: "AGE", Width: 5, AlignRight: true, Priority: 1, DefaultVisible: true},
	}

	consCols := []bt.ColumnDef{
		{ID: "NS", Title: "NS", Width: 12, Priority: 1, SortHotkey: "n", DefaultVisible: true},
		{ID: "NAME", Title: "CONSUMER / CLAIM", Width: 22, FlexWeight: 2, Priority: 0, SortHotkey: "c", DefaultVisible: true},
		{ID: "TYPE", Title: "TYPE", Width: 10, Priority: 1, SortHotkey: "t", DefaultVisible: true},
		{ID: "CLASS", Title: "CLASS / RES", Width: 16, Priority: 1, DefaultVisible: true},
		{ID: "POD", Title: "POD", Width: 20, FlexWeight: 1, Priority: 0, SortHotkey: "p", DefaultVisible: true},
		{ID: "NODE", Title: "NODE", Width: 16, Priority: 2, DefaultVisible: true},
		{ID: "COUNT", Title: "REQ/ALL", Width: 8, AlignRight: true, Priority: 0, DefaultVisible: true},
		{ID: "STATUS", Title: "STATUS", Width: 10, Priority: 0, SortHotkey: "s", DefaultVisible: true},
		{ID: "AGE", Title: "AGE", Width: 5, AlignRight: true, Priority: 2, DefaultVisible: true},
	}

	return &DevicesPage{
		tables: [devPaneCount]*bt.TableModel{
			bt.NewTableModel(poolCols, "NODE", true),
			bt.NewTableModel(consCols, "NAME", true),
		},
		focus:         devPools,
		poolByKey:     make(map[string]snapshot.DevicePoolData),
		consumerByKey: make(map[string]snapshot.DeviceConsumerData),
	}
}

func (p *DevicesPage) ID() string         { return "devices" }
func (p *DevicesPage) Title() string      { return "Devices" }
func (p *DevicesPage) ShortTitle() string { return "Dev" }
func (p *DevicesPage) Key() string        { return "8" }

// SetNamespace scopes displayed device consumers to ns.
func (p *DevicesPage) SetNamespace(ns string) {
	p.namespace = ns
	p.syncRows()
}

func (p *DevicesPage) activeTable() *bt.TableModel {
	return p.tables[p.focus]
}

func (p *DevicesPage) IsEditing() bool {
	return p.activeTable().IsEditing()
}

func (p *DevicesPage) HandleEscape() bool {
	tm := p.activeTable()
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

func (p *DevicesPage) ApplySnapshot(snap *snapshot.Snapshot, _ *history.Store, _ bool) {
	p.lastSnap = snap
	p.syncRows()
}

func (p *DevicesPage) StepAnimations() bool      { return false }
func (p *DevicesPage) SnapAnimations()           {}
func (p *DevicesPage) HasActiveAnimations() bool { return false }

func (p *DevicesPage) HandleKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	tm := p.activeTable()
	if !tm.IsEditing() {
		switch msg.String() {
		case "tab":
			p.expanded = false
			p.focus = (p.focus + 1) % devPaneCount
			return true, nil
		case "shift+tab":
			p.expanded = false
			p.focus = (p.focus - 1 + devPaneCount) % devPaneCount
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

func (p *DevicesPage) handleAction(action bt.TableAction) tea.Cmd {
	tm := p.activeTable()
	switch action {
	case bt.TableActionExpand:
		p.expanded = !p.expanded
	case bt.TableActionSelect:
		return p.inspectSelected()
	case bt.TableActionYank:
		if item, ok := tm.Selected(); ok {
			val := item.CopyText
			if val == "" {
				val = item.Key
			}
			return copyAndToastCmd("device/"+val, val)
		}
	}
	return nil
}

func (p *DevicesPage) inspectSelected() tea.Cmd {
	item, ok := p.activeTable().Selected()
	if !ok {
		return nil
	}
	if p.focus == devPools {
		pool, found := p.poolByKey[item.Key]
		if !found {
			return nil
		}
		if strings.EqualFold(pool.Source, "DRA") {
			return func() tea.Msg {
				return OpenInspectorMsg{Target: InspectorTarget{
					Kind:         InspectorDevice,
					WorkloadKind: "ResourceSlice",
					Name:         pool.Name,
				}}
			}
		}
		if pool.NodeName != "" {
			return func() tea.Msg {
				return OpenInspectorMsg{Target: InspectorTarget{
					Kind: InspectorNode,
					Name: pool.NodeName,
				}}
			}
		}
		return nil
	}

	cons, found := p.consumerByKey[item.Key]
	if !found {
		return nil
	}
	if strings.EqualFold(cons.Type, "ResourceClaim") || strings.EqualFold(cons.Source, "DRA") {
		return func() tea.Msg {
			return OpenInspectorMsg{Target: InspectorTarget{
				Kind:         InspectorDevice,
				WorkloadKind: "ResourceClaim",
				Namespace:    cons.Namespace,
				Name:         cons.Name,
			}}
		}
	}
	podName := cons.PodName
	if podName == "" && len(cons.Consumers) > 0 {
		podName = cons.Consumers[0]
	}
	if podName != "" {
		return func() tea.Msg {
			return OpenInspectorMsg{Target: InspectorTarget{
				Kind:      InspectorPod,
				Namespace: cons.Namespace,
				Name:      podName,
			}}
		}
	}
	return nil
}

func (p *DevicesPage) isCPUOnly(snap *snapshot.Snapshot) bool {
	if snap == nil || snap.Devices == nil {
		return true
	}
	d := snap.Devices
	return len(d.Pools) == 0 && len(d.Consumers) == 0 && len(d.DeviceClasses) == 0
}

func (p *DevicesPage) paneRects(bodyW, bodyH int) (summaryH int, rects [devPaneCount]Rect) {
	if p.expanded {
		rects[p.focus] = Rect{0, 0, bodyW, bodyH}
		return 0, rects
	}
	summaryH = 3
	remH := max(6, bodyH-summaryH)
	topH := remH / 2
	botH := remH - topH
	rects[devPools] = Rect{0, summaryH, bodyW, topH}
	rects[devConsumers] = Rect{0, summaryH + topH, bodyW, botH}
	return summaryH, rects
}

func (p *DevicesPage) HandleMouseClick(x, y, bodyW, bodyH int) tea.Cmd {
	if p.isCPUOnly(p.lastSnap) {
		return nil
	}
	_, rects := p.paneRects(bodyW, bodyH)
	for i := devicesPane(0); i < devPaneCount; i++ {
		r := rects[i]
		if !r.Contains(x, y) {
			continue
		}
		p.focus = i
		innerH := max(3, r.H-2)
		act := p.tables[i].HandleMouseClick(y-r.Y-1, innerH, false)
		return p.handleAction(act)
	}
	return nil
}

func (p *DevicesPage) HandleMouseWheel(x, y, bodyW, bodyH int, up bool) tea.Cmd {
	if p.isCPUOnly(p.lastSnap) {
		return nil
	}
	_, rects := p.paneRects(bodyW, bodyH)
	for i := devicesPane(0); i < devPaneCount; i++ {
		if rects[i].Contains(x, y) {
			p.focus = i
			p.tables[i].HandleMouseWheel(up)
			return nil
		}
	}
	return nil
}

func (p *DevicesPage) RenderOverlay(theme bt.Theme, w, h int) string {
	tm := p.activeTable()
	if tm.IsPickerOpen() {
		title := "Device Pools"
		if p.focus == devConsumers {
			title = "Device Consumers"
		}
		return tm.RenderColumnPicker(theme, title, w, h)
	}
	return ""
}

func (p *DevicesPage) KeyHints() []bt.KeyHint {
	if p.activeTable().IsPickerOpen() {
		return []bt.KeyHint{
			{Key: "space", Label: "toggle"},
			{Key: "a/d", Label: "all/def"},
			{Key: "↵", Label: "apply"},
			{Key: "esc", Label: "close"},
		}
	}
	if p.activeTable().IsEditing() {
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
		{Key: "/", Label: "filter"},
		{Key: "x", Label: expLbl},
		{Key: "y", Label: "copy"},
		{Key: "↵", Label: "inspect"},
	}
}

func (p *DevicesPage) View(theme bt.Theme, w, h int, snap *snapshot.Snapshot, _ *history.Store) string {
	if !p.hasTheme || p.lastTheme.Name != theme.Name || p.lastTheme.Monochrome != theme.Monochrome {
		p.lastTheme = theme
		p.hasTheme = true
		p.syncRows()
	}

	if p.isCPUOnly(snap) {
		return p.renderCPUOnlyState(theme, w, h, snap)
	}

	if p.expanded {
		return p.renderPane(theme, p.focus, w, h)
	}

	summaryH, rects := p.paneRects(w, h)
	summary := p.renderSummaryBar(theme, w, summaryH, snap)
	top := p.renderPane(theme, devPools, rects[devPools].W, rects[devPools].H)
	bot := p.renderPane(theme, devConsumers, rects[devConsumers].W, rects[devConsumers].H)
	return summary + "\n" + top + "\n" + bot
}

func (p *DevicesPage) renderCPUOnlyState(theme bt.Theme, w, h int, snap *snapshot.Snapshot) string {
	draStatus := "not detected"
	if snap != nil && snap.Devices != nil && snap.Devices.Summary.DRAAvailable {
		draStatus = "API available (0 slices)"
	}
	lines := []string{
		"",
		"  " + theme.StyleFG(theme.Accent).Bold(true).Render("● CPU-Only Cluster"),
		"",
		"  " + theme.StyleFG(theme.Text).Render("No extended hardware accelerators (GPUs/NPUs/FPGAs) or Kubernetes DRA devices were discovered."),
		"",
		"  " + theme.StyleFG(theme.Muted).Render("Checked sources:"),
		"    • Node extended resources (nvidia.com/gpu, amd.com/gpu, intel.com/gpu, habana.ai/gaudi, ...)",
		"    • Kubernetes DRA resource.k8s.io/v1 (ResourceSlices, ResourceClaims, DeviceClasses) — " + draStatus,
		"    • kube-state-metrics DRA claim fallback (when KSM is active)",
		"",
		"  " + theme.StyleFG(theme.Subtle).Render("Devices will populate automatically as soon as accelerator nodes or DRA slices appear."),
	}
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:      "Devices · Accelerators & DRA",
		RightTitle: "0 pools · 0 claims",
		Width:      w,
		Height:     h,
		Focused:    true,
	}, strings.Join(lines, "\n"))
}

func (p *DevicesPage) renderSummaryBar(theme bt.Theme, w, h int, snap *snapshot.Snapshot) string {
	ds := snap.Devices.Summary
	taintColor := theme.OK
	if ds.TaintedDevices > 0 {
		taintColor = theme.Warn
	}
	pendColor := theme.Muted
	if ds.ClaimsPending > 0 {
		pendColor = theme.Warn
	}
	draLbl := "off"
	if ds.DRAAvailable {
		draLbl = fmt.Sprintf("%d slices", ds.DRASlices)
	}

	line := fmt.Sprintf(" %s %d/%d allocated · %s %s · %s %d bound / %s pending · %s %s · %s %d · %s %d",
		theme.StyleFG(theme.Muted).Render("Accelerators"),
		ds.AcceleratorsAllocated, ds.AcceleratorsTotal,
		theme.StyleFG(theme.Muted).Render("DRA"),
		draLbl,
		theme.StyleFG(theme.Muted).Render("Claims"),
		ds.ClaimsBound,
		theme.StyleFG(pendColor).Bold(ds.ClaimsPending > 0).Render(fmt.Sprintf("%d", ds.ClaimsPending)),
		theme.StyleFG(theme.Muted).Render("Tainted"),
		theme.StyleFG(taintColor).Bold(ds.TaintedDevices > 0).Render(fmt.Sprintf("%d", ds.TaintedDevices)),
		theme.StyleFG(theme.Muted).Render("Classes"),
		ds.DeviceClasses,
		theme.StyleFG(theme.Muted).Render("Pods"),
		ds.AcceleratorPods,
	)

	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:      "Devices Summary",
		RightTitle: fmt.Sprintf("%d/%d allocated", ds.AcceleratorsAllocated, ds.AcceleratorsTotal),
		Width:      w,
		Height:     h,
	}, line)
}

func (p *DevicesPage) renderPane(theme bt.Theme, pane devicesPane, w, h int) string {
	tm := p.tables[pane]
	vis, tot := tm.Count()
	baseTitle := "Device Pools (Extended & DRA ResourceSlices)"
	empty := "No device pools"
	if pane == devConsumers {
		baseTitle = "Consumers (Pods & DRA ResourceClaims)"
		empty = "No device consumers"
	}
	title := fmt.Sprintf("%s (%d)", baseTitle, vis)
	if vis != tot {
		title = fmt.Sprintf("%s (%d/%d)", baseTitle, vis, tot)
	}
	if tm.FilterQuery() != "" {
		title += fmt.Sprintf(" [/%s]", tm.FilterQuery())
	}
	if p.expanded {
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
	body := tm.View(theme, max(16, w-2), max(2, h-2), p.focus == pane, false, empty)
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:       title,
		RightTitle:  fmt.Sprintf("sort %s %s", sortCol, arrow),
		FooterLeft:  footerLeft,
		FooterRight: fmt.Sprintf("%d/%d", vis, tot),
		Width:       w,
		Height:      h,
		Focused:     p.focus == pane,
	}, body)
}

func (p *DevicesPage) syncRows() {
	if p.lastSnap == nil || p.lastSnap.Devices == nil {
		p.poolByKey = make(map[string]snapshot.DevicePoolData)
		p.consumerByKey = make(map[string]snapshot.DeviceConsumerData)
		for _, tm := range p.tables {
			tm.SetItems(nil)
		}
		return
	}
	theme := p.lastTheme
	if !p.hasTheme {
		theme = bt.ResolveTheme(bt.ThemeDark, true)
	}
	p.rebuildPools(p.lastSnap.Devices.Pools, theme)
	p.rebuildConsumers(p.lastSnap.Devices.Consumers, theme)
}

func (p *DevicesPage) rebuildPools(src []snapshot.DevicePoolData, theme bt.Theme) {
	tm := p.tables[devPools]
	list := append([]snapshot.DevicePoolData(nil), src...)
	sortCol, asc := tm.SortState()
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		var less bool
		switch sortCol {
		case "SOURCE":
			less = a.Source < b.Source
		case "RESOURCE":
			less = a.Resource < b.Resource
		case "ALLOC":
			less = a.Allocated < b.Allocated
		default:
			less = a.NodeName+"/"+a.Name < b.NodeName+"/"+b.Name
		}
		if !asc {
			return !less
		}
		return less
	})

	p.poolByKey = make(map[string]snapshot.DevicePoolData, len(list))
	items := make([]bt.TableItem, 0, len(list))
	for _, pool := range list {
		key := pool.Source + "/" + pool.NodeName + "/" + pool.Name + "/" + pool.Resource
		p.poolByKey[key] = pool

		sc := theme.OK
		if pool.Tainted > 0 || strings.EqualFold(pool.Status, "Tainted") || strings.EqualFold(pool.Status, "Degraded") {
			sc = theme.Warn
		}
		taintStr := theme.StyleFG(theme.Subtle).Render("0")
		if pool.Tainted > 0 {
			taintStr = theme.StyleFG(theme.Warn).Bold(true).Render(fmt.Sprintf("%d", pool.Tainted))
		}
		items = append(items, bt.TableItem{
			Key:        key,
			SearchText: strings.ToLower(pool.Source + " " + pool.NodeName + " " + pool.Name + " " + pool.Resource + " " + pool.Pool + " " + pool.Status),
			CopyText:   pool.Name,
			Cells: map[string]string{
				"SOURCE":   theme.StyleFG(theme.Accent).Render(emptyDash(pool.Source)),
				"NODE":     theme.StyleFG(theme.Text).Render(emptyDash(pool.NodeName)),
				"RESOURCE": theme.StyleFG(theme.Text).Render(emptyDash(pool.Resource)),
				"POOL":     theme.StyleFG(theme.Muted).Render(emptyDash(pool.Pool)),
				"ALLOC":    theme.StyleFG(theme.Text).Render(fmt.Sprintf("%d/%d", pool.Allocated, pool.Total)),
				"TAINT":    taintStr,
				"STATUS":   theme.StyleFG(sc).Render(emptyDash(pool.Status)),
				"AGE":      theme.StyleFG(theme.Muted).Render(emptyDash(pool.Age)),
			},
		})
	}
	tm.SetItems(items)
}

func (p *DevicesPage) rebuildConsumers(src []snapshot.DeviceConsumerData, theme bt.Theme) {
	tm := p.tables[devConsumers]
	list := make([]snapshot.DeviceConsumerData, 0, len(src))
	for _, c := range src {
		if !matchesNamespace(p.namespace, c.Namespace) {
			continue
		}
		list = append(list, c)
	}
	sortCol, asc := tm.SortState()
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		var less bool
		switch sortCol {
		case "NS":
			less = a.Namespace < b.Namespace
		case "TYPE":
			less = a.Type < b.Type
		case "POD":
			less = a.PodName < b.PodName
		case "STATUS":
			less = a.Status < b.Status
		default:
			less = a.Name < b.Name
		}
		if !asc {
			return !less
		}
		return less
	})

	p.consumerByKey = make(map[string]snapshot.DeviceConsumerData, len(list))
	items := make([]bt.TableItem, 0, len(list))
	for _, c := range list {
		key := c.Namespace + "/" + c.Type + "/" + c.Name
		p.consumerByKey[key] = c

		sc := theme.OK
		if strings.EqualFold(c.Status, "Pending") {
			sc = theme.Warn
		} else if strings.EqualFold(c.Status, "Failed") {
			sc = theme.Crit
		}
		classOrRes := c.ResourceClass
		if classOrRes == "" {
			classOrRes = c.Driver
		}
		if classOrRes == "" {
			classOrRes = c.Devices
		}
		podLabel := c.PodName
		if podLabel == "" && len(c.Consumers) > 0 {
			podLabel = strings.Join(c.Consumers, ",")
		}

		items = append(items, bt.TableItem{
			Key:        key,
			SearchText: strings.ToLower(c.Namespace + " " + c.Name + " " + c.Type + " " + classOrRes + " " + podLabel + " " + c.NodeName + " " + c.Status),
			CopyText:   c.Namespace + "/" + c.Name,
			Cells: map[string]string{
				"NS":     theme.StyleFG(theme.Muted).Render(emptyDash(c.Namespace)),
				"NAME":   theme.StyleFG(theme.Text).Render(c.Name),
				"TYPE":   theme.StyleFG(theme.Accent).Render(emptyDash(c.Type)),
				"CLASS":  theme.StyleFG(theme.Muted).Render(emptyDash(classOrRes)),
				"POD":    theme.StyleFG(theme.Text).Render(emptyDash(podLabel)),
				"NODE":   theme.StyleFG(theme.Muted).Render(emptyDash(c.NodeName)),
				"COUNT":  theme.StyleFG(theme.Text).Render(fmt.Sprintf("%d/%d", c.RequestedCount, c.AllocatedCount)),
				"STATUS": theme.StyleFG(sc).Bold(strings.EqualFold(c.Status, "Pending") || strings.EqualFold(c.Status, "Failed")).Render(emptyDash(c.Status)),
				"AGE":    theme.StyleFG(theme.Muted).Render(emptyDash(c.Age)),
			},
		})
	}
	tm.SetItems(items)
}
