package btui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/vladimirvivien/ktop/internal/format"
	"github.com/vladimirvivien/ktop/internal/history"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	"github.com/vladimirvivien/ktop/ui/bt"
)

// EventsPage implements [7] Events with a summary strip, live event stream table,
// '[w]' warnings-only toggle, '[f]' live/pause freeze with pending badge, '/' filter,
// 'y' copy, 'g' direct jump to involved resource, and Event Inspector modal.
type EventsPage struct {
	table        *bt.TableModel
	namespace    string
	warningsOnly bool
	frozen       bool
	frozenItems  []snapshot.EventData
	frozenKeys   map[string]struct{}
	pendingCount int
	byKey        map[string]snapshot.EventData

	lastSnap  *snapshot.Snapshot
	lastTheme bt.Theme
	hasTheme  bool
}

// NewEventsPage constructs an EventsPage sorted newest-first.
func NewEventsPage() *EventsPage {
	cols := []bt.ColumnDef{
		{ID: "TYPE", Title: "TYPE", Width: 8, Priority: 0, SortHotkey: "t", DefaultVisible: true},
		{ID: "AGE", Title: "AGE", Width: 6, AlignRight: true, Priority: 0, SortHotkey: "a", DefaultVisible: true},
		{ID: "NS", Title: "NS", Width: 12, Priority: 1, SortHotkey: "n", DefaultVisible: true},
		{ID: "OBJECT", Title: "OBJECT", Width: 24, FlexWeight: 1, Priority: 0, SortHotkey: "o", DefaultVisible: true},
		{ID: "REASON", Title: "REASON", Width: 16, Priority: 0, SortHotkey: "r", DefaultVisible: true},
		{ID: "COUNT", Title: "CNT", Width: 5, AlignRight: true, Priority: 1, SortHotkey: "c", DefaultVisible: true},
		{ID: "MESSAGE", Title: "MESSAGE", Width: 30, FlexWeight: 2, Priority: 0, DefaultVisible: true},
	}

	return &EventsPage{
		table: bt.NewTableModel(cols, "AGE", false),
		byKey: make(map[string]snapshot.EventData),
	}
}

func (p *EventsPage) ID() string         { return "events" }
func (p *EventsPage) Title() string      { return "Events" }
func (p *EventsPage) ShortTitle() string { return "Evt" }
func (p *EventsPage) Key() string        { return "7" }

// SetNamespace scopes displayed events to ns.
func (p *EventsPage) SetNamespace(ns string) {
	p.namespace = ns
	p.syncRows()
}

func (p *EventsPage) IsEditing() bool { return p.table.IsEditing() }

func (p *EventsPage) HandleEscape() bool {
	if p.table.IsEditing() {
		p.table.HandleKey(tea.KeyPressMsg{Code: tea.KeyEsc})
		return true
	}
	if p.table.FilterQuery() != "" {
		p.table.SetFilter("")
		return true
	}
	if p.frozen {
		p.toggleFreeze()
		return true
	}
	return false
}

func (p *EventsPage) ApplySnapshot(snap *snapshot.Snapshot, _ *history.Store, _ bool) {
	p.lastSnap = snap
	if p.frozen {
		p.updatePendingCount(snap)
		return
	}
	p.syncRows()
}

func (p *EventsPage) StepAnimations() bool      { return false }
func (p *EventsPage) SnapAnimations()           {}
func (p *EventsPage) HasActiveAnimations() bool { return false }

func (p *EventsPage) toggleFreeze() {
	if !p.frozen {
		p.frozen = true
		p.pendingCount = 0
		p.frozenKeys = make(map[string]struct{})
		p.frozenItems = nil
		if p.lastSnap != nil && p.lastSnap.Events != nil {
			p.frozenItems = append(p.frozenItems, p.lastSnap.Events.Items...)
			for _, ev := range p.frozenItems {
				p.frozenKeys[eventKey(ev)] = struct{}{}
			}
		}
		return
	}
	p.frozen = false
	p.frozenItems = nil
	p.frozenKeys = nil
	p.pendingCount = 0
	p.syncRows()
}

