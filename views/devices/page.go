package devices

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/vladimirvivien/ktop/application"
	"github.com/vladimirvivien/ktop/ui"
	"github.com/vladimirvivien/ktop/ui/theme"
	"github.com/vladimirvivien/ktop/views/model"
)

const devicesYAMLModalID = "devices-yaml-modal"

type devicesTableConfig[T any] struct {
	title           string
	icon            string
	columns         []string
	expandCol       string
	columnToKey     map[string]rune
	defaultSortCol  string
	defaultSortAsc  bool
	sortFn          func(items []T, col string, asc bool)
	filterMatchFn   func(item T, nsLower string) bool
	filterCellsFn   func(item T) []string
	keyFn           func(item T) string
	cellFn          func(item T, col string, pal theme.Palette, mono bool) *tview.TableCell
	yamlInfoFn      func(item T) (title string, obj any, unavailableMsg string)
	onSelectFn      func(item T) bool
	yankTargetFn    func(item T) string
	emptyMsgFn      func() string
	emptyFilteredFn func() string
	onExpand        func()
}

type devicesTable[T any] struct {
	app             *application.Application
	cfg             devicesTableConfig[T]
	root            *tview.Flex
	table           *tview.Table
	emptyView       *tview.TextView
	ctrl            *ui.TableController
	allItems        []T
	displayed       []T
	namespaceFilter string
	expanded        bool
	showingEmpty    bool
	initializedRoot bool
	colMap          map[string]int
}

func newDevicesTable[T any](app *application.Application, cfg devicesTableConfig[T]) *devicesTable[T] {
	dt := &devicesTable[T]{
		app:    app,
		cfg:    cfg,
		colMap: make(map[string]int, len(cfg.columns)),
	}
	dt.layout()
	dt.drawHeader()
	dt.mountEmptyOrRows(0, false, false)
	dt.updateTitle(0)
	return dt
}

func (d *devicesTable[T]) layout() {
	d.table = tview.NewTable()
	d.table.SetFixed(1, 0)
	d.table.SetBorder(false)
	d.table.SetBorders(false)
	ui.StyleTable(d.table)
	d.table.SetFocusFunc(func() {
		if d.ctrl != nil {
			d.ctrl.OnFocus()
		}
	})
	d.table.SetBlurFunc(func() {
		if d.ctrl != nil {
			d.ctrl.OnBlur()
		}
	})

	d.emptyView = tview.NewTextView()
	d.emptyView.SetDynamicColors(true)
	d.emptyView.SetWrap(true)
	d.emptyView.SetWordWrap(true)
	d.emptyView.SetBorder(false)

	d.ctrl = ui.NewTableController(d.table, ui.TableControllerConfig{
		DefaultSortColumn: d.cfg.defaultSortCol,
		DefaultSortAsc:    d.cfg.defaultSortAsc,
		ColumnToKey:       d.cfg.columnToKey,
		OnRedraw:          d.redraw,
		OnExpand:          d.cfg.onExpand,
		OnSelect: func(row int) bool {
			idx := row - 1
			if idx < 0 || idx >= len(d.displayed) {
				return false
			}
			item := d.displayed[idx]
			if d.cfg.onSelectFn != nil {
				return d.cfg.onSelectFn(item)
			}
			d.openYAMLModal(item)
			return true
		},
		OnYank: func(row int) bool {
			idx := row - 1
			if idx < 0 || idx >= len(d.displayed) {
				return false
			}
			d.yankItem(d.displayed[idx])
			return true
		},
	})
	d.table.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if !d.ctrl.IsFilterEditing() && event.Key() == tcell.KeyRune && event.Rune() == 'v' {
			row, _ := d.table.GetSelection()
			idx := row - 1
			if idx >= 0 && idx < len(d.displayed) {
				d.openYAMLModal(d.displayed[idx])
				return nil
			}
		}
		return d.ctrl.HandleInput(event)
	})

	d.root = tview.NewFlex().SetDirection(tview.FlexRow)
	d.root.SetBorder(true)
	d.root.SetTitleAlign(tview.AlignLeft)
	ui.SetFlexFocused(d.root, false)
}

