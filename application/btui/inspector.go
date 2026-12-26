package btui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/vladimirvivien/ktop/internal/format"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	"github.com/vladimirvivien/ktop/k8s"
	"github.com/vladimirvivien/ktop/ui/bt"
)

// InspectorKind identifies the resource category displayed in the floating InspectorModal.
type InspectorKind uint8

const (
	InspectorPod InspectorKind = iota
	InspectorNode
	InspectorWorkload
)

// InspectorTarget identifies a specific Kubernetes resource to inspect.
type InspectorTarget struct {
	Kind         InspectorKind
	WorkloadKind string // "Deployment", "StatefulSet", "DaemonSet", "Job" when Kind == InspectorWorkload
	Namespace    string
	Name         string
}

// LogStreamStarter starts a batched container log stream and sends LogBatchMsg chunks via send.
type LogStreamStarter func(ctx context.Context, streamID int, namespace, podName, container string, send func(tea.Msg)) *k8s.LogStreamer

// InspectorModal is the unified floating inspector overlay supporting Node, Pod,
// and Workload inspection, live streaming Pod Logs, searchable YAML, and inline
// single-modal drill-down (Node/Workload -> Pod with "<- Back" crumb).
type InspectorModal struct {
	target       InspectorTarget
	parent       *InspectorTarget
	tabIdx       int
	podRowIdx    int
	containerIdx int
	scrollLine   int
	expanded     bool

	yamlLookup YAMLResolver
	yamlCache  map[string]string
	yamlView   *bt.YAMLView

	logStarter   LogStreamStarter
	logSend      func(tea.Msg)
	logStreamer  *k8s.LogStreamer
	logCancel    context.CancelFunc
	logStreamID  int
	logStreamKey string
	logView      *bt.LogView
	demoMode     bool
}

// NewInspectorModal opens an InspectorModal focused on target.
func NewInspectorModal(target InspectorTarget, yamlLookup YAMLResolver, logStarter LogStreamStarter, logSend func(tea.Msg), demoMode bool) *InspectorModal {
	return &InspectorModal{
		target:     target,
		tabIdx:     0,
		yamlLookup: yamlLookup,
		yamlCache:  make(map[string]string),
		yamlView:   bt.NewYAMLView(""),
		logStarter: logStarter,
		logSend:    logSend,
		logView:    bt.NewLogView(bt.DefaultMaxLogLines),
		demoMode:   demoMode,
	}
}

// Close cancels any active container log stream when the modal is dismissed.
func (im *InspectorModal) Close() {
	im.stopLogStream()
}

func (im *InspectorModal) stopLogStream() {
	if im.logCancel != nil {
		im.logCancel()
		im.logCancel = nil
	}
	if im.logStreamer != nil {
		im.logStreamer.Stop()
		im.logStreamer = nil
	}
	im.logStreamKey = ""
}

func (im *InspectorModal) tabLabels() []string {
	switch im.target.Kind {
	case InspectorPod:
		return []string{"Info", "Containers", "Logs", "Events", "YAML"}
	default:
		return []string{"Info", "Pods", "Events", "YAML"}
	}
}

func (im *InspectorModal) isLogsTab() bool {
	return im.target.Kind == InspectorPod && im.tabIdx == 2
}

func (im *InspectorModal) isYAMLTab() bool {
	return im.tabIdx == len(im.tabLabels())-1
}

func (im *InspectorModal) isEventsTab() bool {
	return im.tabIdx == len(im.tabLabels())-2
}

func (im *InspectorModal) isPodsTab() bool {
	return (im.target.Kind == InspectorNode || im.target.Kind == InspectorWorkload) && im.tabIdx == 1
}

// IsEditing reports whether the active YAML search or Log filter is capturing text input.
func (im *InspectorModal) IsEditing() bool {
	if im.isYAMLTab() && im.yamlView.IsSearching() {
		return true
	}
	if im.isLogsTab() && im.logView.IsFiltering() {
		return true
	}
	return false
}

