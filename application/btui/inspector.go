package btui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/vladimirvivien/ktop/internal/format"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	"github.com/vladimirvivien/ktop/ui/bt"
)

// InspectorKind identifies the resource type displayed in the floating InspectorModal.
type InspectorKind uint8

const (
	InspectorPod InspectorKind = iota
	InspectorNode
)

// InspectorTarget identifies a specific Kubernetes resource to inspect.
type InspectorTarget struct {
	Kind      InspectorKind
	Namespace string
	Name      string
}

type inspectorTab int

const (
	inspTabInfo inspectorTab = iota
	inspTabSecond
	inspTabEvents
	inspTabYAML
	inspTabCount
)

// InspectorModal is the single floating inspector overlay supporting Node and Pod
// inspection with inline single-modal Node -> Pod drill-down and a "<- Back" crumb.
type InspectorModal struct {
	target     InspectorTarget
	parent     *InspectorTarget // non-nil when swapped inline from Node -> Pod
	tab        inspectorTab
	podRowIdx  int
	scrollLine int

	yamlLookup YAMLResolver
	yamlCache  map[string]string
}

// NewInspectorModal opens an InspectorModal focused on target.
func NewInspectorModal(target InspectorTarget, yamlLookup YAMLResolver) *InspectorModal {
	return &InspectorModal{
		target:     target,
		tab:        inspTabInfo,
		yamlLookup: yamlLookup,
		yamlCache:  make(map[string]string),
	}
}

func (im *InspectorModal) tabLabels() []string {
	if im.target.Kind == InspectorNode {
		return []string{"Info", "Pods", "Events", "YAML"}
	}
	return []string{"Info", "Containers", "Events", "YAML"}
}

// HandleKey processes keyboard input while the modal is open. Returns closed=true
// when ESC closes the modal completely.
func (im *InspectorModal) HandleKey(k string, snap *snapshot.Snapshot) (closed bool, cmd tea.Cmd) {
	switch k {
	case "esc", "q":
		if im.parent != nil {
			im.target = *im.parent
			im.parent = nil
			im.tab = inspTabSecond
			im.scrollLine = 0
			return false, nil
		}
		return true, nil
	case "tab", "right", "l":
		im.tab = (im.tab + 1) % inspTabCount
		im.scrollLine = 0
	case "shift+tab", "left", "h":
		im.tab = (im.tab - 1 + inspTabCount) % inspTabCount
		im.scrollLine = 0
	case "1":
		im.tab = inspTabInfo
		im.scrollLine = 0
	case "2":
		im.tab = inspTabSecond
		im.scrollLine = 0
	case "3":
		im.tab = inspTabEvents
		im.scrollLine = 0
	case "4":
		im.tab = inspTabYAML
		im.scrollLine = 0
	case "up", "k":
		if im.target.Kind == InspectorNode && im.tab == inspTabSecond {
			if im.podRowIdx > 0 {
				im.podRowIdx--
			}
		} else if im.scrollLine > 0 {
			im.scrollLine--
		}
	case "down", "j":
		if im.target.Kind == InspectorNode && im.tab == inspTabSecond {
			pods := nodePods(snap, im.target.Name)
			if im.podRowIdx < len(pods)-1 {
				im.podRowIdx++
			}
		} else {
			im.scrollLine++
		}
	case "enter":
		if im.target.Kind == InspectorNode && im.tab == inspTabSecond {
			pods := nodePods(snap, im.target.Name)
			if im.podRowIdx >= 0 && im.podRowIdx < len(pods) {
				parentCopy := im.target
				im.parent = &parentCopy
				im.target = InspectorTarget{
					Kind:      InspectorPod,
					Namespace: pods[im.podRowIdx].Namespace,
					Name:      pods[im.podRowIdx].Name,
				}
				im.tab = inspTabInfo
				im.scrollLine = 0
			}
		}
	}
	return false, nil
}