func (p *EventsPage) updatePendingCount(snap *snapshot.Snapshot) {
	if !p.frozen || snap == nil || snap.Events == nil {
		return
	}
	pending := 0
	for _, ev := range snap.Events.Items {
		if _, exists := p.frozenKeys[eventKey(ev)]; !exists {
			pending++
		}
	}
	p.pendingCount = pending
}

func (p *EventsPage) HandleKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if !p.table.IsEditing() {
		switch msg.String() {
		case "w":
			p.warningsOnly = !p.warningsOnly
			p.syncRows()
			return true, nil
		case "f":
			p.toggleFreeze()
			return true, nil
		case "g":
			return true, p.jumpToInvolved()
		}
	}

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

func (p *EventsPage) handleAction(action bt.TableAction) tea.Cmd {
	switch action {
	case bt.TableActionSelect:
		return p.inspectSelected()
	case bt.TableActionYank:
		if item, ok := p.table.Selected(); ok {
			val := item.CopyText
			if val == "" {
				val = item.Key
			}
			return copyAndToastCmd("event", val)
		}
	}
	return nil
}

func (p *EventsPage) selectedEvent() (snapshot.EventData, bool) {
	item, ok := p.table.Selected()
	if !ok {
		return snapshot.EventData{}, false
	}
	ev, found := p.byKey[item.Key]
	return ev, found
}

func (p *EventsPage) inspectSelected() tea.Cmd {
	ev, ok := p.selectedEvent()
	if !ok {
		return nil
	}
	return func() tea.Msg {
		return OpenInspectorMsg{Target: InspectorTarget{
			Kind:      InspectorEvent,
			Namespace: ev.Namespace,
			Name:      ev.Name,
		}}
	}
}

func (p *EventsPage) jumpToInvolved() tea.Cmd {
	ev, ok := p.selectedEvent()
	if !ok {
		return nil
	}
	target, ok := inspectorTargetForEvent(ev)
	if !ok {
		return func() tea.Msg {
			return ToastMsg{
				Opts: bt.ToastOpts{
					Level:   bt.ToastInfo,
					Title:   "Cross-Tab Jump",
					Message: fmt.Sprintf("No inspector for %s/%s", emptyDash(ev.InvolvedKind), emptyDash(ev.InvolvedName)),
				},
				TTL: 2500 * time.Millisecond,
			}
		}
	}
	return func() tea.Msg {
		return OpenInspectorMsg{Target: target}
	}
}

func inspectorTargetForEvent(ev snapshot.EventData) (InspectorTarget, bool) {
	ns := ev.InvolvedNamespace
	if ns == "" {
		ns = ev.Namespace
	}
	name := ev.InvolvedName
	if name == "" {
		return InspectorTarget{}, false
	}
	switch ev.InvolvedKind {
	case "Pod":
		return InspectorTarget{Kind: InspectorPod, Namespace: ns, Name: name}, true
	case "Node":
		return InspectorTarget{Kind: InspectorNode, Name: name}, true
	case "Deployment", "StatefulSet", "DaemonSet", "Job":
		return InspectorTarget{Kind: InspectorWorkload, WorkloadKind: ev.InvolvedKind, Namespace: ns, Name: name}, true
	case "PersistentVolumeClaim":
		return InspectorTarget{Kind: InspectorPVC, Namespace: ns, Name: name}, true
	case "PersistentVolume":
		return InspectorTarget{Kind: InspectorPV, Name: name}, true
	case "Service":
		return InspectorTarget{Kind: InspectorService, Namespace: ns, Name: name}, true
	case "Ingress":
		return InspectorTarget{Kind: InspectorIngress, Namespace: ns, Name: name}, true
	case "ResourceSlice", "ResourceClaim":
		return InspectorTarget{Kind: InspectorDevice, WorkloadKind: ev.InvolvedKind, Namespace: ns, Name: name}, true
	default:
		return InspectorTarget{}, false
	}
}

func (p *EventsPage) HandleMouseClick(x, y, bodyW, bodyH int) tea.Cmd {
	summaryH := 3
	if y >= summaryH && y < bodyH {
		innerH := max(3, bodyH-summaryH-2)
		act := p.table.HandleMouseClick(y-summaryH-1, innerH, false)
		return p.handleAction(act)
	}
	return nil
}