// ApplyLogBatch appends streamed log lines if streamID matches the currently active stream.
func (im *InspectorModal) ApplyLogBatch(msg LogBatchMsg) {
	if msg.StreamID != im.logStreamID {
		return
	}
	if len(msg.Lines) > 0 {
		im.logView.AppendLines(msg.Lines)
	}
	if msg.Err != nil {
		im.logView.SetStatus("stream error: " + msg.Err.Error())
	} else if msg.Done {
		im.logView.SetStatus("stream closed (EOF)")
	}
}

func (im *InspectorModal) ensureLogStream(snap *snapshot.Snapshot) {
	if !im.isLogsTab() {
		return
	}
	container := im.activeContainerName(snap)
	key := im.target.Namespace + "/" + im.target.Name + "/" + container
	if im.logStreamKey == key {
		return
	}
	im.stopLogStream()
	im.logView.Clear()
	im.logStreamID++
	im.logStreamKey = key

	if im.demoMode {
		im.logView.SetStatus("demo stream · container: " + emptyDash(container))
		im.logView.AppendLines(synthesizeDemoLogs(im.target.Namespace, im.target.Name, container))
		return
	}

	if im.logStarter == nil || im.logSend == nil {
		im.logView.SetStatus("log streaming unavailable")
		return
	}
	im.logView.SetStatus("streaming · container: " + emptyDash(container))
	streamCtx, cancel := context.WithCancel(context.Background())
	im.logCancel = cancel
	im.logStreamer = im.logStarter(streamCtx, im.logStreamID, im.target.Namespace, im.target.Name, container, im.logSend)
}

func (im *InspectorModal) activeContainerName(snap *snapshot.Snapshot) string {
	pod, ok := findPod(snap, im.target.Namespace, im.target.Name)
	if !ok || len(pod.Containers) == 0 {
		return ""
	}
	if im.containerIdx < 0 || im.containerIdx >= len(pod.Containers) {
		im.containerIdx = 0
	}
	return pod.Containers[im.containerIdx].Name
}