func (d *devicesTable[T]) openYAMLModal(item T) {
	if d.app == nil || d.cfg.yamlInfoFn == nil {
		return
	}
	title, src, unavailableMsg := d.cfg.yamlInfoFn(item)
	if src == nil {
		if unavailableMsg == "" {
			unavailableMsg = "No cached Kubernetes manifest available for this entry"
		}
		d.app.ShowToast(unavailableMsg, ui.ToastInfo, 3*time.Second)
		return
	}
	yamlText, err := ui.FormatObjectYAML(src)
	if err != nil {
		d.app.ShowToast(fmt.Sprintf("Unable to render YAML: %v", err), ui.ToastError, 3*time.Second)
		return
	}
	modal := ui.NewYAMLModal(ui.YAMLModalConfig{
		Title:   title,
		Content: yamlText,
		OnClose: func() {
			d.app.DismissModalPage(devicesYAMLModalID)
			d.app.Focus(d.table)
		},
		OnYank: func(_ string) {
			d.app.ShowToast(fmt.Sprintf("Copied %s YAML to clipboard", title), ui.ToastSuccess, 2*time.Second)
		},
	})
	d.app.ShowModalPage(devicesYAMLModalID, modal.GetRootView())
}

func (d *devicesTable[T]) yankItem(item T) {
	if d.cfg.yamlInfoFn != nil {
		title, src, _ := d.cfg.yamlInfoFn(item)
		if src != nil {
			if yamlText, err := ui.FormatObjectYAML(src); err == nil {
				_ = ui.CopyToClipboard(yamlText)
				if d.app != nil {
					d.app.ShowToast(fmt.Sprintf("Copied %s YAML to clipboard", title), ui.ToastSuccess, 2*time.Second)
				}
				return
			}
		}
	}
	if d.cfg.yankTargetFn == nil {
		return
	}
	target := d.cfg.yankTargetFn(item)
	if target == "" {
		return
	}
	_ = ui.CopyToClipboard(target)
	if d.app != nil {
		d.app.ShowToast(fmt.Sprintf("Copied %q to clipboard", target), ui.ToastSuccess, 2*time.Second)
	}
}

func (d *devicesTable[T]) drawHeader() {
	d.ctrl.SetVisibleColumns(d.cfg.columns)
	ui.StyleTable(d.table)
	d.colMap = make(map[string]int, len(d.cfg.columns))

	for i, col := range d.cfg.columns {
		headerText := d.ctrl.FormatColumnHeader(col)
		exp := 0
		if col == d.cfg.expandCol {
			exp = 1
		}
		d.table.SetCell(0, i,
			ui.StyleHeaderCell(tview.NewTableCell(headerText).
				SetAlign(tview.AlignLeft).
				SetExpansion(exp).
				SetSelectable(false)),
		)
		d.colMap[col] = i
	}
	d.table.SetFixed(1, 0)
}

func (d *devicesTable[T]) setItems(items []T) {
	d.allItems = slices.Clone(items)
	d.applyItems()
}

