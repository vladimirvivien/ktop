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

type networkPane int

const (
	netServices networkPane = iota
	netIngresses
	netPaneCount
)

// NetworkPage implements [6] Network with a live RX/TX + drop/error summary bar
// and equal-height Services (EndpointSlice readiness, zero-endpoint alerts) and
// Ingresses tables with '[x]' expand and Service/Ingress Inspector modal drill-down.
type NetworkPage struct {
	tables    [netPaneCount]*bt.TableModel
	focus     networkPane
	expanded  bool
	namespace string
	lastSnap  *snapshot.Snapshot
	lastTheme bt.Theme
	hasTheme  bool
}

// NewNetworkPage constructs a NetworkPage with Services and Ingresses tables.
func NewNetworkPage() *NetworkPage {
	svcCols := []bt.ColumnDef{
		{ID: "NS", Title: "NS", Width: 12, Priority: 1, SortHotkey: "n", DefaultVisible: true},
		{ID: "NAME", Title: "SERVICE", Width: 20, FlexWeight: 2, Priority: 0, SortHotkey: "s", DefaultVisible: true},
		{ID: "TYPE", Title: "TYPE", Width: 12, Priority: 0, SortHotkey: "t", DefaultVisible: true},
		{ID: "CLUSTERIP", Title: "CLUSTER-IP", Width: 15, Priority: 1, DefaultVisible: true},
		{ID: "EXTERNAL", Title: "EXTERNAL", Width: 15, Priority: 2, DefaultVisible: true},
		{ID: "PORTS", Title: "PORTS", Width: 14, Priority: 1, DefaultVisible: true},
		{ID: "ENDPOINTS", Title: "ENDPTS", Width: 10, AlignRight: true, Priority: 0, SortHotkey: "e", DefaultVisible: true},
		{ID: "AGE", Title: "AGE", Width: 5, AlignRight: true, Priority: 1, SortHotkey: "a", DefaultVisible: true},
	}

	ingCols := []bt.ColumnDef{
		{ID: "NS", Title: "NS", Width: 12, Priority: 1, SortHotkey: "n", DefaultVisible: true},
		{ID: "NAME", Title: "INGRESS", Width: 20, FlexWeight: 1, Priority: 0, SortHotkey: "i", DefaultVisible: true},
		{ID: "CLASS", Title: "CLASS", Width: 10, Priority: 1, DefaultVisible: true},
		{ID: "HOSTS", Title: "HOSTS", Width: 24, FlexWeight: 2, Priority: 0, DefaultVisible: true},
		{ID: "ADDRESS", Title: "ADDRESS", Width: 15, Priority: 1, DefaultVisible: true},
		{ID: "PORTS", Title: "PORTS", Width: 9, Priority: 2, DefaultVisible: true},
		{ID: "AGE", Title: "AGE", Width: 5, AlignRight: true, Priority: 1, SortHotkey: "a", DefaultVisible: true},
	}

	return &NetworkPage{
		tables: [netPaneCount]*bt.TableModel{
			bt.NewTableModel(svcCols, "NAME", true),
			bt.NewTableModel(ingCols, "NAME", true),
		},
		focus: netServices,
	}
}

func (p *NetworkPage) ID() string         { return "network" }
func (p *NetworkPage) Title() string      { return "Network" }
func (p *NetworkPage) ShortTitle() string { return "Net" }
func (p *NetworkPage) Key() string        { return "6" }

// SetNamespace scopes displayed Services and Ingresses to ns.
func (p *NetworkPage) SetNamespace(ns string) {
	p.namespace = ns
	p.syncRows()
}

func (p *NetworkPage) activeTable() *bt.TableModel {
	return p.tables[p.focus]
}

func (p *NetworkPage) IsEditing() bool {
	return p.activeTable().IsEditing()
}