// HandleKey processes keyboard input while the modal is open. Returns closed=true
// when ESC closes the modal completely.
func (im *InspectorModal) HandleKey(msg tea.KeyPressMsg, snap *snapshot.Snapshot, screenH int) (closed bool, cmd tea.Cmd) {
	mr := im.modalRect(120, screenH)
	bodyH := max(4, mr.H-4)

	// Delegate to active YAMLView search/scroll or LogView filter/scroll first.
	if im.isYAMLTab() {
		if im.yamlView.IsSearching() {
			im.yamlView.HandleKey(msg, bodyH)
			return false, nil
		}
		if msg.String() == "y" {
			return false, copyAndToastCmd("YAML for "+im.target.Name, im.yamlView.Content())
		}
		if im.yamlView.HandleKey(msg, bodyH) {
			return false, nil
		}
	}

	if im.isLogsTab() {
		if im.logView.IsFiltering() {
			im.logView.HandleKey(msg, bodyH)
			return false, nil
		}
		switch msg.String() {
		case "y":
			return false, copyAndToastCmd("logs for "+im.target.Name, im.logView.VisibleText())
		case "C":
			// Cycle containers in multi-container pods.
			if pod, ok := findPod(snap, im.target.Namespace, im.target.Name); ok && len(pod.Containers) > 1 {
				im.containerIdx = (im.containerIdx + 1) % len(pod.Containers)
				im.ensureLogStream(snap)
			}
			return false, nil
		}
		if im.logView.HandleKey(msg, bodyH) {
			return false, nil
		}
	}

	k := msg.String()
	tabCount := len(im.tabLabels())

	switch k {
	case "esc", "q":
		if im.expanded {
			im.expanded = false
			return false, nil
		}
		im.stopLogStream()
		if im.parent != nil {
			im.target = *im.parent
			im.parent = nil
			im.tabIdx = 1 // return to parent [Pods] tab
			im.scrollLine = 0
			return false, nil
		}
		return true, nil
	case "x":
		im.expanded = !im.expanded
		return false, nil
	case "tab", "right", "l":
		im.switchTab((im.tabIdx+1)%tabCount, snap)
	case "shift+tab", "left", "h":
		im.switchTab((im.tabIdx-1+tabCount)%tabCount, snap)
	case "1", "2", "3", "4", "5":
		idx := int(k[0] - '1')
		if idx < tabCount {
			im.switchTab(idx, snap)
		}
	case "up", "k":
		if im.isPodsTab() {
			if im.podRowIdx > 0 {
				im.podRowIdx--
			}
		} else if im.target.Kind == InspectorPod && im.tabIdx == 1 {
			if im.containerIdx > 0 {
				im.containerIdx--
			}
		} else if im.scrollLine > 0 {
			im.scrollLine--
		}
	case "down", "j":
		if im.isPodsTab() {
			pods := im.ownedPods(snap)
			if im.podRowIdx < len(pods)-1 {
				im.podRowIdx++
			}
		} else if im.target.Kind == InspectorPod && im.tabIdx == 1 {
			if pod, ok := findPod(snap, im.target.Namespace, im.target.Name); ok && im.containerIdx < len(pod.Containers)-1 {
				im.containerIdx++
			}
		} else {
			im.scrollLine++
		}
	case "enter":
		if im.isPodsTab() {
			pods := im.ownedPods(snap)
			if im.podRowIdx >= 0 && im.podRowIdx < len(pods) {
				im.stopLogStream()
				parentCopy := im.target
				im.parent = &parentCopy
				im.target = InspectorTarget{
					Kind:      InspectorPod,
					Namespace: pods[im.podRowIdx].Namespace,
					Name:      pods[im.podRowIdx].Name,
				}
				im.tabIdx = 0
				im.containerIdx = 0
				im.scrollLine = 0
			}
		} else if im.target.Kind == InspectorPod && im.tabIdx == 1 {
			// Enter on a Container row opens its live [Logs] tab directly.
			im.switchTab(2, snap)
		}
	case "y":
		return false, copyAndToastCmd(im.target.Name, im.target.Name)
	}
	return false, nil
}

func (im *InspectorModal) switchTab(idx int, snap *snapshot.Snapshot) {
	if !im.isLogsTab() && idx != 2 {
		im.stopLogStream()
	} else if im.isLogsTab() && idx != 2 {
		im.stopLogStream()
	}
	im.tabIdx = idx
	im.scrollLine = 0
	if im.isLogsTab() {
		im.ensureLogStream(snap)
	}
}

// HandleMouseClick processes left-clicks inside or outside the centered modal.
func (im *InspectorModal) HandleMouseClick(x, y, screenW, screenH int, snap *snapshot.Snapshot) (closed bool, cmd tea.Cmd) {
	mr := im.modalRect(screenW, screenH)
	if !mr.Contains(x, y) {
		im.stopLogStream()
		return true, nil
	}

	relX := x - mr.X
	relY := y - mr.Y

	if relY == 0 && relX >= mr.W-9 {
		return im.HandleKey(tea.KeyPressMsg{Code: tea.KeyEsc}, snap, screenH)
	}

	if relY == 1 {
		if idx, ok := hitTestModalPills(relX, im.tabLabels()); ok {
			im.switchTab(idx, snap)
		}
		return false, nil
	}

	if im.isPodsTab() && relY >= 5 {
		row := relY - 5
		pods := im.ownedPods(snap)
		if row >= 0 && row < len(pods) {
			if row == im.podRowIdx {
				return im.HandleKey(tea.KeyPressMsg{Code: tea.KeyEnter}, snap, screenH)
			}
			im.podRowIdx = row
		}
	}
	return false, nil
}