func (d *devicesTable[T]) applyItems() {
	d.ctrl.BeginRedraw()

	sorted := slices.Clone(d.allItems)
	sortCol, sortAsc := d.ctrl.GetSortParams()
	if d.cfg.sortFn != nil {
		d.cfg.sortFn(sorted, sortCol, sortAsc)
	}

	filter := d.ctrl.Filter()
	filter.TotalRows = len(sorted)

	nsLower := strings.ToLower(strings.TrimSpace(d.namespaceFilter))
	hasNS := nsLower != ""
	hasRowFilter := filter.IsFiltering() && filter.Text != ""

	visible := make([]T, 0, len(sorted))
	for _, item := range sorted {
		if hasNS && d.cfg.filterMatchFn != nil && !d.cfg.filterMatchFn(item, nsLower) {
			continue
		}
		if hasRowFilter && d.cfg.filterCellsFn != nil && !filter.MatchesRow(d.cfg.filterCellsFn(item)) {
			continue
		}
		visible = append(visible, item)
	}

	filter.MatchRows = len(visible)
	d.displayed = visible

	d.table.Clear()
	d.drawHeader()
	d.updateTitle(len(visible))

	if len(visible) == 0 {
		d.ctrl.EndRedraw(nil)
		d.mountEmptyOrRows(0, hasNS, hasRowFilter)
		return
	}

	pal := ui.ActivePalette()
	mono := ui.IsMonochrome()
	keys := make([]string, 0, len(visible))
	for i, item := range visible {
		rowIdx := i + 1
		if d.cfg.keyFn != nil {
			keys = append(keys, d.cfg.keyFn(item))
		} else {
			keys = append(keys, "")
		}
		for _, col := range d.cfg.columns {
			colIdx := d.colMap[col]
			d.table.SetCell(rowIdx, colIdx, d.cfg.cellFn(item, col, pal, mono))
		}
	}

	d.ctrl.EndRedraw(keys)
	d.mountEmptyOrRows(len(visible), hasNS, hasRowFilter)
}

func (d *devicesTable[T]) mountEmptyOrRows(visibleCount int, hasNS, hasRowFilter bool) {
	if d.root == nil {
		return
	}
	wantEmpty := visibleCount == 0
	if wantEmpty {
		pal := ui.ActivePalette()
		mono := ui.IsMonochrome()
		if mono {
			d.emptyView.SetBackgroundColor(tcell.ColorDefault)
			d.emptyView.SetTextColor(tcell.ColorDefault)
		} else {
			d.emptyView.SetBackgroundColor(pal.CanvasBg)
			d.emptyView.SetTextColor(pal.StatusMuted)
		}
		msg := ""
		if (hasNS || hasRowFilter) && d.cfg.emptyFilteredFn != nil {
			msg = d.cfg.emptyFilteredFn()
		} else if d.cfg.emptyMsgFn != nil {
			msg = d.cfg.emptyMsgFn()
		}
		d.emptyView.SetText("\n " + msg)
	}

	if d.initializedRoot && d.showingEmpty == wantEmpty {
		return
	}
	d.initializedRoot = true
	d.showingEmpty = wantEmpty
	d.root.Clear()
	if wantEmpty {
		d.root.AddItem(d.table, 1, 0, true).
			AddItem(d.emptyView, 0, 1, false)
	} else {
		d.root.AddItem(d.table, 0, 1, true)
	}
}

func (d *devicesTable[T]) redraw() {
	d.applyItems()
	if d.app != nil {
		d.app.Refresh()
	}
}

func (d *devicesTable[T]) setExpanded(expanded bool) {
	if d.expanded == expanded {
		return
	}
	d.expanded = expanded
	d.updateTitle(len(d.displayed))
}

func (d *devicesTable[T]) updateTitle(count int) {
	if d.root == nil {
		return
	}
	var suffix string
	if d.app != nil && d.app.IsAPIDisconnected() {
		suffix = " " + ui.ErrorMarkup("[DISCONNECTED - Press R to reconnect]")
	}
	if d.expanded {
		suffix += ui.FormatExpandedSuffix()
	}
	if d.ctrl != nil {
		d.root.SetTitle(d.ctrl.FormatTitleWithScroll(d.cfg.title, d.cfg.icon, count, suffix))
	} else {
		d.root.SetTitle(fmt.Sprintf(" %s %s (%d)%s ", d.cfg.icon, d.cfg.title, count, suffix))
	}
}

func (d *devicesTable[T]) setNamespaceFilter(ns string) {
	if d.namespaceFilter == ns {
		return
	}
	d.namespaceFilter = ns
	d.applyItems()
}

func (d *devicesTable[T]) Layout(_ any)                 {}
func (d *devicesTable[T]) DrawHeader(_ any)             {}
func (d *devicesTable[T]) DrawBody(_ any)               {}
func (d *devicesTable[T]) DrawFooter(_ any)             {}
func (d *devicesTable[T]) Clear()                       {}
func (d *devicesTable[T]) GetTitle() string             { return d.cfg.title }
func (d *devicesTable[T]) GetRootView() tview.Primitive { return d.root }
func (d *devicesTable[T]) GetChildrenViews() []tview.Primitive {
	return []tview.Primitive{d.table}
}
func (d *devicesTable[T]) SetFocused(focused bool) { ui.SetFlexFocused(d.root, focused) }