func (p *EventsPage) HandleMouseWheel(_, y, _, bodyH int, up bool) tea.Cmd {
	if y >= 3 && y < bodyH {
		p.table.HandleMouseWheel(up)
	}
	return nil
}

func (p *EventsPage) RenderOverlay(theme bt.Theme, w, h int) string {
	if p.table.IsPickerOpen() {
		return p.table.RenderColumnPicker(theme, "Events", w, h)
	}
	return ""
}

func (p *EventsPage) KeyHints() []bt.KeyHint {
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
	wLbl := "warn"
	if p.warningsOnly {
		wLbl = "all"
	}
	fLbl := "pause"
	if p.frozen {
		fLbl = "resume"
	}
	return []bt.KeyHint{
		{Key: "w", Label: wLbl},
		{Key: "f", Label: fLbl},
		{Key: "g", Label: "jump"},
		{Key: "/", Label: "filter"},
		{Key: "y", Label: "copy"},
		{Key: "↵", Label: "detail"},
	}
}

func (p *EventsPage) View(theme bt.Theme, w, h int, snap *snapshot.Snapshot, _ *history.Store) string {
	if !p.hasTheme || p.lastTheme.Name != theme.Name || p.lastTheme.Monochrome != theme.Monochrome {
		p.lastTheme = theme
		p.hasTheme = true
		p.syncRows()
	}

	summaryH := 3
	tableH := max(5, h-summaryH)

	summary := p.renderSummaryBar(theme, w, summaryH, snap)
	tbl := p.renderEventsTable(theme, w, tableH)
	return summary + "\n" + tbl
}

func (p *EventsPage) renderSummaryBar(theme bt.Theme, w, h int, snap *snapshot.Snapshot) string {
	if snap == nil || snap.Events == nil {
		return bt.RenderPanel(theme, bt.PanelOpts{
			Title:  "Events Summary",
			Width:  w,
			Height: h,
		}, " "+theme.StyleFG(theme.Muted).Render("Waiting for cluster events..."))
	}
	es := snap.Events.Summary
	warnColor := theme.OK
	if es.WarningCount > 0 {
		warnColor = theme.Warn
	}

	var badges []string
	if p.warningsOnly {
		badges = append(badges, theme.StyleFG(theme.Warn).Bold(true).Render("[WARN ONLY]"))
	}
	if p.frozen {
		badge := "[PAUSED]"
		if p.pendingCount > 0 {
			badge = fmt.Sprintf("[PAUSED +%d new]", p.pendingCount)
		}
		badges = append(badges, theme.StyleFG(theme.Accent).Bold(true).Render(badge))
	}
	badgeStr := ""
	if len(badges) > 0 {
		badgeStr = "  " + strings.Join(badges, " ")
	}

	topReason := "none"
	if es.TopReason != "" {
		topReason = fmt.Sprintf("%s (%d)", es.TopReason, es.TopReasonCount)
	}
	line := fmt.Sprintf(" %s %d · %s %s · %s %d · %s %s%s",
		theme.StyleFG(theme.Muted).Render("Total"),
		es.Total,
		theme.StyleFG(theme.Muted).Render("Warnings"),
		theme.StyleFG(warnColor).Bold(es.WarningCount > 0).Render(fmt.Sprintf("%d", es.WarningCount)),
		theme.StyleFG(theme.Muted).Render("Normal"),
		es.NormalCount,
		theme.StyleFG(theme.Muted).Render("Top Reason"),
		theme.StyleFG(theme.Text).Render(topReason),
		badgeStr,
	)

	right := "LIVE"
	if p.frozen {
		right = "PAUSED"
	}
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:      "Events Summary",
		RightTitle: right,
		Width:      w,
		Height:     h,
	}, line)
}

func (p *EventsPage) renderEventsTable(theme bt.Theme, w, h int) string {
	vis, tot := p.table.Count()
	title := fmt.Sprintf("Events (%d)", vis)
	if vis != tot {
		title = fmt.Sprintf("Events (%d/%d)", vis, tot)
	}
	if p.warningsOnly {
		title += " [Warnings]"
	}
	if p.frozen {
		title += " [PAUSED]"
	}
	if p.table.FilterQuery() != "" {
		title += fmt.Sprintf(" [/%s]", p.table.FilterQuery())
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

	body := p.table.View(theme, max(16, w-2), max(2, h-2), true, false, "No matching Kubernetes events")
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:       title,
		RightTitle:  fmt.Sprintf("sort %s %s", sortCol, arrow),
		FooterLeft:  footerLeft,
		FooterRight: fmt.Sprintf("%d/%d", vis, tot),
		Width:       w,
		Height:      h,
		Focused:     true,
	}, body)
}