// HandleMouseWheel scrolls the active modal section.
func (im *InspectorModal) HandleMouseWheel(up bool, screenH int) {
	delta := 1
	if up {
		delta = -1
	}
	bodyH := max(4, im.modalRect(120, screenH).H-4)
	if im.isYAMLTab() {
		im.yamlView.ScrollBy(delta, bodyH)
		return
	}
	if im.isLogsTab() {
		im.logView.ScrollBy(delta, bodyH)
		return
	}
	if im.isPodsTab() {
		if up && im.podRowIdx > 0 {
			im.podRowIdx--
		} else if !up {
			im.podRowIdx++
		}
		return
	}
	if up && im.scrollLine > 0 {
		im.scrollLine--
	} else if !up {
		im.scrollLine++
	}
}

func (im *InspectorModal) KeyHints() []bt.KeyHint {
	hints := []bt.KeyHint{
		{Key: "1-5/tab", Label: "section"},
		{Key: "x", Label: "expand"},
	}
	switch {
	case im.isLogsTab():
		hints = append(hints,
			bt.KeyHint{Key: "f", Label: "follow"},
			bt.KeyHint{Key: "w", Label: "wrap"},
			bt.KeyHint{Key: "/", Label: "filter"},
			bt.KeyHint{Key: "C", Label: "ctr"},
			bt.KeyHint{Key: "y", Label: "copy"},
		)
	case im.isYAMLTab():
		hints = append(hints,
			bt.KeyHint{Key: "/", Label: "search"},
			bt.KeyHint{Key: "n/N", Label: "match"},
			bt.KeyHint{Key: "y", Label: "copy"},
		)
	case im.isPodsTab():
		hints = append(hints, bt.KeyHint{Key: "↵", Label: "inspect pod"})
	case im.target.Kind == InspectorPod && im.tabIdx == 1:
		hints = append(hints, bt.KeyHint{Key: "↵", Label: "logs"})
	default:
		hints = append(hints, bt.KeyHint{Key: "↑/↓", Label: "scroll"})
	}
	if im.parent != nil {
		hints = append(hints, bt.KeyHint{Key: "esc", Label: "back"})
	} else {
		hints = append(hints, bt.KeyHint{Key: "esc", Label: "close"})
	}
	return hints
}

func (im *InspectorModal) modalRect(screenW, screenH int) Rect {
	if im.expanded {
		mw := max(56, screenW-2)
		mh := max(14, screenH-2)
		return Rect{X: max(0, (screenW-mw)/2), Y: max(0, (screenH-mh)/2), W: mw, H: mh}
	}
	mw := clampInt(screenW*84/100, 56, min(124, max(56, screenW-4)))
	mh := clampInt(screenH*78/100, 14, min(34, max(14, screenH-4)))
	return Rect{
		X: max(0, (screenW-mw)/2),
		Y: max(0, (screenH-mh)/2),
		W: mw,
		H: mh,
	}
}