// HandleMouseClick processes left-clicks inside or outside the centered modal.
func (im *InspectorModal) HandleMouseClick(x, y, screenW, screenH int, snap *snapshot.Snapshot) (closed bool, cmd tea.Cmd) {
	mr := computeModalRect(screenW, screenH)
	if !mr.Contains(x, y) {
		return true, nil
	}

	relX := x - mr.X
	relY := y - mr.Y

	// Top border close hint ("esc ✕") on the right edge.
	if relY == 0 && relX >= mr.W-9 {
		return im.HandleKey("esc", snap)
	}

	// Row 1 inside the modal holds the internal pill tabs.
	if relY == 1 {
		if idx, ok := hitTestModalPills(relX, im.tabLabels()); ok {
			im.tab = inspectorTab(idx)
			im.scrollLine = 0
		}
		return false, nil
	}

	// Node [Pods] table row click (rows start at relY >= 5: border+pills+sep+header+divider).
	if im.target.Kind == InspectorNode && im.tab == inspTabSecond && relY >= 5 {
		row := relY - 5
		pods := nodePods(snap, im.target.Name)
		if row >= 0 && row < len(pods) {
			if row == im.podRowIdx {
				return im.HandleKey("enter", snap)
			}
			im.podRowIdx = row
		}
	}
	return false, nil
}

// HandleMouseWheel scrolls the active modal tab or Node Pods list.
func (im *InspectorModal) HandleMouseWheel(up bool) {
	if up {
		if im.target.Kind == InspectorNode && im.tab == inspTabSecond {
			if im.podRowIdx > 0 {
				im.podRowIdx--
			}
		} else if im.scrollLine > 0 {
			im.scrollLine--
		}
	} else {
		if im.target.Kind == InspectorNode && im.tab == inspTabSecond {
			im.podRowIdx++
		} else {
			im.scrollLine++
		}
	}
}

func (im *InspectorModal) KeyHints() []bt.KeyHint {
	hints := []bt.KeyHint{
		{Key: "1-4/tab", Label: "section"},
		{Key: "↑/↓", Label: "scroll"},
	}
	if im.target.Kind == InspectorNode && im.tab == inspTabSecond {
		hints = append(hints, bt.KeyHint{Key: "enter", Label: "inspect pod"})
	}
	if im.parent != nil {
		hints = append(hints, bt.KeyHint{Key: "esc", Label: "back"})
	} else {
		hints = append(hints, bt.KeyHint{Key: "esc", Label: "close"})
	}
	return hints
}

func computeModalRect(screenW, screenH int) Rect {
	mw := clampInt(screenW*82/100, 56, min(116, max(56, screenW-4)))
	mh := clampInt(screenH*76/100, 14, min(32, max(14, screenH-4)))
	return Rect{
		X: max(0, (screenW-mw)/2),
		Y: max(0, (screenH-mh)/2),
		W: mw,
		H: mh,
	}
}

// View renders the floating InspectorModal box sized proportionally to screenW x screenH.
func (im *InspectorModal) View(theme bt.Theme, screenW, screenH int, snap *snapshot.Snapshot) string {
	mr := computeModalRect(screenW, screenH)
	innerW := max(16, mr.W-2)
	bodyH := max(4, mr.H-4) // border(2) + pills(1) + sep(1)

	title := ""
	if im.target.Kind == InspectorNode {
		title = "Node: " + im.target.Name
	} else {
		title = fmt.Sprintf("Pod: %s/%s", im.target.Namespace, im.target.Name)
	}
	if im.parent != nil {
		title = fmt.Sprintf("← %s › %s", im.parent.Name, title)
	}

	pills := renderModalPills(theme, im.tabLabels(), im.tab)
	sep := theme.StyleFG(theme.Border).Render(strings.Repeat("─", innerW))

	var body string
	if im.target.Kind == InspectorNode {
		body = im.renderNodeBody(theme, snap, innerW, bodyH)
	} else {
		body = im.renderPodBody(theme, snap, innerW, bodyH)
	}

	content := pills + "\n" + sep + "\n" + body
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:       title,
		RightTitle:  "esc ✕",
		FooterLeft:  "1-4 section · ↑/↓ scroll",
		FooterRight: im.footerRight(),
		Width:       mr.W,
		Height:      mr.H,
		Focused:     true,
	}, content)
}