func (p *NetworkPage) HandleEscape() bool {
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

func (p *NetworkPage) ApplySnapshot(snap *snapshot.Snapshot, _ *history.Store, _ bool) {
	p.lastSnap = snap
	p.syncRows()
}

func (p *NetworkPage) StepAnimations() bool      { return false }
func (p *NetworkPage) SnapAnimations()           {}
func (p *NetworkPage) HasActiveAnimations() bool { return false }

func (p *NetworkPage) HandleKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	tm := p.activeTable()
	if !tm.IsEditing() {
		switch msg.String() {
		case "tab":
			p.expanded = false
			p.focus = (p.focus + 1) % netPaneCount
			return true, nil
		case "shift+tab":
			p.expanded = false
			p.focus = (p.focus - 1 + netPaneCount) % netPaneCount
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

func (p *NetworkPage) handleAction(action bt.TableAction) tea.Cmd {
	tm := p.activeTable()
	switch action {
	case bt.TableActionExpand:
		p.expanded = !p.expanded
	case bt.TableActionSelect:
		item, ok := tm.Selected()
		if !ok {
			return nil
		}
		ns, name, _ := strings.Cut(item.Key, "/")
		kind := InspectorService
		if p.focus == netIngresses {
			kind = InspectorIngress
		}
		return func() tea.Msg {
			return OpenInspectorMsg{Target: InspectorTarget{
				Kind:      kind,
				Namespace: ns,
				Name:      name,
			}}
		}
	case bt.TableActionYank:
		if item, ok := tm.Selected(); ok {
			val := item.CopyText
			if val == "" {
				val = item.Key
			}
			return copyAndToastCmd("network/"+val, val)
		}
	}
	return nil
}

func (p *NetworkPage) paneRects(bodyW, bodyH int) (summaryH int, rects [netPaneCount]Rect) {
	if p.expanded {
		rects[p.focus] = Rect{0, 0, bodyW, bodyH}
		return 0, rects
	}
	summaryH = 3
	remH := max(6, bodyH-summaryH)
	topH := remH / 2
	botH := remH - topH
	rects[netServices] = Rect{0, summaryH, bodyW, topH}
	rects[netIngresses] = Rect{0, summaryH + topH, bodyW, botH}
	return summaryH, rects
}

func (p *NetworkPage) HandleMouseClick(x, y, bodyW, bodyH int) tea.Cmd {
	_, rects := p.paneRects(bodyW, bodyH)
	for i := networkPane(0); i < netPaneCount; i++ {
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

func (p *NetworkPage) HandleMouseWheel(x, y, bodyW, bodyH int, up bool) tea.Cmd {
	_, rects := p.paneRects(bodyW, bodyH)
	for i := networkPane(0); i < netPaneCount; i++ {
		if rects[i].Contains(x, y) {
			p.focus = i
			p.tables[i].HandleMouseWheel(up)
			return nil
		}
	}
	return nil
}

func (p *NetworkPage) RenderOverlay(theme bt.Theme, w, h int) string {
	tm := p.activeTable()
	if tm.IsPickerOpen() {
		title := "Services"
		if p.focus == netIngresses {
			title = "Ingresses"
		}
		return tm.RenderColumnPicker(theme, title, w, h)
	}
	return ""
}

func (p *NetworkPage) KeyHints() []bt.KeyHint {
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

func (p *NetworkPage) View(theme bt.Theme, w, h int, snap *snapshot.Snapshot, _ *history.Store) string {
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
	top := p.renderPane(theme, netServices, rects[netServices].W, rects[netServices].H)
	bot := p.renderPane(theme, netIngresses, rects[netIngresses].W, rects[netIngresses].H)
	return summary + "\n" + top + "\n" + bot
}

func (p *NetworkPage) renderSummaryBar(theme bt.Theme, w, h int, snap *snapshot.Snapshot) string {
	if snap == nil || snap.Network == nil {
		return bt.RenderPanel(theme, bt.PanelOpts{
			Title:  "Network Summary",
			Width:  w,
			Height: h,
		}, " "+theme.StyleFG(theme.Muted).Render("Waiting for network snapshot..."))
	}
	ns := snap.Network.Summary
	epColor := theme.OK
	if ns.ZeroEndpointServices > 0 {
		epColor = theme.Warn
	}
	errColor := theme.OK
	if ns.DropsPerSec > 0 || ns.ErrorsPerSec > 0 {
		errColor = theme.Warn
	}

	rx := ns.ClusterRxRateBytesPerS
	tx := ns.ClusterTxRateBytesPerS
	if rx == 0 && tx == 0 {
		rx = snap.Summary.NetworkRxRateBytesPerS
		tx = snap.Summary.NetworkTxRateBytesPerS
	}

	hasTraffic := ns.HasMetrics || rx > 0 || tx > 0 || strings.EqualFold(snap.Cluster.MetricsSource, "prometheus")
	parts := []string{
		fmt.Sprintf("%s %d", theme.StyleFG(theme.Muted).Render("Services"), ns.ServicesTotal),
		fmt.Sprintf("%s %s",
			theme.StyleFG(theme.Muted).Render("0-Endpoint"),
			theme.StyleFG(epColor).Bold(ns.ZeroEndpointServices > 0).Render(fmt.Sprintf("%d", ns.ZeroEndpointServices))),
		fmt.Sprintf("%s %d", theme.StyleFG(theme.Muted).Render("Ingresses"), ns.IngressesTotal),
	}
	rightTitle := ""
	if hasTraffic {
		parts = append(parts,
			fmt.Sprintf("%s %s %s",
				theme.StyleFG(theme.Muted).Render("Traffic"),
				theme.StyleFG(theme.RxColor).Render("↓"+format.BytesRate(rx)),
				theme.StyleFG(theme.TxColor).Render("↑"+format.BytesRate(tx))),
			fmt.Sprintf("%s drops %s/s · errs %s/s",
				theme.StyleFG(theme.Muted).Render("Health"),
				theme.StyleFG(errColor).Render(formatCompactRate(ns.DropsPerSec)),
				theme.StyleFG(errColor).Render(formatCompactRate(ns.ErrorsPerSec))),
		)
		rightTitle = fmt.Sprintf("↓%s · ↑%s", format.BytesRate(rx), format.BytesRate(tx))
	} else {
		parts = append(parts, theme.StyleFG(theme.Muted).Render("Traffic n/a (requires Prometheus)"))
	}
	line := " " + strings.Join(parts, theme.StyleFG(theme.Subtle).Render(" · "))

	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:      "Network Summary",
		RightTitle: rightTitle,
		Width:      w,
		Height:     h,
	}, line)
}

func (p *NetworkPage) renderPane(theme bt.Theme, pane networkPane, w, h int) string {
	tm := p.tables[pane]
	vis, tot := tm.Count()
	baseTitle := "Services"
	empty := "No Services found"
	if pane == netIngresses {
		baseTitle = "Ingresses"
		empty = "No Ingresses found"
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

func (p *NetworkPage) syncRows() {
	if p.lastSnap == nil || p.lastSnap.Network == nil {
		for _, tm := range p.tables {
			tm.SetItems(nil)
		}
		return
	}
	theme := p.lastTheme
	if !p.hasTheme {
		theme = bt.ResolveTheme(bt.ThemeDark, true)
	}
	p.rebuildServices(p.lastSnap.Network.Services, theme)
	p.rebuildIngresses(p.lastSnap.Network.Ingresses, theme)
}

func (p *NetworkPage) rebuildServices(src []snapshot.ServiceData, theme bt.Theme) {
	tm := p.tables[netServices]
	list := make([]snapshot.ServiceData, 0, len(src))
	for _, svc := range src {
		if !matchesNamespace(p.namespace, svc.Namespace) {
			continue
		}
		list = append(list, svc)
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
		case "ENDPOINTS":
			less = a.ReadyEndpoints < b.ReadyEndpoints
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
	for _, svc := range list {
		epText := "—"
		epStyle := theme.StyleFG(theme.Muted)
		switch {
		case svc.Selectorless:
			epText = "none"
			epStyle = theme.StyleFG(theme.Subtle)
		case svc.HasEndpointAlert:
			epText = fmt.Sprintf("▲ %d/%d", svc.ReadyEndpoints, svc.TotalEndpoints)
			epStyle = theme.StyleFG(theme.Warn).Bold(true)
		case svc.HasEndpoints:
			epText = fmt.Sprintf("%d/%d", svc.ReadyEndpoints, svc.TotalEndpoints)
			if svc.ReadyEndpoints < svc.TotalEndpoints {
				epStyle = theme.StyleFG(theme.Warn)
			} else {
				epStyle = theme.StyleFG(theme.OK)
			}
		}

		items = append(items, bt.TableItem{
			Key:        svc.Namespace + "/" + svc.Name,
			SearchText: strings.ToLower(svc.Namespace + " " + svc.Name + " " + svc.Type + " " + svc.ClusterIP + " " + svc.ExternalIP + " " + svc.Ports),
			CopyText:   svc.Namespace + "/" + svc.Name,
			Cells: map[string]string{
				"NS":        theme.StyleFG(theme.Muted).Render(svc.Namespace),
				"NAME":      theme.StyleFG(theme.Text).Render(svc.Name),
				"TYPE":      theme.StyleFG(theme.Accent).Render(svc.Type),
				"CLUSTERIP": theme.StyleFG(theme.Muted).Render(emptyDash(svc.ClusterIP)),
				"EXTERNAL":  theme.StyleFG(theme.Muted).Render(emptyDash(svc.ExternalIP)),
				"PORTS":     theme.StyleFG(theme.Muted).Render(emptyDash(svc.Ports)),
				"ENDPOINTS": epStyle.Render(epText),
				"AGE":       theme.StyleFG(theme.Muted).Render(emptyDash(svc.Age)),
			},
		})
	}
	tm.SetItems(items)
}

func (p *NetworkPage) rebuildIngresses(src []snapshot.IngressData, theme bt.Theme) {
	tm := p.tables[netIngresses]
	list := make([]snapshot.IngressData, 0, len(src))
	for _, ing := range src {
		if !matchesNamespace(p.namespace, ing.Namespace) {
			continue
		}
		list = append(list, ing)
	}
	sortCol, asc := tm.SortState()
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		var less bool
		switch sortCol {
		case "NS":
			less = a.Namespace < b.Namespace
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
	for _, ing := range list {
		hosts := strings.Join(ing.Hosts, ", ")
		items = append(items, bt.TableItem{
			Key:        ing.Namespace + "/" + ing.Name,
			SearchText: strings.ToLower(ing.Namespace + " " + ing.Name + " " + ing.ClassName + " " + hosts + " " + ing.Address),
			CopyText:   ing.Namespace + "/" + ing.Name,
			Cells: map[string]string{
				"NS":      theme.StyleFG(theme.Muted).Render(ing.Namespace),
				"NAME":    theme.StyleFG(theme.Text).Render(ing.Name),
				"CLASS":   theme.StyleFG(theme.Accent).Render(emptyDash(ing.ClassName)),
				"HOSTS":   theme.StyleFG(theme.Text).Render(emptyDash(hosts)),
				"ADDRESS": theme.StyleFG(theme.Muted).Render(emptyDash(ing.Address)),
				"PORTS":   theme.StyleFG(theme.Muted).Render(emptyDash(ing.Ports)),
				"AGE":     theme.StyleFG(theme.Muted).Render(emptyDash(ing.Age)),
			},
		})
	}
	tm.SetItems(items)
}
