package btui

import (
	"fmt"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/vladimirvivien/ktop/internal/format"
	"github.com/vladimirvivien/ktop/internal/history"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	"github.com/vladimirvivien/ktop/ui/bt"
)

type storagePane int

const (
	storagePVCs storagePane = iota
	storagePVs
	storagePaneCount
)

// StoragePage implements [5] Storage with a summary strip and equal-height PVCs
// (with fill/inode threshold highlighting) and PVs tables, '[x]' expand, and
// PVC/PV Inspector modal drill-down.
type StoragePage struct {
	tables    [storagePaneCount]*bt.TableModel
	focus     storagePane
	expanded  bool
	namespace string
	lastSnap  *snapshot.Snapshot
	lastTheme bt.Theme
	hasTheme  bool
}

// NewStoragePage constructs a StoragePage with configured PVC and PV tables.
func NewStoragePage() *StoragePage {
	pvcCols := []bt.ColumnDef{
		{ID: "NS", Title: "NS", Width: 12, Priority: 1, SortHotkey: "n", DefaultVisible: true},
		{ID: "NAME", Title: "PVC", Width: 20, FlexWeight: 2, Priority: 0, SortHotkey: "p", DefaultVisible: true},
		{ID: "STATUS", Title: "STATUS", Width: 9, Priority: 0, SortHotkey: "s", DefaultVisible: true},
		{ID: "CAPACITY", Title: "CAP", Width: 8, AlignRight: true, Priority: 0, SortHotkey: "c", DefaultVisible: true},
		{ID: "USED", Title: "USED", Width: 8, AlignRight: true, Priority: 1, SortHotkey: "u", DefaultVisible: true},
		{ID: "FILL", Title: "FILL%", Width: 8, AlignRight: true, Priority: 0, SortHotkey: "f", DefaultVisible: true},
		{ID: "INODES", Title: "INOD%", Width: 7, AlignRight: true, Priority: 2, SortHotkey: "i", DefaultVisible: true},
		{ID: "CLASS", Title: "CLASS", Width: 12, Priority: 2, DefaultVisible: true},
		{ID: "AGE", Title: "AGE", Width: 5, AlignRight: true, Priority: 1, SortHotkey: "a", DefaultVisible: true},
	}

	pvCols := []bt.ColumnDef{
		{ID: "NAME", Title: "PV", Width: 24, FlexWeight: 2, Priority: 0, SortHotkey: "n", DefaultVisible: true},
		{ID: "STATUS", Title: "STATUS", Width: 10, Priority: 0, SortHotkey: "s", DefaultVisible: true},
		{ID: "CAPACITY", Title: "CAP", Width: 8, AlignRight: true, Priority: 0, SortHotkey: "c", DefaultVisible: true},
		{ID: "ACCESS", Title: "ACCESS", Width: 8, Priority: 2, DefaultVisible: true},
		{ID: "RECLAIM", Title: "RECLAIM", Width: 8, Priority: 1, DefaultVisible: true},
		{ID: "CLASS", Title: "CLASS", Width: 12, Priority: 1, DefaultVisible: true},
		{ID: "CLAIM", Title: "CLAIM", Width: 22, FlexWeight: 1, Priority: 0, DefaultVisible: true},
		{ID: "AGE", Title: "AGE", Width: 5, AlignRight: true, Priority: 1, SortHotkey: "a", DefaultVisible: true},
	}

	return &StoragePage{
		tables: [storagePaneCount]*bt.TableModel{
			bt.NewTableModel(pvcCols, "FILL", false),
			bt.NewTableModel(pvCols, "NAME", true),
		},
		focus: storagePVCs,
	}
}

func (p *StoragePage) ID() string         { return "storage" }
func (p *StoragePage) Title() string      { return "Storage" }
func (p *StoragePage) ShortTitle() string { return "Str" }
func (p *StoragePage) Key() string        { return "5" }

// SetNamespace scopes displayed PVCs (and bound PV claim matches) to ns.
func (p *StoragePage) SetNamespace(ns string) {
	p.namespace = ns
	p.syncRows()
}

func (p *StoragePage) activeTable() *bt.TableModel {
	return p.tables[p.focus]
}

func (p *StoragePage) IsEditing() bool {
	return p.activeTable().IsEditing()
}