func (im *InspectorModal) footerRight() string {
	if im.parent != nil {
		return "esc ← back"
	}
	return "esc close"
}

func (im *InspectorModal) renderNodeBody(theme bt.Theme, snap *snapshot.Snapshot, innerW, bodyH int) string {
	n, ok := findNode(snap, im.target.Name)
	if !ok {
		return " " + theme.StyleFG(theme.Muted).Render("Node no longer present in snapshot.")
	}

	switch im.tab {
	case inspTabInfo:
		cpuPct := safeRatio(float64(n.UsageCPUMillis), float64(n.AllocatableCPUMillis)) * 100
		memPct := safeRatio(float64(n.UsageMemoryBytes), float64(n.AllocatableMemoryBytes)) * 100
		pressures := "none"
		if len(n.Pressures) > 0 {
			pressures = strings.Join(n.Pressures, ", ")
		}
		roles := "worker"
		if len(n.Roles) > 0 {
			roles = strings.Join(n.Roles, ",")
		}
		lines := []string{
			fmt.Sprintf(" %s  %s · Roles: %s · IP: %s · Age: %s · Pods: %d",
				theme.StyleFG(theme.OK).Bold(true).Render("● "+n.Status),
				theme.StyleFG(theme.Text).Bold(true).Render(n.Name),
				roles, emptyDash(n.InternalIP), emptyDash(n.TimeSinceStart), n.PodsCount),
			"",
			fmt.Sprintf(" %-12s %s / %s cores (%.1f%%) · req %s",
				theme.StyleFG(theme.Muted).Render("CPU"),
				format.Cores(n.UsageCPUMillis), format.Cores(n.AllocatableCPUMillis), cpuPct, format.Cores(n.RequestedCPUMillis)),
			fmt.Sprintf(" %-12s %s / %s (%.1f%%) · req %s",
				theme.StyleFG(theme.Muted).Render("Memory"),
				format.Bytes(n.UsageMemoryBytes), format.Bytes(n.AllocatableMemoryBytes), memPct, format.Bytes(n.RequestedMemoryBytes)),
			fmt.Sprintf(" %-12s CPU %.1f%% · MEM %.1f%% · IO %.1f%%",
				theme.StyleFG(theme.Muted).Render("PSI Stalls"),
				n.PSI.CPUStallPct, n.PSI.MemStallPct, n.PSI.IOStallPct),
			fmt.Sprintf(" %-12s %s · Cordoned: %v · Taints: %d · Vols: %d",
				theme.StyleFG(theme.Muted).Render("Conditions"),
				pressures, n.Unschedulable, n.TaintCount, n.VolumesInUse),
			fmt.Sprintf(" %-12s Kubelet %s · %s (%s) · %s",
				theme.StyleFG(theme.Muted).Render("System"),
				emptyDash(n.KubeletVersion), emptyDash(n.OSImage), emptyDash(n.Architecture), emptyDash(n.ContainerRuntimeVersion)),
		}
		return sliceScroll(lines, im.scrollLine, bodyH)

	case inspTabSecond:
		pods := nodePods(snap, n.Name)
		if im.podRowIdx >= len(pods) && len(pods) > 0 {
			im.podRowIdx = len(pods) - 1
		}
		cols := []bt.TableColumn{
			{Title: "NS", Width: 12, Priority: 1},
			{Title: "POD", Width: 24, FlexWeight: 2, Priority: 0},
			{Title: "STATUS", Width: 14, Priority: 0},
			{Title: "CPU", Width: 7, AlignRight: true, Priority: 0},
			{Title: "MEM", Width: 8, AlignRight: true, Priority: 0},
			{Title: "RST", Width: 4, AlignRight: true, Priority: 1},
		}
		rows := make([]bt.TableRow, 0, len(pods))
		for _, pod := range pods {
			rows = append(rows, bt.TableRow{
				Cells: []string{
					pod.Namespace,
					pod.Name,
					pod.Status,
					fmt.Sprintf("%dm", pod.UsageCPUMillis),
					format.Bytes(pod.UsageMemoryBytes),
					fmt.Sprintf("%d", pod.Restarts),
				},
			})
		}
		return bt.RenderTable(theme, cols, rows, bt.TableOpts{
			Width:     innerW,
			Height:    bodyH,
			Selected:  im.podRowIdx,
			Focused:   true,
			SortCol:   -1,
			EmptyText: "No pods scheduled on this node",
		})

	case inspTabEvents:
		return im.renderScopedEvents(theme, snap, "Node", "", n.Name, innerW, bodyH)

	case inspTabYAML:
		return im.renderObjectYAML(theme, "Node", "", n.Name, func() string {
			return synthesizeNodeYAML(n)
		}, bodyH)
	}
	return ""
}