// View renders the floating InspectorModal box sized proportionally to screenW x screenH.
func (im *InspectorModal) View(theme bt.Theme, screenW, screenH int, snap *snapshot.Snapshot) string {
	mr := im.modalRect(screenW, screenH)
	innerW := max(16, mr.W-2)
	bodyH := max(4, mr.H-4)

	var title string
	switch im.target.Kind {
	case InspectorNode:
		title = "Node: " + im.target.Name
	case InspectorWorkload:
		title = fmt.Sprintf("%s: %s/%s", im.target.WorkloadKind, im.target.Namespace, im.target.Name)
	default:
		title = fmt.Sprintf("Pod: %s/%s", im.target.Namespace, im.target.Name)
	}
	if im.parent != nil {
		title = fmt.Sprintf("← %s › %s", im.parent.Name, title)
	}

	pills := renderModalPills(theme, im.tabLabels(), im.tabIdx)
	sep := theme.StyleFG(theme.Border).Render(strings.Repeat("─", innerW))

	var body string
	switch im.target.Kind {
	case InspectorNode:
		body = im.renderNodeBody(theme, snap, innerW, bodyH)
	case InspectorWorkload:
		body = im.renderWorkloadBody(theme, snap, innerW, bodyH)
	default:
		body = im.renderPodBody(theme, snap, innerW, bodyH)
	}

	content := pills + "\n" + sep + "\n" + body
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:       title,
		RightTitle:  "esc ✕",
		FooterLeft:  "1-5 section · x expand · y copy",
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

	switch im.tabIdx {
	case 0:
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
			fmt.Sprintf(" %s %s / %s cores (%.1f%%) · req %s",
				theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-12s", "CPU")),
				format.Cores(n.UsageCPUMillis), format.Cores(n.AllocatableCPUMillis), cpuPct, format.Cores(n.RequestedCPUMillis)),
			fmt.Sprintf(" %s %s / %s (%.1f%%) · req %s",
				theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-12s", "Memory")),
				format.Bytes(n.UsageMemoryBytes), format.Bytes(n.AllocatableMemoryBytes), memPct, format.Bytes(n.RequestedMemoryBytes)),
			fmt.Sprintf(" %s CPU %.1f%% · MEM %.1f%% · IO %.1f%%",
				theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-12s", "PSI Stalls")),
				n.PSI.CPUStallPct, n.PSI.MemStallPct, n.PSI.IOStallPct),
			fmt.Sprintf(" %s %s · Cordoned: %v · Taints: %d · Vols: %d",
				theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-12s", "Conditions")),
				pressures, n.Unschedulable, n.TaintCount, n.VolumesInUse),
			fmt.Sprintf(" %s Kubelet %s · %s (%s) · %s",
				theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-12s", "System")),
				emptyDash(n.KubeletVersion), emptyDash(n.OSImage), emptyDash(n.Architecture), emptyDash(n.ContainerRuntimeVersion)),
		}
		return sliceScroll(lines, im.scrollLine, bodyH)
	case 1:
		return im.renderOwnedPodsTable(theme, snap, innerW, bodyH, "No pods scheduled on this node")
	case 2:
		return im.renderScopedEvents(theme, snap, "Node", "", n.Name, innerW, bodyH)
	case 3:
		return im.renderObjectYAML(theme, "Node", "", n.Name, func() string { return synthesizeNodeYAML(n) }, innerW, bodyH)
	}
	return ""
}