// Page is the top-level [6] Devices view showing Summary, Device Pools & Slices, and Claims & Accelerator Pods.
type Page struct {
	app             *application.Application
	title           string
	root            *tview.Flex
	summary         *summaryPanel
	pools           *devicesTable[model.DevicePoolModel]
	claims          *devicesTable[model.DeviceConsumerModel]
	children        []tview.Primitive
	childPanels     []ui.Panel
	namespaceFilter string
	expandedSection string
	liveSnap        model.DevicesSnapshot
}

// New constructs the Devices top-level page controller.
func New(app *application.Application, title string) *Page {
	p := &Page{
		app:   app,
		title: title,
	}
	p.Layout(nil)
	return p
}

// Layout initializes the summary strip, Device Pools & Slices table, and Claims & Accelerator Pods table.
func (p *Page) Layout(_ any) {
	if p.root != nil {
		return
	}

	p.summary = newSummaryPanel(fmt.Sprintf(" %s  Summary ", ui.Icons.Lightning))

	p.pools = newDevicesTable(p.app, devicesTableConfig[model.DevicePoolModel]{
		title:     "Device Pools & Slices",
		icon:      ui.Icons.Lightning,
		columns:   []string{"NODE", "SOURCE", "RESOURCE / DRIVER", "POOL", "ALLOC/TOTAL", "TAINTS", "STATUS", "AGE"},
		expandCol: "RESOURCE / DRIVER",
		columnToKey: map[string]rune{
			"NODE":              'n',
			"SOURCE":            'o',
			"RESOURCE / DRIVER": 'r',
			"POOL":              'p',
			"ALLOC/TOTAL":       'a',
			"TAINTS":            't',
			"STATUS":            's',
			"AGE":               'g',
		},
		defaultSortCol: "NODE",
		defaultSortAsc: true,
		sortFn:         model.SortDevicePoolModelsBy,
		filterCellsFn: func(pool model.DevicePoolModel) []string {
			return []string{pool.NodeName, pool.Source, pool.Resource, pool.Pool, pool.Status}
		},
		keyFn: func(pool model.DevicePoolModel) string {
			return pool.Name
		},
		cellFn: renderDevicePoolCell,
		yamlInfoFn: func(pool model.DevicePoolModel) (string, any, string) {
			return fmt.Sprintf("Device Pool YAML: %s", pool.Name), pool.Raw, "No Kubernetes object available for this device pool"
		},
		yankTargetFn: func(pool model.DevicePoolModel) string {
			return pool.Name
		},
		emptyMsgFn: func() string {
			if !p.liveSnap.Summary.DRAAvailable {
				return "No extended accelerator resources or DRA ResourceSlices detected (DRA API unavailable / CPU-only cluster)."
			}
			return "No extended accelerator resources or DRA ResourceSlices found."
		},
		emptyFilteredFn: func() string {
			return "No device pools or ResourceSlices match the active filter (press ESC to clear)."
		},
		onExpand: func() {
			p.toggleExpand("devices")
		},
	})

	p.claims = newDevicesTable(p.app, devicesTableConfig[model.DeviceConsumerModel]{
		title:     "Claims & Accelerator Pods",
		icon:      ui.Icons.Plug,
		columns:   []string{"NS", "TYPE", "NAME", "CLASS / RESOURCE", "POD", "NODE", "DEVICES", "STATUS", "AGE"},
		expandCol: "NAME",
		columnToKey: map[string]rune{
			"NS":               'n',
			"TYPE":             't',
			"NAME":             'm',
			"CLASS / RESOURCE": 'r',
			"POD":              'p',
			"NODE":             'd',
			"DEVICES":          'c',
			"STATUS":           's',
			"AGE":              'g',
		},
		defaultSortCol: "NS",
		defaultSortAsc: true,
		sortFn:         model.SortDeviceConsumerModelsBy,
		filterMatchFn: func(c model.DeviceConsumerModel, nsLower string) bool {
			return strings.Contains(strings.ToLower(c.Namespace), nsLower)
		},
		filterCellsFn: func(c model.DeviceConsumerModel) []string {
			return []string{c.Namespace, c.Type, c.Name, c.ResourceClass, c.Driver, c.PodName, c.NodeName, c.Devices, c.Status}
		},
		keyFn: func(c model.DeviceConsumerModel) string {
			return c.Namespace + "/" + c.Type + "/" + c.Name + "/" + c.ResourceClass
		},
		cellFn: renderDeviceConsumerCell,
		yamlInfoFn: func(c model.DeviceConsumerModel) (string, any, string) {
			kind := "ResourceClaim"
			if c.Type == model.DeviceConsumerTypePod {
				kind = "Pod"
			}
			return fmt.Sprintf("%s YAML: %s/%s", kind, c.Namespace, c.Name), c.Raw, fmt.Sprintf("Claim %s/%s discovered via KSM (no cached Kubernetes object)", c.Namespace, c.Name)
		},
		onSelectFn: func(c model.DeviceConsumerModel) bool {
			if p.app == nil {
				return false
			}
			if c.PodName != "" {
				if client := p.app.GetK8sClient(); client != nil && client.Controller().HasObject("pod", c.Namespace, c.PodName) {
					p.app.NavigateToPodDetail(c.Namespace, c.PodName)
					return true
				}
			}
			p.claims.openYAMLModal(c)
			return true
		},
		yankTargetFn: func(c model.DeviceConsumerModel) string {
			return c.Namespace + "/" + c.Name
		},
		emptyMsgFn: func() string {
			if !p.liveSnap.Summary.DRAAvailable {
				return "No DRA ResourceClaims or accelerator-requesting Pods found (DRA API unavailable / CPU-only cluster)."
			}
			return "No active ResourceClaims or accelerator-requesting Pods found."
		},
		emptyFilteredFn: func() string {
			return "No claims or accelerator pods match the active filter (press ESC to clear)."
		},
		onExpand: func() {
			p.toggleExpand("claims")
		},
	})

	p.children = []tview.Primitive{p.pools.table, p.claims.table}
	p.childPanels = []ui.Panel{p.pools, p.claims}

	p.root = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(p.summary.GetRootView(), 3, 0, false).
		AddItem(p.pools.GetRootView(), 0, 1, true).
		AddItem(p.claims.GetRootView(), 0, 1, false)
}