func (im *InspectorModal) renderPodBody(theme bt.Theme, snap *snapshot.Snapshot, innerW, bodyH int) string {
	pod, ok := findPod(snap, im.target.Namespace, im.target.Name)
	if !ok {
		return " " + theme.StyleFG(theme.Muted).Render("Pod no longer present in snapshot.")
	}

	switch im.tab {
	case inspTabInfo:
		col := theme.OK
		if isUnhealthyPodStatus(pod.Status) {
			col = theme.Crit
		}
		lines := []string{
			fmt.Sprintf(" %s · Node: %s · IP: %s · Age: %s · Ready: %d/%d · Restarts: %d",
				theme.StyleFG(col).Bold(true).Render("● "+pod.Status),
				emptyDash(pod.Node), emptyDash(pod.IP), emptyDash(pod.TimeSince),
				pod.ReadyContainers, pod.TotalContainers, pod.Restarts),
			"",
			fmt.Sprintf(" %-12s %dm used / %dm req · Throttle %.1f%%",
				theme.StyleFG(theme.Muted).Render("CPU"),
				pod.UsageCPUMillis, pod.RequestedCPUMillis, pod.CPUThrottledPct),
			fmt.Sprintf(" %-12s %s used / %s req",
				theme.StyleFG(theme.Muted).Render("Memory"),
				format.Bytes(pod.UsageMemoryBytes), format.Bytes(pod.RequestedMemoryBytes)),
			fmt.Sprintf(" %-12s CPU %.1f%% · MEM %.1f%% · IO %.1f%%",
				theme.StyleFG(theme.Muted).Render("PSI Stalls"),
				pod.PSI.CPUStallPct, pod.PSI.MemStallPct, pod.PSI.IOStallPct),
		}
		if pod.ResizeStatus != "" {
			lines = append(lines, fmt.Sprintf(" %-12s %s", theme.StyleFG(theme.Muted).Render("Resize"), pod.ResizeStatus))
		}
		if len(pod.ResourceClaims) > 0 {
			lines = append(lines, fmt.Sprintf(" %-12s %s", theme.StyleFG(theme.Muted).Render("DRA Claims"), strings.Join(pod.ResourceClaims, ", ")))
		}
		if len(pod.FailingProbes) > 0 {
			lines = append(lines, fmt.Sprintf(" %-12s %s",
				theme.StyleFG(theme.Muted).Render("Probes"),
				theme.StyleFG(theme.Warn).Render(fmt.Sprintf("%d failing probe(s)", len(pod.FailingProbes)))))
		}
		if pod.NetworkDropsPerSec > 0 || pod.NetworkErrorsPerSec > 0 {
			lines = append(lines, fmt.Sprintf(" %-12s drops %.1f/s · errs %.1f/s",
				theme.StyleFG(theme.Muted).Render("NetErr"), pod.NetworkDropsPerSec, pod.NetworkErrorsPerSec))
		}
		return sliceScroll(lines, im.scrollLine, bodyH)

	case inspTabSecond:
		cols := []bt.TableColumn{
			{Title: "CONTAINER", Width: 20, FlexWeight: 2, Priority: 0},
			{Title: "CPU", Width: 8, AlignRight: true, Priority: 0},
			{Title: "MEM", Width: 9, AlignRight: true, Priority: 0},
			{Title: "THROTTLE", Width: 9, AlignRight: true, Priority: 0},
			{Title: "RST", Width: 5, AlignRight: true, Priority: 0},
		}
		rows := make([]bt.TableRow, 0, len(pod.Containers))
		for _, c := range pod.Containers {
			rows = append(rows, bt.TableRow{
				Cells: []string{
					c.Name,
					fmt.Sprintf("%dm", c.UsageCPUMillis),
					format.Bytes(c.UsageMemBytes),
					fmt.Sprintf("%.1f%%", c.CPUThrottledPct),
					fmt.Sprintf("%d", c.RestartCount),
				},
			})
		}
		return bt.RenderTable(theme, cols, rows, bt.TableOpts{
			Width:     innerW,
			Height:    bodyH,
			Selected:  0,
			Focused:   true,
			SortCol:   -1,
			EmptyText: "No container metrics available",
		})

	case inspTabEvents:
		return im.renderScopedEvents(theme, snap, "Pod", pod.Namespace, pod.Name, innerW, bodyH)

	case inspTabYAML:
		return im.renderObjectYAML(theme, "Pod", pod.Namespace, pod.Name, func() string {
			return synthesizePodYAML(pod)
		}, bodyH)
	}
	return ""
}