func (im *InspectorModal) renderPodBody(theme bt.Theme, snap *snapshot.Snapshot, innerW, bodyH int) string {
	pod, ok := findPod(snap, im.target.Namespace, im.target.Name)
	if !ok {
		return " " + theme.StyleFG(theme.Muted).Render("Pod no longer present in snapshot.")
	}

	switch im.tabIdx {
	case 0:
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
			fmt.Sprintf(" %s %dm used / %dm req · Throttle %.1f%%",
				theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-12s", "CPU")),
				pod.UsageCPUMillis, pod.RequestedCPUMillis, pod.CPUThrottledPct),
			fmt.Sprintf(" %s %s used / %s req",
				theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-12s", "Memory")),
				format.Bytes(pod.UsageMemoryBytes), format.Bytes(pod.RequestedMemoryBytes)),
			fmt.Sprintf(" %s CPU %.1f%% · MEM %.1f%% · IO %.1f%%",
				theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-12s", "PSI Stalls")),
				pod.PSI.CPUStallPct, pod.PSI.MemStallPct, pod.PSI.IOStallPct),
		}
		if pod.ResizeStatus != "" {
			lines = append(lines, fmt.Sprintf(" %s %s", theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-12s", "Resize")), pod.ResizeStatus))
		}
		if len(pod.ResourceClaims) > 0 {
			lines = append(lines, fmt.Sprintf(" %s %s", theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-12s", "DRA Claims")), strings.Join(pod.ResourceClaims, ", ")))
		}
		if len(pod.FailingProbes) > 0 {
			lines = append(lines, fmt.Sprintf(" %s %s",
				theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-12s", "Probes")),
				theme.StyleFG(theme.Warn).Render(fmt.Sprintf("%d failing probe(s)", len(pod.FailingProbes)))))
		}
		if pod.NetworkDropsPerSec > 0 || pod.NetworkErrorsPerSec > 0 {
			lines = append(lines, fmt.Sprintf(" %s drops %.1f/s · errs %.1f/s",
				theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-12s", "NetErr")), pod.NetworkDropsPerSec, pod.NetworkErrorsPerSec))
		}
		return sliceScroll(lines, im.scrollLine, bodyH)
	case 1:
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
			Selected:  im.containerIdx,
			Focused:   true,
			SortCol:   -1,
			EmptyText: "No container metrics available",
		})
	case 2:
		im.ensureLogStream(snap)
		return im.logView.View(theme, innerW, bodyH)
	case 3:
		return im.renderScopedEvents(theme, snap, "Pod", pod.Namespace, pod.Name, innerW, bodyH)
	case 4:
		return im.renderObjectYAML(theme, "Pod", pod.Namespace, pod.Name, func() string { return synthesizePodYAML(pod) }, innerW, bodyH)
	}
	return ""
}

func (im *InspectorModal) renderWorkloadBody(theme bt.Theme, snap *snapshot.Snapshot, innerW, bodyH int) string {
	switch im.tabIdx {
	case 0:
		lines := im.workloadInfoLines(theme, snap)
		return sliceScroll(lines, im.scrollLine, bodyH)
	case 1:
		return im.renderOwnedPodsTable(theme, snap, innerW, bodyH, "No owned pods found for this workload")
	case 2:
		return im.renderScopedEvents(theme, snap, im.target.WorkloadKind, im.target.Namespace, im.target.Name, innerW, bodyH)
	case 3:
		return im.renderObjectYAML(theme, im.target.WorkloadKind, im.target.Namespace, im.target.Name, func() string {
			return fmt.Sprintf("apiVersion: apps/v1\nkind: %s\nmetadata:\n  name: %s\n  namespace: %s\n",
				im.target.WorkloadKind, im.target.Name, im.target.Namespace)
		}, innerW, bodyH)
	}
	return ""
}

func (im *InspectorModal) workloadInfoLines(theme bt.Theme, snap *snapshot.Snapshot) []string {
	if snap == nil || snap.Workloads == nil {
		return []string{" " + theme.StyleFG(theme.Muted).Render("Workload details unavailable.")}
	}
	ns, name := im.target.Namespace, im.target.Name
	var lines []string
	switch im.target.WorkloadKind {
	case "Deployment":
		for _, d := range snap.Workloads.Deployments {
			if d.Namespace == ns && d.Name == name {
				lines = []string{
					fmt.Sprintf(" %s · %s/%s · Age: %s · Strategy: %s",
						styleWorkloadStatus(theme, d.Status), d.Namespace, d.Name, emptyDash(d.Age), emptyDash(d.Strategy)),
					"",
					fmt.Sprintf(" %s Desired %d · Ready %d · Updated %d · Available %d · Unavailable %d",
						theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-12s", "Replicas")),
						d.Desired, d.Ready, d.Updated, d.Available, d.Unavailable),
					fmt.Sprintf(" %s CPU %s · MEM %s",
						theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-12s", "Live Usage")),
						formatWorkloadCPU(theme, d.UsageCPUMillis, d.HasUsageCPU),
						formatWorkloadMem(theme, d.UsageMemBytes, d.HasUsageMem)),
				}
				break
			}
		}
	case "StatefulSet":
		for _, s := range snap.Workloads.StatefulSets {
			if s.Namespace == ns && s.Name == name {
				lines = []string{
					fmt.Sprintf(" %s · %s/%s · Age: %s · Service: %s",
						styleWorkloadStatus(theme, s.Status), s.Namespace, s.Name, emptyDash(s.Age), emptyDash(s.ServiceName)),
					"",
					fmt.Sprintf(" %s Desired %d · Ready %d · Current %d · Updated %d",
						theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-12s", "Replicas")),
						s.Desired, s.Ready, s.Current, s.Updated),
					fmt.Sprintf(" %s CPU %s · MEM %s",
						theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-12s", "Live Usage")),
						formatWorkloadCPU(theme, s.UsageCPUMillis, s.HasUsageCPU),
						formatWorkloadMem(theme, s.UsageMemBytes, s.HasUsageMem)),
				}
				break
			}
		}
	case "DaemonSet":
		for _, ds := range snap.Workloads.DaemonSets {
			if ds.Namespace == ns && ds.Name == name {
				lines = []string{
					fmt.Sprintf(" %s · %s/%s · Age: %s",
						styleWorkloadStatus(theme, ds.Status), ds.Namespace, ds.Name, emptyDash(ds.Age)),
					"",
					fmt.Sprintf(" %s Desired %d · Current %d · Ready %d · UpToDate %d · Available %d · Missched %d",
						theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-12s", "Pods")),
						ds.Desired, ds.Current, ds.Ready, ds.UpToDate, ds.Available, ds.Misscheduled),
					fmt.Sprintf(" %s CPU %s · MEM %s",
						theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-12s", "Live Usage")),
						formatWorkloadCPU(theme, ds.UsageCPUMillis, ds.HasUsageCPU),
						formatWorkloadMem(theme, ds.UsageMemBytes, ds.HasUsageMem)),
				}
				break
			}
		}
	case "Job":
		for _, j := range snap.Workloads.Jobs {
			if j.Namespace == ns && j.Name == name {
				lines = []string{
					fmt.Sprintf(" %s · %s/%s · Age: %s · Owner: %s",
						styleWorkloadStatus(theme, j.Status), j.Namespace, j.Name, emptyDash(j.Age), emptyDash(j.Owner)),
					"",
					fmt.Sprintf(" %s Succeeded %d/%d · Active %d · Failed %d · Suspended %v",
						theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-12s", "Execution")),
						j.Succeeded, j.CompletionsDesired, j.Active, j.Failed, j.Suspended),
				}
				break
			}
		}
	}

	if snap.Governance != nil && snap.Governance.Available {
		for _, h := range snap.Governance.HPAs {
			if h.Namespace == ns && strings.EqualFold(h.TargetKind, im.target.WorkloadKind) && h.TargetName == name {
				lines = append(lines, fmt.Sprintf(" %s %s (min %d / cur %d / des %d / max %d)",
					theme.StyleFG(theme.Muted).Render(fmt.Sprintf("%-12s", "HPA")),
					h.Name, h.MinReplicas, h.CurrentReplicas, h.DesiredReplicas, h.MaxReplicas))
			}
		}
	}
	if len(lines) == 0 {
		return []string{" " + theme.StyleFG(theme.Muted).Render("Workload no longer present in snapshot.")}
	}
	return lines
}

func (im *InspectorModal) ownedPods(snap *snapshot.Snapshot) []snapshot.PodData {
	if snap == nil {
		return nil
	}
	if im.target.Kind == InspectorNode {
		return nodePods(snap, im.target.Name)
	}
	var out []snapshot.PodData
	prefix := im.target.Name + "-"
	for _, p := range snap.Pods {
		if p.Namespace == im.target.Namespace && (p.Name == im.target.Name || strings.HasPrefix(p.Name, prefix)) {
			out = append(out, p)
		}
	}
	return out
}

func (im *InspectorModal) renderOwnedPodsTable(theme bt.Theme, snap *snapshot.Snapshot, innerW, bodyH int, empty string) string {
	pods := im.ownedPods(snap)
	if im.podRowIdx >= len(pods) && len(pods) > 0 {
		im.podRowIdx = len(pods) - 1
	}
	cols := []bt.TableColumn{
		{Title: "NS", Width: 12, Priority: 1},
		{Title: "POD", Width: 24, FlexWeight: 2, Priority: 0},
		{Title: "NODE", Width: 14, Priority: 1},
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
				emptyDash(pod.Node),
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
		EmptyText: empty,
	})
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

func (im *InspectorModal) renderObjectYAML(theme bt.Theme, kind, ns, name string, fallback func() string, innerW, bodyH int) string {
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
	im.yamlView.SetContent(raw)
	return im.yamlView.View(theme, innerW, bodyH)
}

// StartBatchedLogStream launches k8s.LogStreamer and batches incoming lines every 50ms
// so high-volume container logs never starve Bubble Tea key/mouse input.
func StartBatchedLogStream(parent context.Context, opener k8s.LogStreamOpener, streamID int, namespace, podName, container string, send func(tea.Msg)) *k8s.LogStreamer {
	streamer := k8s.NewLogStreamer()
	var (
		mu   sync.Mutex
		buf  []string
		done bool
	)
	flushStop := make(chan struct{})
	var stopOnce sync.Once
	stopFlusher := func() { stopOnce.Do(func() { close(flushStop) }) }

	flush := func() {
		mu.Lock()
		if len(buf) == 0 {
			mu.Unlock()
			return
		}
		batch := buf
		buf = nil
		mu.Unlock()
		send(LogBatchMsg{StreamID: streamID, Lines: batch})
	}

	go func() {
		ticker := time.NewTicker(50 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-parent.Done():
				return
			case <-flushStop:
				flush()
				return
			case <-ticker.C:
				flush()
			}
		}
	}()

	streamer.Start(parent, opener, namespace, podName, k8s.LogOptions{
		Container:  container,
		Follow:     true,
		TailLines:  200,
		Timestamps: true,
	}, k8s.LogStreamCallbacks{
		OnLine: func(line string) {
			mu.Lock()
			if !done {
				buf = append(buf, line)
			}
			mu.Unlock()
		},
		OnError: func(err error) {
			mu.Lock()
			done = true
			mu.Unlock()
			stopFlusher()
			send(LogBatchMsg{StreamID: streamID, Err: err})
		},
		OnDone: func() {
			mu.Lock()
			done = true
			mu.Unlock()
			stopFlusher()
			send(LogBatchMsg{StreamID: streamID, Done: true})
		},
	})
	return streamer
}

func renderModalPills(theme bt.Theme, labels []string, active int) string {
	var parts []string
	for i, label := range labels {
		text := fmt.Sprintf(" %d %s ", i+1, label)
		if i == active {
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
	x := 2
	for i, label := range labels {
		w := lipgloss.Width(fmt.Sprintf(" %d %s ", i+1, label))
		if relX >= x && relX < x+w {
			return i, true
		}
		x += w + 1
	}
	return 0, false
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

func synthesizeDemoLogs(ns, pod, container string) []string {
	now := time.Now().UTC()
	return []string{
		fmt.Sprintf("%s INFO  [%s/%s:%s] service initialized and listening on :8080", now.Add(-12*time.Second).Format(time.RFC3339), ns, pod, emptyDash(container)),
		fmt.Sprintf("%s INFO  [%s/%s:%s] healthz/readyz probe handlers registered", now.Add(-9*time.Second).Format(time.RFC3339), ns, pod, emptyDash(container)),
		fmt.Sprintf("%s WARN  [%s/%s:%s] elevated p95 upstream latency (142ms) on /v1/checkout", now.Add(-5*time.Second).Format(time.RFC3339), ns, pod, emptyDash(container)),
		fmt.Sprintf("%s INFO  [%s/%s:%s] scrape metrics exported (cpu_throttled_periods_total=12)", now.Add(-2*time.Second).Format(time.RFC3339), ns, pod, emptyDash(container)),
	}
}

func emptyDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}