func (p *StoragePage) HandleEscape() bool {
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

func (p *StoragePage) ApplySnapshot(snap *snapshot.Snapshot, _ *history.Store, _ bool) {
	p.lastSnap = snap
	p.syncRows()
}

func (p *StoragePage) StepAnimations() bool      { return false }
func (p *StoragePage) SnapAnimations()           {}
func (p *StoragePage) HasActiveAnimations() bool { return false }

func (p *StoragePage) HandleKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	tm := p.activeTable()
	if !tm.IsEditing() {
		switch msg.String() {
		case "tab":
			p.expanded = false
			p.focus = (p.focus + 1) % storagePaneCount
			return true, nil
		case "shift+tab":
			p.expanded = false
			p.focus = (p.focus - 1 + storagePaneCount) % storagePaneCount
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

func (p *StoragePage) handleAction(action bt.TableAction) tea.Cmd {
	tm := p.activeTable()
	switch action {
	case bt.TableActionExpand:
		p.expanded = !p.expanded
	case bt.TableActionSelect:
		item, ok := tm.Selected()
		if !ok {
			return nil
		}
		if p.focus == storagePVCs {
			ns, name, _ := strings.Cut(item.Key, "/")
			return func() tea.Msg {
				return OpenInspectorMsg{Target: InspectorTarget{
					Kind:      InspectorPVC,
					Namespace: ns,
					Name:      name,
				}}
			}
		}
		return func() tea.Msg {
			return OpenInspectorMsg{Target: InspectorTarget{
				Kind: InspectorPV,
				Name: item.Key,
			}}
		}
	case bt.TableActionYank:
		if item, ok := tm.Selected(); ok {
			val := item.CopyText
			if val == "" {
				val = item.Key
			}
			return copyAndToastCmd("storage/"+val, val)
		}
	}
	return nil
}

func (p *StoragePage) paneRects(bodyW, bodyH int) (summaryH int, rects [storagePaneCount]Rect) {
	if p.expanded {
		rects[p.focus] = Rect{0, 0, bodyW, bodyH}
		return 0, rects
	}
	summaryH = 3
	remH := max(6, bodyH-summaryH)
	topH := remH / 2
	botH := remH - topH
	rects[storagePVCs] = Rect{0, summaryH, bodyW, topH}
	rects[storagePVs] = Rect{0, summaryH + topH, bodyW, botH}
	return summaryH, rects
}

func (p *StoragePage) HandleMouseClick(x, y, bodyW, bodyH int) tea.Cmd {
	_, rects := p.paneRects(bodyW, bodyH)
	for i := storagePane(0); i < storagePaneCount; i++ {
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

func (p *StoragePage) HandleMouseWheel(x, y, bodyW, bodyH int, up bool) tea.Cmd {
	_, rects := p.paneRects(bodyW, bodyH)
	for i := storagePane(0); i < storagePaneCount; i++ {
		if rects[i].Contains(x, y) {
			p.focus = i
			p.tables[i].HandleMouseWheel(up)
			return nil
		}
	}
	return nil
}

func (p *StoragePage) RenderOverlay(theme bt.Theme, w, h int) string {
	tm := p.activeTable()
	if tm.IsPickerOpen() {
		title := "PVCs"
		if p.focus == storagePVs {
			title = "PVs"
		}
		return tm.RenderColumnPicker(theme, title, w, h)
	}
	return ""
}

func (p *StoragePage) KeyHints() []bt.KeyHint {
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

func (p *StoragePage) View(theme bt.Theme, w, h int, snap *snapshot.Snapshot, _ *history.Store) string {
	if !p.hasTheme || p.lastTheme.Name != theme.Name || p.lastTheme.Monochrome != theme.Monochrome {
		p.lastTheme = theme
		p.hasTheme = true
		p.syncRows()
	}

	if p.expanded {
		return p.renderPane(theme, p.focus, w, h)
	}

	summaryH, rects := p.paneRects(w, h)
	summary := p.renderSummaryBar(theme, w, summaryH, snap)
	top := p.renderPane(theme, storagePVCs, rects[storagePVCs].W, rects[storagePVCs].H)
	bot := p.renderPane(theme, storagePVs, rects[storagePVs].W, rects[storagePVs].H)
	return summary + "\n" + top + "\n" + bot
}

func (p *StoragePage) renderSummaryBar(theme bt.Theme, w, h int, snap *snapshot.Snapshot) string {
	if snap == nil || snap.Storage == nil {
		return bt.RenderPanel(theme, bt.PanelOpts{
			Title:  "Storage Summary",
			Width:  w,
			Height: h,
		}, " "+theme.StyleFG(theme.Muted).Render("Waiting for storage snapshot..."))
	}
	st := snap.Storage.Summary
	fillColor := theme.OK
	if st.HighFillCount > 0 {
		fillColor = theme.Warn
	}
	pendColor := theme.Muted
	if st.PVCsPending > 0 {
		pendColor = theme.Warn
	}

	parts := []string{
		fmt.Sprintf("%s %s/%d bound (%s pending)",
			theme.StyleFG(theme.Muted).Render("PVCs"),
			theme.StyleFG(theme.OK).Bold(true).Render(fmt.Sprintf("%d", st.PVCsBound)),
			st.PVCsTotal,
			theme.StyleFG(pendColor).Render(fmt.Sprintf("%d", st.PVCsPending))),
		fmt.Sprintf("%s %d bound / %d available / %d released",
			theme.StyleFG(theme.Muted).Render("PVs"),
			st.PVsBound, st.PVsAvailable, st.PVsReleased),
		fmt.Sprintf("%s %d", theme.StyleFG(theme.Muted).Render("Classes"), st.StorageClasses),
		fmt.Sprintf("%s %s",
			theme.StyleFG(theme.Muted).Render("HighFill ≥85%"),
			theme.StyleFG(fillColor).Bold(st.HighFillCount > 0).Render(fmt.Sprintf("%d", st.HighFillCount))),
	}
	if strings.EqualFold(snap.Cluster.MetricsSource, "prometheus") || st.DiskReadRateBytesPerS > 0 || st.DiskWriteRateBytesPerS > 0 {
		parts = append(parts, fmt.Sprintf("%s R %s · W %s",
			theme.StyleFG(theme.Muted).Render("Disk"),
			format.BytesRate(st.DiskReadRateBytesPerS),
			format.BytesRate(st.DiskWriteRateBytesPerS)))
	}
	line := " " + strings.Join(parts, theme.StyleFG(theme.Subtle).Render(" · "))

	right := fmt.Sprintf("%s / %s", format.Bytes(st.TotalUsedBytes), format.Bytes(st.TotalCapacityBytes))
	if st.TotalCapacityBytes == 0 {
		right = fmt.Sprintf("%d PVCs · %d PVs", st.PVCsTotal, st.PVsTotal)
	}
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:      "Storage Summary",
		RightTitle: right,
		Width:      w,
		Height:     h,
	}, line)
}

func (p *StoragePage) renderPane(theme bt.Theme, pane storagePane, w, h int) string {
	tm := p.tables[pane]
	vis, tot := tm.Count()
	title := "PersistentVolumeClaims"
	empty := "No PersistentVolumeClaims"
	if pane == storagePVs {
		title = "PersistentVolumes"
		empty = "No PersistentVolumes"
	}
	title = fmt.Sprintf("%s (%d)", title, vis)
	if vis != tot {
		title = fmt.Sprintf("%s (%d/%d)", title[:len(title)-len(fmt.Sprintf(" (%d)", vis))], vis, tot)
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

func (p *StoragePage) syncRows() {
	if p.lastSnap == nil || p.lastSnap.Storage == nil {
		for _, tm := range p.tables {
			tm.SetItems(nil)
		}
		return
	}
	theme := p.lastTheme
	if !p.hasTheme {
		theme = bt.ResolveTheme(bt.ThemeDark, true)
	}
	p.rebuildPVCs(p.lastSnap.Storage.PVCs, theme)
	p.rebuildPVs(p.lastSnap.Storage.PVs, theme)
}

func (p *StoragePage) rebuildPVCs(src []snapshot.PVCData, theme bt.Theme) {
	tm := p.tables[storagePVCs]
	list := make([]snapshot.PVCData, 0, len(src))
	for _, pvc := range src {
		if !matchesNamespace(p.namespace, pvc.Namespace) {
			continue
		}
		list = append(list, pvc)
	}
	sortCol, asc := tm.SortState()
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		var less bool
		switch sortCol {
		case "NS":
			less = a.Namespace < b.Namespace
		case "STATUS":
			less = a.Status < b.Status
		case "CAPACITY":
			less = a.CapacityBytes < b.CapacityBytes
		case "USED":
			less = a.UsedBytes < b.UsedBytes
		case "FILL":
			less = a.FillPct < b.FillPct
		case "INODES":
			less = a.InodesUsedPct < b.InodesUsedPct
		case "AGE":
			less = a.CreationTime.Before(b.CreationTime)
		default:
			less = a.Name < b.Name
		}
		if !asc {
			return !less
		}
		return less
	})

	items := make([]bt.TableItem, 0, len(list))
	for _, pvc := range list {
		statusColor := theme.OK
		switch pvc.Status {
		case "Pending":
			statusColor = theme.Warn
		case "Lost":
			statusColor = theme.Crit
		}
		usedStr := theme.StyleFG(theme.Subtle).Render("—")
		fillStr := theme.StyleFG(theme.Subtle).Render("—")
		if pvc.HasUsage {
			usedStr = theme.StyleFG(theme.Text).Render(format.Bytes(pvc.UsedBytes))
			fc := theme.OK
			if pvc.FillPct >= 95 {
				fc = theme.Crit
			} else if pvc.FillPct >= 85 {
				fc = theme.Warn
			}
			fillStr = theme.StyleFG(fc).Bold(pvc.FillPct >= 85).Render(fmt.Sprintf("%5.1f%%", pvc.FillPct))
		}
		inodeStr := theme.StyleFG(theme.Subtle).Render("—")
		if pvc.HasInodes {
			ic := theme.Muted
			if pvc.InodesUsedPct >= 95 {
				ic = theme.Crit
			} else if pvc.InodesUsedPct >= 85 {
				ic = theme.Warn
			}
			inodeStr = theme.StyleFG(ic).Bold(pvc.InodesUsedPct >= 85).Render(fmt.Sprintf("%4.0f%%", pvc.InodesUsedPct))
		}

		items = append(items, bt.TableItem{
			Key:        pvc.Namespace + "/" + pvc.Name,
			SearchText: strings.ToLower(pvc.Namespace + " " + pvc.Name + " " + pvc.Status + " " + pvc.StorageClass + " " + pvc.VolumeName),
			CopyText:   pvc.Namespace + "/" + pvc.Name,
			Cells: map[string]string{
				"NS":       theme.StyleFG(theme.Muted).Render(pvc.Namespace),
				"NAME":     theme.StyleFG(theme.Text).Render(pvc.Name),
				"STATUS":   theme.StyleFG(statusColor).Bold(pvc.Status != "Bound").Render(pvc.Status),
				"CAPACITY": theme.StyleFG(theme.Text).Render(format.Bytes(pvc.CapacityBytes)),
				"USED":     usedStr,
				"FILL":     fillStr,
				"INODES":   inodeStr,
				"CLASS":    theme.StyleFG(theme.Muted).Render(emptyDash(pvc.StorageClass)),
				"AGE":      theme.StyleFG(theme.Muted).Render(emptyDash(pvc.Age)),
			},
		})
	}
	tm.SetItems(items)
}

func (p *StoragePage) rebuildPVs(src []snapshot.PVData, theme bt.Theme) {
	tm := p.tables[storagePVs]
	list := make([]snapshot.PVData, 0, len(src))
	for _, pv := range src {
		if p.namespace != "" && p.namespace != "all" {
			if pv.ClaimRef != "" && !strings.HasPrefix(pv.ClaimRef, p.namespace+"/") {
				continue
			}
		}
		list = append(list, pv)
	}
	sortCol, asc := tm.SortState()
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		var less bool
		switch sortCol {
		case "STATUS":
			less = a.Status < b.Status
		case "CAPACITY":
			less = a.CapacityBytes < b.CapacityBytes
		case "AGE":
			less = a.CreationTime.Before(b.CreationTime)
		default:
			less = a.Name < b.Name
		}
		if !asc {
			return !less
		}
		return less
	})

	items := make([]bt.TableItem, 0, len(list))
	for _, pv := range list {
		sc := theme.OK
		switch pv.Status {
		case "Available":
			sc = theme.Accent
		case "Released":
			sc = theme.Warn
		case "Failed":
			sc = theme.Crit
		}
		access := strings.Join(pv.AccessModes, ",")
		items = append(items, bt.TableItem{
			Key:        pv.Name,
			SearchText: strings.ToLower(pv.Name + " " + pv.Status + " " + pv.StorageClass + " " + pv.ClaimRef + " " + pv.ReclaimPolicy),
			CopyText:   pv.Name,
			Cells: map[string]string{
				"NAME":     theme.StyleFG(theme.Text).Render(pv.Name),
				"STATUS":   theme.StyleFG(sc).Bold(pv.Status == "Failed" || pv.Status == "Released").Render(pv.Status),
				"CAPACITY": theme.StyleFG(theme.Text).Render(format.Bytes(pv.CapacityBytes)),
				"ACCESS":   theme.StyleFG(theme.Muted).Render(emptyDash(access)),
				"RECLAIM":  theme.StyleFG(theme.Muted).Render(emptyDash(pv.ReclaimPolicy)),
				"CLASS":    theme.StyleFG(theme.Muted).Render(emptyDash(pv.StorageClass)),
				"CLAIM":    theme.StyleFG(theme.Muted).Render(emptyDash(pv.ClaimRef)),
				"AGE":      theme.StyleFG(theme.Muted).Render(emptyDash(pv.Age)),
			},
		})
	}
	tm.SetItems(items)
}

func matchesNamespace(scope, ns string) bool {
	if scope == "" || scope == "all" {
		return true
	}
	return ns == scope
}