func (im *InspectorModal) renderScopedEvents(theme bt.Theme, snap *snapshot.Snapshot, kind, ns, name string, innerW, bodyH int) string {
	if snap == nil || snap.Events == nil || len(snap.Events.Items) == 0 {
		return " " + theme.StyleFG(theme.Muted).Render("No Kubernetes events captured for this resource.")
	}

	var matched []snapshot.EventData
	for _, ev := range snap.Events.Items {
		if strings.EqualFold(ev.InvolvedKind, kind) && ev.InvolvedName == name && (ns == "" || ev.InvolvedNamespace == ns) {
			matched = append(matched, ev)
		}
	}
	if len(matched) == 0 {
		return " " + theme.StyleFG(theme.Muted).Render(fmt.Sprintf("No recent events for %s %s.", kind, name))
	}

	lines := make([]string, 0, len(matched)+2)
	lines = append(lines,
		theme.StyleFG(theme.Muted).Bold(true).Render(fmt.Sprintf(" %-8s %-16s %s", "TYPE", "REASON", "MESSAGE")),
		theme.StyleFG(theme.Border).Render(strings.Repeat("─", innerW)),
	)
	for _, ev := range matched {
		badge := theme.StyleFG(theme.OK).Render("● Normal")
		if strings.EqualFold(ev.Type, "Warning") {
			badge = theme.StyleFG(theme.Warn).Bold(true).Render("▲ Warn  ")
		}
		lines = append(lines, fmt.Sprintf(" %s %-16s %s", badge, format.Truncate(ev.Reason, 16), ev.Message))
	}
	return sliceScroll(lines, im.scrollLine, bodyH)
}

func (im *InspectorModal) renderObjectYAML(theme bt.Theme, kind, ns, name string, fallback func() string, bodyH int) string {
	key := kind + "/" + ns + "/" + name
	raw, ok := im.yamlCache[key]
	if !ok {
		if im.yamlLookup != nil {
			if fetched, err := im.yamlLookup(kind, ns, name); err == nil && fetched != "" {
				raw = fetched
			}
		}
		if raw == "" {
			raw = fallback()
		}
		im.yamlCache[key] = raw
	}

	rawLines := strings.Split(strings.TrimRight(raw, "\n"), "\n")
	styled := make([]string, len(rawLines))
	for i, line := range rawLines {
		styled[i] = " " + highlightYAMLLine(theme, line)
	}
	return sliceScroll(styled, im.scrollLine, bodyH)
}