func (p *EventsPage) syncRows() {
	var src []snapshot.EventData
	if p.frozen {
		src = p.frozenItems
	} else if p.lastSnap != nil && p.lastSnap.Events != nil {
		src = p.lastSnap.Events.Items
	}
	if len(src) == 0 {
		p.byKey = make(map[string]snapshot.EventData)
		p.table.SetItems(nil)
		return
	}
	theme := p.lastTheme
	if !p.hasTheme {
		theme = bt.ResolveTheme(bt.ThemeDark, true)
	}

	list := make([]snapshot.EventData, 0, len(src))
	for _, ev := range src {
		evNS := ev.Namespace
		if evNS == "" {
			evNS = ev.InvolvedNamespace
		}
		if !matchesNamespace(p.namespace, evNS) {
			continue
		}
		if p.warningsOnly && !strings.EqualFold(ev.Type, "Warning") {
			continue
		}
		list = append(list, ev)
	}

	sortCol, asc := p.table.SortState()
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		var less bool
		switch sortCol {
		case "TYPE":
			less = a.Type < b.Type
		case "NS":
			less = a.Namespace < b.Namespace
		case "OBJECT":
			less = a.InvolvedKind+"/"+a.InvolvedName < b.InvolvedKind+"/"+b.InvolvedName
		case "REASON":
			less = a.Reason < b.Reason
		case "COUNT":
			less = a.Count < b.Count
		default: // AGE: ascending = oldest first, descending = newest first
			less = a.LastSeen.Before(b.LastSeen)
		}
		if !asc {
			return !less
		}
		return less
	})

	p.byKey = make(map[string]snapshot.EventData, len(list))
	items := make([]bt.TableItem, 0, len(list))
	for _, ev := range list {
		key := eventKey(ev)
		p.byKey[key] = ev

		isWarn := strings.EqualFold(ev.Type, "Warning")
		typeBadge := theme.StyleFG(theme.OK).Render("● Norm")
		if isWarn {
			typeBadge = theme.StyleFG(theme.Warn).Bold(true).Render("▲ Warn")
		}
		age := "—"
		if !ev.LastSeen.IsZero() {
			age = format.Uptime(ev.LastSeen)
		}
		obj := ev.InvolvedName
		if ev.InvolvedKind != "" {
			obj = ev.InvolvedKind + "/" + ev.InvolvedName
		}
		cnt := ev.Count
		if cnt <= 0 {
			cnt = 1
		}
		reasonStyle := theme.StyleFG(theme.Text)
		if isWarn {
			reasonStyle = theme.StyleFG(theme.Warn).Bold(true)
		}

		items = append(items, bt.TableItem{
			Key:        key,
			SearchText: strings.ToLower(ev.Type + " " + ev.Namespace + " " + obj + " " + ev.Reason + " " + ev.Message + " " + ev.Source),
			CopyText:   fmt.Sprintf("[%s] %s %s/%s: %s", ev.Type, ev.Reason, ev.Namespace, obj, ev.Message),
			Cells: map[string]string{
				"TYPE":    typeBadge,
				"AGE":     theme.StyleFG(theme.Muted).Render(age),
				"NS":      theme.StyleFG(theme.Muted).Render(emptyDash(ev.Namespace)),
				"OBJECT":  theme.StyleFG(theme.Text).Render(emptyDash(obj)),
				"REASON":  reasonStyle.Render(emptyDash(ev.Reason)),
				"COUNT":   theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%d", cnt)),
				"MESSAGE": theme.StyleFG(theme.Muted).Render(ev.Message),
			},
		})
	}
	p.table.SetItems(items)
}

func eventKey(ev snapshot.EventData) string {
	if ev.UID != "" {
		return ev.UID
	}
	return ev.Namespace + "/" + ev.Name
}