// Run subscribes to namespace filter changes and registers the devices refresh handler.
func (p *Page) Run(_ context.Context) error {
	p.Layout(nil)
	if p.app != nil {
		p.app.AddNamespaceFilterListener(func(namespace string) {
			p.SetNamespaceFilter(namespace)
			p.app.Refresh()
		})
		if client := p.app.GetK8sClient(); client != nil {
			client.Controller().SetDevicesRefreshFunc(p.RefreshDevices)
		}
	}
	return nil
}

// RefreshDevices receives updated device snapshots from the k8s controller.
func (p *Page) RefreshDevices(_ context.Context, snap model.DevicesSnapshot) error {
	if p.app != nil {
		p.app.QueueUpdateDraw(func() {
			p.applySnapshot(snap)
		})
	} else {
		p.applySnapshot(snap)
	}
	return nil
}

func (p *Page) applySnapshot(snap model.DevicesSnapshot) {
	p.liveSnap = snap
	p.pools.setItems(snap.Pools)
	p.claims.setItems(snap.Consumers)
	p.renderSummary()
	if p.app != nil {
		p.app.Refresh()
	}
}

// SetNamespaceFilter updates the active namespace filter synced with the app header.
func (p *Page) SetNamespaceFilter(ns string) {
	trimmed := strings.TrimSpace(ns)
	if p.namespaceFilter == trimmed {
		return
	}
	p.namespaceFilter = trimmed
	p.pools.setNamespaceFilter(trimmed)
	p.claims.setNamespaceFilter(trimmed)
	p.renderSummary()
}