func renderModalPills(theme bt.Theme, labels []string, active inspectorTab) string {
	var parts []string
	for i, label := range labels {
		text := fmt.Sprintf(" %d %s ", i+1, label)
		if inspectorTab(i) == active {
			st := lipgloss.NewStyle().Bold(true)
			if theme.Monochrome {
				st = st.Reverse(true)
			} else {
				st = st.Background(theme.PillActiveBg).Foreground(theme.PillActiveFg)
			}
			parts = append(parts, st.Render(text))
		} else {
			parts = append(parts, theme.StyleFG(theme.Muted).Render(text))
		}
	}
	return " " + strings.Join(parts, " ")
}

func hitTestModalPills(relX int, labels []string) (int, bool) {
	x := 2 // left border + leading space
	for i, label := range labels {
		w := lipgloss.Width(fmt.Sprintf(" %d %s ", i+1, label))
		if relX >= x && relX < x+w {
			return i, true
		}
		x += w + 1
	}
	return 0, false
}

func highlightYAMLLine(theme bt.Theme, line string) string {
	if theme.Monochrome {
		return line
	}
	idx := strings.Index(line, ":")
	if idx < 0 {
		return theme.StyleFG(theme.Text).Render(line)
	}
	return theme.StyleFG(theme.Accent).Render(line[:idx+1]) + theme.StyleFG(theme.Text).Render(line[idx+1:])
}

func sliceScroll(lines []string, offset, height int) string {
	if height <= 0 || len(lines) == 0 {
		return ""
	}
	if offset < 0 {
		offset = 0
	}
	maxOff := max(0, len(lines)-height)
	if offset > maxOff {
		offset = maxOff
	}
	end := min(len(lines), offset+height)
	return strings.Join(lines[offset:end], "\n")
}

func findNode(snap *snapshot.Snapshot, name string) (snapshot.NodeData, bool) {
	if snap == nil {
		return snapshot.NodeData{}, false
	}
	for _, n := range snap.Nodes {
		if n.Name == name {
			return n, true
		}
	}
	return snapshot.NodeData{}, false
}

func findPod(snap *snapshot.Snapshot, ns, name string) (snapshot.PodData, bool) {
	if snap == nil {
		return snapshot.PodData{}, false
	}
	for _, p := range snap.Pods {
		if p.Namespace == ns && p.Name == name {
			return p, true
		}
	}
	return snapshot.PodData{}, false
}

func nodePods(snap *snapshot.Snapshot, nodeName string) []snapshot.PodData {
	if snap == nil {
		return nil
	}
	var out []snapshot.PodData
	for _, p := range snap.Pods {
		if p.Node == nodeName {
			out = append(out, p)
		}
	}
	return out
}

func synthesizeNodeYAML(n snapshot.NodeData) string {
	return fmt.Sprintf("apiVersion: v1\nkind: Node\nmetadata:\n  name: %s\nspec:\n  unschedulable: %v\nstatus:\n  phase: %s\n  nodeInfo:\n    kubeletVersion: %s\n    osImage: %s\n    architecture: %s\n",
		n.Name, n.Unschedulable, emptyDash(n.Status), emptyDash(n.KubeletVersion), emptyDash(n.OSImage), emptyDash(n.Architecture))
}

func synthesizePodYAML(p snapshot.PodData) string {
	return fmt.Sprintf("apiVersion: v1\nkind: Pod\nmetadata:\n  name: %s\n  namespace: %s\nspec:\n  nodeName: %s\nstatus:\n  phase: %s\n  podIP: %s\n  readyContainers: %d/%d\n  restarts: %d\n",
		p.Name, p.Namespace, emptyDash(p.Node), emptyDash(p.Status), emptyDash(p.IP), p.ReadyContainers, p.TotalContainers, p.Restarts)
}

func emptyDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}