func (p *Page) renderSummary() {
	if p.summary == nil {
		return
	}
	nsLower := strings.ToLower(strings.TrimSpace(p.namespaceFilter))
	if nsLower == "" {
		p.summary.DrawBody(p.liveSnap.Summary)
		return
	}
	filteredConsumers := make([]model.DeviceConsumerModel, 0, len(p.liveSnap.Consumers))
	for _, c := range p.liveSnap.Consumers {
		if strings.Contains(strings.ToLower(c.Namespace), nsLower) {
			filteredConsumers = append(filteredConsumers, c)
		}
	}
	summary := model.ComputeDevicesSummary(p.liveSnap.Pools, filteredConsumers, p.liveSnap.DeviceClasses, p.liveSnap.Summary.DRAAvailable)
	p.summary.DrawBody(summary)
}

// IsFilterEditing reports whether any child table filter input is actively editing.
func (p *Page) IsFilterEditing() bool {
	return p.pools.ctrl.IsFilterEditing() || p.claims.ctrl.IsFilterEditing()
}

// IsExpanded reports whether a devices table is currently expanded to full height.
func (p *Page) IsExpanded() bool {
	return p.expandedSection != ""
}

// CollapseExpanded restores the split pools/claims layout if currently expanded.
func (p *Page) CollapseExpanded() {
	if p.expandedSection == "" {
		return
	}
	p.expandedSection = ""
	p.rebuildLayoutForExpand()
}

func (p *Page) toggleExpand(section string) {
	if p.expandedSection == section {
		p.expandedSection = ""
	} else {
		p.expandedSection = section
	}
	p.rebuildLayoutForExpand()
}

func (p *Page) rebuildLayoutForExpand() {
	if p.root == nil {
		return
	}
	p.pools.setExpanded(p.expandedSection == "devices")
	p.claims.setExpanded(p.expandedSection == "claims")

	p.root.Clear()
	switch p.expandedSection {
	case "devices":
		p.root.AddItem(p.pools.GetRootView(), 0, 1, true)
		if p.app != nil {
			p.app.Focus(p.pools.table)
		}
	case "claims":
		p.root.AddItem(p.claims.GetRootView(), 0, 1, true)
		if p.app != nil {
			p.app.Focus(p.claims.table)
		}
	default:
		p.root.AddItem(p.summary.GetRootView(), 3, 0, false)
		p.root.AddItem(p.pools.GetRootView(), 0, 1, true)
		p.root.AddItem(p.claims.GetRootView(), 0, 1, false)
	}

	if p.app != nil {
		p.app.UpdateFooterContext()
		p.app.Refresh()
	}
}

// HasEscapableState implements ui.EscapablePanel.
func (p *Page) HasEscapableState() bool {
	return p.pools.ctrl.HasEscapableState() || p.claims.ctrl.HasEscapableState() || p.expandedSection != ""
}

// HandleEscape implements ui.EscapablePanel.
func (p *Page) HandleEscape() bool {
	if p.pools.ctrl.HandleEscape() {
		return true
	}
	if p.claims.ctrl.HandleEscape() {
		return true
	}
	if p.expandedSection != "" {
		p.CollapseExpanded()
		return true
	}
	return false
}

func (p *Page) DrawHeader(_ any) {}
func (p *Page) DrawBody(data any) {
	if snap, ok := data.(model.DevicesSnapshot); ok {
		p.applySnapshot(snap)
	}
}
func (p *Page) DrawFooter(_ any)                    {}
func (p *Page) Clear()                              {}
func (p *Page) GetTitle() string                    { return p.title }
func (p *Page) GetRootView() tview.Primitive        { return p.root }
func (p *Page) GetChildrenViews() []tview.Primitive { return p.children }

// GetChildPanel returns the ordered child Panel for Tab focus highlighting.
func (p *Page) GetChildPanel(index int) ui.Panel {
	if index < 0 || index >= len(p.childPanels) {
		return nil
	}
	return p.childPanels[index]
}

func renderDevicePoolCell(pool model.DevicePoolModel, col string, pal theme.Palette, mono bool) *tview.TableCell {
	cellColor := func(c tcell.Color) tcell.Color {
		if mono {
			return tcell.ColorDefault
		}
		return c
	}

	var text string
	fg := cellColor(pal.DataSecondary)
	switch col {
	case "NODE":
		text = dashIfEmpty(pool.NodeName)
		fg = cellColor(pal.DataPrimary)
	case "SOURCE":
		text = dashIfEmpty(pool.Source)
	case "RESOURCE / DRIVER":
		text = dashIfEmpty(pool.Resource)
		fg = cellColor(pal.DataPrimary)
	case "POOL":
		text = dashIfEmpty(pool.Pool)
	case "ALLOC/TOTAL":
		text = fmt.Sprintf("%d/%d", pool.Allocated, pool.Total)
		if pool.Total > 0 && pool.Allocated >= pool.Total {
			fg = cellColor(pal.StatusWarning)
		}
	case "TAINTS":
		if pool.Tainted > 0 {
			text = fmt.Sprintf("%d", pool.Tainted)
			fg = cellColor(pal.StatusWarning)
		} else {
			text = "0"
			fg = cellColor(pal.StatusMuted)
		}
	case "STATUS":
		return deviceStatusCell(pool.Status, pal, mono)
	case "AGE":
		text = dashIfEmpty(pool.Age)
	default:
		text = "-"
	}

	return tview.NewTableCell(text).
		SetAlign(tview.AlignLeft).
		SetTextColor(fg)
}

func renderDeviceConsumerCell(c model.DeviceConsumerModel, col string, pal theme.Palette, mono bool) *tview.TableCell {
	cellColor := func(clr tcell.Color) tcell.Color {
		if mono {
			return tcell.ColorDefault
		}
		return clr
	}

	var text string
	fg := cellColor(pal.DataSecondary)
	switch col {
	case "NS":
		text = dashIfEmpty(c.Namespace)
	case "TYPE":
		text = dashIfEmpty(c.Type)
	case "NAME":
		text = dashIfEmpty(c.Name)
		fg = cellColor(pal.DataPrimary)
	case "CLASS / RESOURCE":
		text = dashIfEmpty(c.ResourceClass)
	case "POD":
		text = dashIfEmpty(c.PodName)
	case "NODE":
		text = dashIfEmpty(c.NodeName)
	case "DEVICES":
		if c.Devices != "" {
			text = c.Devices
		} else if c.RequestedCount > 0 {
			text = fmt.Sprintf("req:%d", c.RequestedCount)
		} else {
			text = "-"
		}
	case "STATUS":
		return deviceStatusCell(c.Status, pal, mono)
	case "AGE":
		text = dashIfEmpty(c.Age)
	default:
		text = "-"
	}

	return tview.NewTableCell(text).
		SetAlign(tview.AlignLeft).
		SetTextColor(fg)
}

func deviceStatusCell(status string, pal theme.Palette, mono bool) *tview.TableCell {
	text := dashIfEmpty(status)
	if mono {
		switch status {
		case "Pending", "Tainted", "Unschedulable", "CrashLoopBackOff", "Failed", "ImagePullBackOff":
			text = "!" + text
		}
		return tview.NewTableCell(text).SetAlign(tview.AlignLeft).SetTextColor(tcell.ColorDefault)
	}

	fg := pal.DataSecondary
	switch status {
	case "Active", "Available", "Bound", "Allocated", "Claimed", "Running":
		fg = pal.StatusOK
	case "Full", "Tainted", "Pending", "Unschedulable", "ContainerCreating":
		fg = pal.StatusWarning
	case "Failed", "CrashLoopBackOff", "ImagePullBackOff", "ErrImagePull":
		fg = pal.StatusError
	case "", "-":
		fg = pal.StatusMuted
	}
	return tview.NewTableCell(text).
		SetAlign(tview.AlignLeft).
		SetTextColor(fg)
}

func dashIfEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
