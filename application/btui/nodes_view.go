package btui

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	"github.com/vladimirvivien/ktop/ui/bt"
)

type nodeSortKey int

const (
	sortNodeCPU nodeSortKey = iota
	sortNodeMem
	sortNodePods
	sortNodePSI
	sortNodeName
	sortNodeCount
)

type modalTab int

const (
	modalTabInfo   modalTab = iota
	modalTabSecond          // Pods (for Node) or Containers/Logs (for Pod)
	modalTabEvents
	modalTabYAML
	modalTabCount
)

type inspectorState struct {
	open        bool
	kind        hotspotKind // hotspotNode or hotspotPod
	nodeName    string
	podNS       string
	podName     string
	parentNode  string // non-empty when drilled into a Pod from a Node's [Pods] tab
	activeTab   modalTab
	podRowIdx   int
	scrollLines int
}

var nodeTableColumns = []bt.TableColumn{
	{Title: "STATUS", Width: 10, Priority: 0},
	{Title: "NODE", Width: 18, FlexWeight: 2, Priority: 0},
	{Title: "ROLE", Width: 13, Priority: 2},
	{Title: "CPU", Width: 21, FlexWeight: 1, Priority: 0},
	{Title: "MEMORY", Width: 23, FlexWeight: 1, Priority: 0},
	{Title: "PODS", Width: 5, AlignRight: true, Priority: 1},
	{Title: "PSI", Width: 6, AlignRight: true, Priority: 1},
	{Title: "AGE", Width: 5, AlignRight: true, Priority: 2},
	{Title: "VERSION", Width: 8, Priority: 3},
}

func (m *OverviewModel) filteredSortedNodes() []snapshot.NodeData {
	if m.snap == nil {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(m.nodeFilter))
	out := make([]snapshot.NodeData, 0, len(m.snap.Nodes))
	for _, n := range m.snap.Nodes {
		if q != "" {
			roleStr := strings.Join(n.Roles, ",")
			if !strings.Contains(strings.ToLower(n.Name), q) &&
				!strings.Contains(strings.ToLower(roleStr), q) &&
				!strings.Contains(strings.ToLower(n.Status), q) {
				continue
			}
		}
		out = append(out, n)
	}

	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		switch m.nodeSort {
		case sortNodeCPU:
			pa := ratioPct(float64(a.UsageCPUMillis), float64(a.AllocatableCPUMillis))
			pb := ratioPct(float64(b.UsageCPUMillis), float64(b.AllocatableCPUMillis))
			if pa != pb {
				return pa > pb
			}
		case sortNodeMem:
			pa := ratioPct(float64(a.UsageMemoryBytes), float64(a.AllocatableMemoryBytes))
			pb := ratioPct(float64(b.UsageMemoryBytes), float64(b.AllocatableMemoryBytes))
			if pa != pb {
				return pa > pb
			}
		case sortNodePods:
			if a.PodsCount != b.PodsCount {
				return a.PodsCount > b.PodsCount
			}
		case sortNodePSI:
			pa := maxPSI(a.PSI)
			pb := maxPSI(b.PSI)
			if pa != pb {
				return pa > pb
			}
		case sortNodeName:
			return a.Name < b.Name
		}
		return a.Name < b.Name
	})
	return out
}

func (m *OverviewModel) nodeSortColIndex() (int, bool) {
	switch m.nodeSort {
	case sortNodeCPU:
		return 3, false
	case sortNodeMem:
		return 4, false
	case sortNodePods:
		return 5, false
	case sortNodePSI:
		return 6, false
	case sortNodeName:
		return 1, true
	default:
		return -1, true
	}
}

// renderNodesPage renders the dedicated [2] Nodes workspace using a fluid
// 25% Summary / 75% List vertical split.
func (m *OverviewModel) renderNodesPage(w, availH int) string {
	summaryH := clampInt(availH/4, 5, 11)
	listH := max(5, availH-summaryH)

	summaryPanel := m.renderNodesSummaryPanel(w, summaryH)
	listPanel := m.renderNodesListPanel(w, listH)
	return summaryPanel + "\n" + listPanel
}

func (m *OverviewModel) renderNodesSummaryPanel(w, h int) string {
	s := m.snap.Summary
	cordoned := 0
	pressured := 0
	totalPods := 0
	totalVols := 0
	for _, n := range m.snap.Nodes {
		if n.Unschedulable {
			cordoned++
		}
		if len(n.Pressures) > 0 {
			pressured++
		}
		totalPods += n.PodsCount
		totalVols += n.VolumesInUse
	}
	notReady := max(0, s.NodesCount-s.NodesReady)

	cpuPct := ratioPct(float64(s.UsageCPUMillis), float64(s.AllocatableCPUMillis))
	memPct := ratioPct(float64(s.UsageMemoryBytes), float64(s.AllocatableMemoryBytes))
	cpuReqPct := ratioPct(float64(s.RequestedCPUMillis), float64(s.AllocatableCPUMillis))
	memReqPct := ratioPct(float64(s.RequestedMemoryBytes), float64(s.AllocatableMemoryBytes))

	statusBits := []string{
		m.theme.StyleFG(m.theme.OK).Bold(true).Render(fmt.Sprintf("● %d Ready", s.NodesReady)),
	}
	if notReady > 0 {
		statusBits = append(statusBits, m.theme.StyleFG(m.theme.Crit).Bold(true).Render(fmt.Sprintf("✕ %d NotReady", notReady)))
	}
	if pressured > 0 {
		statusBits = append(statusBits, m.theme.StyleFG(m.theme.Warn).Bold(true).Render(fmt.Sprintf("▲ %d Pressured", pressured)))
	}
	if cordoned > 0 {
		statusBits = append(statusBits, m.theme.StyleFG(m.theme.Muted).Render(fmt.Sprintf("○ %d Cordoned", cordoned)))
	}
	statusLine := " " + strings.Join(statusBits, m.theme.StyleFG(m.theme.Subtle).Render("  ·  "))

	innerW := max(24, w-2)

	var body string
	if w >= 96 {
		leftW := innerW * 58 / 100
		rightW := innerW - leftW
		leftBarW := clampInt(leftW-42, 8, 26)
		rightBarW := clampInt(rightW-24, 8, 24)

		leftLines := []string{
			statusLine,
			fmt.Sprintf(" %s %s %5.1f%%  %s",
				m.theme.StyleFG(m.theme.Text).Bold(true).Render("CPU "),
				bt.RenderMeter(m.theme, m.gClusterCPU.Value(), leftBarW, true, nil),
				cpuPct,
				m.theme.StyleFG(m.theme.Muted).Render(fmt.Sprintf("%s/%s (req %.0f%%)", formatCores(s.UsageCPUMillis), formatCores(s.AllocatableCPUMillis), cpuReqPct)),
			),
			fmt.Sprintf(" %s %s %5.1f%%  %s",
				m.theme.StyleFG(m.theme.Text).Bold(true).Render("MEM "),
				bt.RenderMeter(m.theme, m.gClusterMem.Value(), leftBarW, true, nil),
				memPct,
				m.theme.StyleFG(m.theme.Muted).Render(fmt.Sprintf("%s/%s (req %.0f%%)", formatBytes(s.UsageMemoryBytes), formatBytes(s.AllocatableMemoryBytes), memReqPct)),
			),
		}

		rightLines := []string{
			" " + m.theme.StyleFG(m.theme.Muted).Render(fmt.Sprintf("Pods scheduled: %d · Vols in use: %d · Images: %d", totalPods, totalVols, s.ImagesCount)),
			m.renderPressureRow("CPU Stall", m.gCPUStall.Value(), rightBarW, 5, 15),
			m.renderPressureRow("MEM Stall", m.gMemStall.Value(), rightBarW, 3, 10),
		}
		if h >= 6 {
			leftLines = append(leftLines, " "+m.theme.StyleFG(m.theme.Subtle).Render(fmt.Sprintf("Allocatable: %s CPU · %s RAM across %d nodes", formatCores(s.AllocatableCPUMillis), formatBytes(s.AllocatableMemoryBytes), s.NodesCount)))
			rightLines = append(rightLines, m.renderPressureRow("I/O Stall", m.gIOStall.Value(), rightBarW, 5, 15))
		}

		maxRows := max(len(leftLines), len(rightLines))
		combined := make([]string, maxRows)
		sep := m.theme.StyleFG(m.theme.Border).Render("│")
		for i := 0; i < maxRows; i++ {
			l := ""
			if i < len(leftLines) {
				l = leftLines[i]
			}
			r := ""
			if i < len(rightLines) {
				r = rightLines[i]
			}
			combined[i] = bt.FitLine(l, leftW-1) + sep + bt.FitLine(r, rightW)
		}
		body = strings.Join(combined, "\n")
	} else {
		barW := clampInt(innerW-28, 8, 28)
		body = strings.Join([]string{
			statusLine,
			fmt.Sprintf(" CPU  %s %5.1f%%  %s/%s", bt.RenderMeter(m.theme, m.gClusterCPU.Value(), barW, true, nil), cpuPct, formatCores(s.UsageCPUMillis), formatCores(s.AllocatableCPUMillis)),
			fmt.Sprintf(" MEM  %s %5.1f%%  %s/%s", bt.RenderMeter(m.theme, m.gClusterMem.Value(), barW, true, nil), memPct, formatBytes(s.UsageMemoryBytes), formatBytes(s.AllocatableMemoryBytes)),
		}, "\n")
	}

	return bt.RenderPanel(m.theme, bt.PanelOpts{
		Title:      fmt.Sprintf("Nodes Summary (%d)", s.NodesCount),
		RightTitle: fmt.Sprintf("25%% summary · %d pods", totalPods),
		Width:      w,
		Height:     h,
		Focused:    false,
	}, body)
}

func (m *OverviewModel) renderNodesListPanel(w, h int) string {
	nodes := m.filteredSortedNodes()
	if m.nodeIdx >= len(nodes) {
		m.nodeIdx = max(0, len(nodes)-1)
	}

	rows := make([]bt.TableRow, 0, len(nodes))
	for _, n := range nodes {
		cpuPct := ratioPct(float64(n.UsageCPUMillis), float64(n.AllocatableCPUMillis))
		memPct := ratioPct(float64(n.UsageMemoryBytes), float64(n.AllocatableMemoryBytes))
		psi := maxPSI(n.PSI)

		statusCell := m.renderNodeStatusCell(n)
		role := "worker"
		if len(n.Roles) > 0 {
			role = strings.Join(n.Roles, ",")
		}
		cpuCell := fmt.Sprintf("%s %4.0f%% %s",
			bt.RenderMeter(m.theme, cpuPct/100, 7, true, nil),
			cpuPct,
			m.theme.StyleFG(m.theme.Muted).Render(formatCores(n.UsageCPUMillis)),
		)
		memCell := fmt.Sprintf("%s %4.0f%% %s",
			bt.RenderMeter(m.theme, memPct/100, 7, true, nil),
			memPct,
			m.theme.StyleFG(m.theme.Muted).Render(formatBytes(n.UsageMemoryBytes)),
		)
		psiCol := m.theme.Muted
		if psi >= 15 {
			psiCol = m.theme.Crit
		} else if psi >= 5 {
			psiCol = m.theme.Warn
		}
		psiCell := m.theme.StyleFG(psiCol).Render(fmt.Sprintf("%.1f%%", psi))

		rows = append(rows, bt.TableRow{
			Cells: []string{
				statusCell,
				m.theme.StyleFG(m.theme.Text).Bold(true).Render(n.Name),
				m.theme.StyleFG(m.theme.Muted).Render(role),
				cpuCell,
				memCell,
				m.theme.StyleFG(m.theme.Text).Render(fmt.Sprintf("%d", n.PodsCount)),
				psiCell,
				m.theme.StyleFG(m.theme.Muted).Render(emptyDash(n.TimeSinceStart)),
				m.theme.StyleFG(m.theme.Subtle).Render(emptyDash(n.KubeletVersion)),
			},
		})
	}

	sortCol, sortAsc := m.nodeSortColIndex()
	tableBody := bt.RenderTable(m.theme, nodeTableColumns, rows, bt.TableOpts{
		Width:       w - 2,
		Height:      h - 2,
		Selected:    m.nodeIdx,
		Focused:     !m.inspector.open,
		SortCol:     sortCol,
		SortAsc:     sortAsc,
		EmptyText:   "No nodes match filter",
		FilterQuery: m.nodeFilter,
	})

	title := fmt.Sprintf("Nodes (%d/%d)", len(nodes), len(m.snap.Nodes))
	rightTitle := "s sort · / filter · Enter inspect"
	footerL := "↑/↓ navigate · Enter open Node Inspector Modal"
	footerR := ""
	if m.nodeFiltering {
		rightTitle = m.theme.StyleFG(m.theme.Accent).Bold(true).Render("filter: " + m.nodeFilter + "▌")
		footerL = "type to filter · Enter apply · Esc clear"
	} else if m.nodeFilter != "" {
		rightTitle = m.theme.StyleFG(m.theme.Warn).Render(fmt.Sprintf("filter: %q (/ edit · esc clear)", m.nodeFilter))
	}

	return bt.RenderPanel(m.theme, bt.PanelOpts{
		Title:       title,
		RightTitle:  rightTitle,
		FooterLeft:  footerL,
		FooterRight: footerR,
		Width:       w,
		Height:      h,
		Focused:     !m.inspector.open,
	}, tableBody)
}

func (m *OverviewModel) renderNodeStatusCell(n snapshot.NodeData) string {
	switch {
	case n.Status != "Ready":
		return m.theme.StyleFG(m.theme.Crit).Bold(true).Render("✕ " + emptyDash(n.Status))
	case len(n.Pressures) > 0:
		return m.theme.StyleFG(m.theme.Warn).Bold(true).Render("▲ Press")
	case n.Unschedulable:
		return m.theme.StyleFG(m.theme.Muted).Render("○ Cordon")
	default:
		return m.theme.StyleFG(m.theme.OK).Render("● Ready")
	}
}

// renderInspectorModal renders the unified floating modal for either a Node or a Pod
// with internal pill tabs ([1 Info] [2 Pods/Logs] [3 Events] [4 YAML]) and inline
// back-crumb navigation when drilling from a Node's [Pods] tab into a Pod.
func (m *OverviewModel) renderInspectorModal(w, h int) string {
	mw := clampInt(int(float64(w)*0.86), 58, 124)
	mh := clampInt(int(float64(h)*0.82), 16, 36)
	innerW := max(40, mw-4)
	innerH := max(8, mh-2)

	if m.inspector.kind == hotspotNode {
		node, ok := m.snap.NodeByName(m.inspector.nodeName)
		if !ok {
			return bt.RenderPanel(m.theme, bt.PanelOpts{
				Title:   "Node Inspector",
				Width:   mw,
				Height:  mh,
				Focused: true,
			}, "  Node no longer present in snapshot.")
		}
		pills := m.renderModalPills([]string{"1 Info", "2 Pods", "3 Events", "4 YAML"}, m.inspector.activeTab)
		var body string
		footerL := "1-4 / tab view · esc close"
		switch m.inspector.activeTab {
		case modalTabInfo:
			body = m.renderNodeModalInfo(node, innerW)
		case modalTabSecond:
			body = m.renderNodeModalPods(node, innerW, innerH)
			footerL = "↑/↓ select pod · enter inspect pod (inline swap) · 1-4 view · esc close"
		case modalTabEvents:
			body = m.renderNodeModalEvents(node, innerW, innerH)
			footerL = "↑/↓ scroll · 1-4 view · esc close"
		case modalTabYAML:
			body = m.renderNodeModalYAML(node, innerW, innerH)
			footerL = "↑/↓ scroll YAML · 1-4 view · esc close"
		}
		return bt.RenderPanel(m.theme, bt.PanelOpts{
			Title:       "Node: " + node.Name,
			RightTitle:  pills + "  " + m.theme.StyleFG(m.theme.Subtle).Render("esc ✕"),
			FooterLeft:  footerL,
			FooterRight: "floating modal",
			Width:       mw,
			Height:      mh,
			Focused:     true,
		}, body)
	}

	// Pod Inspector Modal (opened from Overview Hotspots OR swapped inline from Node [Pods]).
	pod, ok := m.snap.PodByKey(m.inspector.podNS, m.inspector.podName)
	if !ok {
		return bt.RenderPanel(m.theme, bt.PanelOpts{
			Title:   "Pod Inspector",
			Width:   mw,
			Height:  mh,
			Focused: true,
		}, "  Pod no longer present in snapshot.")
	}
	title := fmt.Sprintf("Pod: %s/%s", pod.Namespace, pod.Name)
	footerL := "1-4 / tab view · esc close"
	if m.inspector.parentNode != "" {
		title = fmt.Sprintf("← Node: %s  ›  Pod: %s/%s", m.inspector.parentNode, pod.Namespace, pod.Name)
		footerL = "1-4 / tab view · esc back to Node: " + m.inspector.parentNode
	}
	pills := m.renderModalPills([]string{"1 Info", "2 Logs", "3 Events", "4 YAML"}, m.inspector.activeTab)

	var body string
	switch m.inspector.activeTab {
	case modalTabInfo:
		body = m.renderPodModalInfo(pod, innerW)
	case modalTabSecond:
		body = m.renderPodModalLogs(pod, innerW, innerH)
	case modalTabEvents:
		body = m.renderPodModalEvents(pod, innerW, innerH)
	case modalTabYAML:
		body = m.renderPodModalYAML(pod, innerW, innerH)
	}

	return bt.RenderPanel(m.theme, bt.PanelOpts{
		Title:       title,
		RightTitle:  pills + "  " + m.theme.StyleFG(m.theme.Subtle).Render("esc ✕"),
		FooterLeft:  footerL,
		FooterRight: "single-modal swap",
		Width:       mw,
		Height:      mh,
		Focused:     true,
	}, body)
}

func (m *OverviewModel) renderModalPills(labels []string, active modalTab) string {
	parts := make([]string, 0, len(labels))
	for i, lbl := range labels {
		if modalTab(i) == active {
			st := lipgloss.NewStyle().Bold(true)
			if m.theme.Monochrome {
				st = st.Reverse(true)
			} else {
				st = st.Background(m.theme.PillActiveBg).Foreground(m.theme.PillActiveFg)
			}
			parts = append(parts, st.Render(" "+lbl+" "))
		} else {
			st := m.theme.StyleFG(m.theme.Muted)
			if m.theme.Monochrome {
				st = lipgloss.NewStyle().Faint(true)
			}
			parts = append(parts, st.Render(" "+lbl+" "))
		}
	}
	return strings.Join(parts, " ")
}

func (m *OverviewModel) renderNodeModalInfo(n snapshot.NodeData, innerW int) string {
	cpuPct := ratioPct(float64(n.UsageCPUMillis), float64(n.AllocatableCPUMillis))
	memPct := ratioPct(float64(n.UsageMemoryBytes), float64(n.AllocatableMemoryBytes))
	cpuReqPct := ratioPct(float64(n.RequestedCPUMillis), float64(n.AllocatableCPUMillis))
	memReqPct := ratioPct(float64(n.RequestedMemoryBytes), float64(n.AllocatableMemoryBytes))

	barW := clampInt(innerW-42, 12, 34)
	roleStr := "worker"
	if len(n.Roles) > 0 {
		roleStr = strings.Join(n.Roles, ", ")
	}
	pressStr := "None"
	if len(n.Pressures) > 0 {
		pressStr = m.theme.StyleFG(m.theme.Warn).Bold(true).Render(strings.Join(n.Pressures, ", "))
	}
	schedStr := m.theme.StyleFG(m.theme.OK).Render("Schedulable")
	if n.Unschedulable {
		schedStr = m.theme.StyleFG(m.theme.Warn).Bold(true).Render("Cordoned (Unschedulable)")
	}

	lines := []string{
		fmt.Sprintf(" %s  Role: %s · IP: %s · Age: %s · %s",
			m.renderNodeStatusCell(n), roleStr, emptyDash(n.InternalIP), emptyDash(n.TimeSinceStart), schedStr),
		"",
		" " + m.theme.StyleFG(m.theme.Title).Bold(true).Render("Resources"),
		fmt.Sprintf("   CPU     %s %5.1f%%  %s / %s  (req %.0f%%)",
			bt.RenderMeter(m.theme, cpuPct/100, barW, true, nil), cpuPct,
			formatCores(n.UsageCPUMillis), formatCores(n.AllocatableCPUMillis), cpuReqPct),
		fmt.Sprintf("   Memory  %s %5.1f%%  %s / %s  (req %.0f%%)",
			bt.RenderMeter(m.theme, memPct/100, barW, true, nil), memPct,
			formatBytes(n.UsageMemoryBytes), formatBytes(n.AllocatableMemoryBytes), memReqPct),
		"",
		" " + m.theme.StyleFG(m.theme.Title).Bold(true).Render("Kernel & System"),
		fmt.Sprintf("   Kubelet  %-14s   OS Image   %s", emptyDash(n.KubeletVersion), emptyDash(n.OSImage)),
		fmt.Sprintf("   Arch     %-14s   Runtime    %s", emptyDash(n.Architecture), emptyDash(n.ContainerRuntimeVersion)),
		fmt.Sprintf("   Pods     %-14d   Volumes    %d in use · Pressures: %s", n.PodsCount, n.VolumesInUse, pressStr),
		"",
		" " + m.theme.StyleFG(m.theme.Title).Bold(true).Render("Kernel Pressure (PSI)"),
		fmt.Sprintf("   CPU Stall  %s %5.1f%%    MEM Stall  %s %5.1f%%    I/O Stall %5.1f%%",
			bt.RenderMeter(m.theme, math.Min(1, n.PSI.CPUStallPct/25), 12, true, nil), n.PSI.CPUStallPct,
			bt.RenderMeter(m.theme, math.Min(1, n.PSI.MemStallPct/25), 12, true, nil), n.PSI.MemStallPct,
			n.PSI.IOStallPct),
	}
	return strings.Join(lines, "\n")
}

func (m *OverviewModel) renderNodeModalPods(n snapshot.NodeData, innerW, innerH int) string {
	pods := m.snap.PodsOnNode(n.Name)
	sort.Slice(pods, func(i, j int) bool {
		if pods[i].UsageCPUMillis != pods[j].UsageCPUMillis {
			return pods[i].UsageCPUMillis > pods[j].UsageCPUMillis
		}
		return pods[i].Name < pods[j].Name
	})

	if m.inspector.podRowIdx >= len(pods) {
		m.inspector.podRowIdx = max(0, len(pods)-1)
	}

	cols := []bt.TableColumn{
		{Title: "STATUS", Width: 11, Priority: 0},
		{Title: "NAMESPACE", Width: 12, Priority: 1},
		{Title: "POD", Width: 22, FlexWeight: 2, Priority: 0},
		{Title: "CPU", Width: 8, AlignRight: true, Priority: 0},
		{Title: "MEM", Width: 8, AlignRight: true, Priority: 0},
		{Title: "RST", Width: 4, AlignRight: true, Priority: 1},
		{Title: "AGE", Width: 5, AlignRight: true, Priority: 2},
	}
	rows := make([]bt.TableRow, 0, len(pods))
	for _, p := range pods {
		stCol := m.theme.OK
		stGlyph := "●"
		if isUnhealthyPodStatus(p.Status) {
			stCol = m.theme.Crit
			stGlyph = "✕"
		}
		rows = append(rows, bt.TableRow{
			Cells: []string{
				m.theme.StyleFG(stCol).Render(stGlyph + " " + truncatePlain(p.Status, 9)),
				m.theme.StyleFG(m.theme.Muted).Render(p.Namespace),
				m.theme.StyleFG(m.theme.Text).Bold(true).Render(p.Name),
				m.theme.StyleFG(m.theme.Text).Render(formatCores(p.UsageCPUMillis)),
				m.theme.StyleFG(m.theme.Text).Render(formatBytes(p.UsageMemoryBytes)),
				m.theme.StyleFG(m.theme.Muted).Render(fmt.Sprintf("%d", p.Restarts)),
				m.theme.StyleFG(m.theme.Subtle).Render(emptyDash(p.TimeSince)),
			},
		})
	}

	return bt.RenderTable(m.theme, cols, rows, bt.TableOpts{
		Width:     innerW + 2,
		Height:    innerH,
		Selected:  m.inspector.podRowIdx,
		Focused:   true,
		SortCol:   3,
		SortAsc:   false,
		EmptyText: "No pods scheduled on " + n.Name,
	})
}

func (m *OverviewModel) renderNodeModalEvents(n snapshot.NodeData, innerW, innerH int) string {
	events := []struct {
		typ, age, reason, msg string
	}{
		{"Normal", "4m", "NodeReady", fmt.Sprintf("Node %s status is now: NodeReady", n.Name)},
		{"Normal", "18m", "Starting", fmt.Sprintf("kubelet %s reporting healthy cgroup v2 PSI counters", emptyDash(n.KubeletVersion))},
	}
	if len(n.Pressures) > 0 {
		events = append([]struct{ typ, age, reason, msg string }{
			{"Warning", "1m", "NodeHasPressure", fmt.Sprintf("Active node condition(s): %s", strings.Join(n.Pressures, ", "))},
		}, events...)
	}
	if n.Unschedulable {
		events = append([]struct{ typ, age, reason, msg string }{
			{"Warning", "9m", "NodeNotSchedulable", fmt.Sprintf("Node %s marked unschedulable (cordoned)", n.Name)},
		}, events...)
	}

	lines := []string{
		" " + m.theme.StyleFG(m.theme.Muted).Bold(true).Render(fmt.Sprintf("%-9s %-6s %-18s %s", "TYPE", "AGE", "REASON", "MESSAGE")),
		m.theme.StyleFG(m.theme.Border).Render(strings.Repeat("─", innerW+2)),
	}
	for _, ev := range events {
		col := m.theme.OK
		glyph := "●"
		if ev.typ == "Warning" {
			col = m.theme.Warn
			glyph = "▲"
		}
		lines = append(lines, fmt.Sprintf(" %s %-6s %-18s %s",
			m.theme.StyleFG(col).Bold(ev.typ == "Warning").Render(fmt.Sprintf("%s %-7s", glyph, ev.typ)),
			m.theme.StyleFG(m.theme.Muted).Render(ev.age),
			m.theme.StyleFG(m.theme.Text).Bold(true).Render(ev.reason),
			m.theme.StyleFG(m.theme.Text).Render(ev.msg),
		))
	}
	return sliceScroll(lines, m.inspector.scrollLines, innerH)
}

func (m *OverviewModel) renderNodeModalYAML(n snapshot.NodeData, innerW, innerH int) string {
	raw := []string{
		"apiVersion: v1",
		"kind: Node",
		"metadata:",
		"  name: " + n.Name,
		"  labels:",
		"    kubernetes.io/arch: " + emptyDash(n.Architecture),
		"    kubernetes.io/os: linux",
		"spec:",
		fmt.Sprintf("  unschedulable: %t", n.Unschedulable),
		"status:",
		"  allocatable:",
		fmt.Sprintf("    cpu: %dm", n.AllocatableCPUMillis),
		fmt.Sprintf("    memory: %s", formatBytes(n.AllocatableMemoryBytes)),
		"  nodeInfo:",
		"    kubeletVersion: " + emptyDash(n.KubeletVersion),
		"    osImage: " + emptyDash(n.OSImage),
		"    containerRuntimeVersion: " + emptyDash(n.ContainerRuntimeVersion),
		"  addresses:",
		"    - type: InternalIP",
		"      address: " + emptyDash(n.InternalIP),
	}
	styled := make([]string, len(raw))
	for i, line := range raw {
		styled[i] = " " + m.highlightYAMLLine(line)
	}
	return sliceScroll(styled, m.inspector.scrollLines, innerH)
}

func (m *OverviewModel) renderPodModalInfo(p snapshot.PodData, innerW int) string {
	stCol := m.theme.OK
	if isUnhealthyPodStatus(p.Status) {
		stCol = m.theme.Crit
	}
	lines := []string{
		fmt.Sprintf(" %s  Node: %s · IP: %s · Age: %s · Restarts: %d",
			m.theme.StyleFG(stCol).Bold(true).Render("● "+p.Status),
			emptyDash(p.Node), emptyDash(p.IP), emptyDash(p.TimeSince), p.Restarts),
		"",
		fmt.Sprintf(" %-14s %-24s   %-14s %s",
			m.theme.StyleFG(m.theme.Muted).Render("CPU Usage"),
			m.theme.StyleFG(m.theme.Text).Bold(true).Render(fmt.Sprintf("%dm / %dm req", p.UsageCPUMillis, p.RequestedCPUMillis)),
			m.theme.StyleFG(m.theme.Muted).Render("CFS Throttle"),
			m.theme.StyleFG(m.theme.Text).Render(fmt.Sprintf("%.1f%%", p.CPUThrottledPct)),
		),
		fmt.Sprintf(" %-14s %-24s   %-14s %s",
			m.theme.StyleFG(m.theme.Muted).Render("Memory Usage"),
			m.theme.StyleFG(m.theme.Text).Bold(true).Render(fmt.Sprintf("%s / %s req", formatBytes(p.UsageMemoryBytes), formatBytes(p.RequestedMemoryBytes))),
			m.theme.StyleFG(m.theme.Muted).Render("Containers"),
			m.theme.StyleFG(m.theme.Text).Render(fmt.Sprintf("%d/%d Ready", p.ReadyContainers, p.TotalContainers)),
		),
		"",
		" " + m.theme.StyleFG(m.theme.Title).Bold(true).Render("Containers"),
	}
	for _, c := range p.Containers {
		lines = append(lines, fmt.Sprintf("   • %-18s  CPU %-7s  MEM %-8s  Throt %4.1f%%  Rst %d",
			truncatePlain(c.Name, 18),
			fmt.Sprintf("%dm", c.UsageCPUMillis),
			formatBytes(c.UsageMemBytes),
			c.CPUThrottledPct,
			c.RestartCount,
		))
	}
	if len(p.Containers) == 0 {
		lines = append(lines, "   "+m.theme.StyleFG(m.theme.Muted).Render("(no per-container metrics available)"))
	}
	return strings.Join(lines, "\n")
}

func (m *OverviewModel) renderPodModalLogs(p snapshot.PodData, innerW, innerH int) string {
	cName := "app"
	if len(p.Containers) > 0 {
		cName = p.Containers[0].Name
	}
	lines := []string{
		" " + m.theme.StyleFG(m.theme.Muted).Render(fmt.Sprintf("Stream preview (%s/%s :: %s) — live tail in Phase 1", p.Namespace, p.Name, cName)),
		m.theme.StyleFG(m.theme.Border).Render(strings.Repeat("─", innerW+2)),
		" " + m.theme.StyleFG(m.theme.Subtle).Render("2026-11-21T17:10:02Z") + "  " + m.theme.StyleFG(m.theme.OK).Render("INFO ") + " listening on :8080 (ready)",
		" " + m.theme.StyleFG(m.theme.Subtle).Render("2026-11-21T17:10:15Z") + "  " + m.theme.StyleFG(m.theme.OK).Render("INFO ") + " GET /healthz 200 0.4ms",
		" " + m.theme.StyleFG(m.theme.Subtle).Render("2026-11-21T17:10:42Z") + "  " + m.theme.StyleFG(m.theme.Warn).Render("WARN ") + " upstream latency spike 148ms (retrying)",
		" " + m.theme.StyleFG(m.theme.Subtle).Render("2026-11-21T17:11:01Z") + "  " + m.theme.StyleFG(m.theme.OK).Render("INFO ") + " worker pool recovered (p99=14ms)",
	}
	return sliceScroll(lines, m.inspector.scrollLines, innerH)
}

func (m *OverviewModel) renderPodModalEvents(p snapshot.PodData, innerW, innerH int) string {
	lines := []string{
		" " + m.theme.StyleFG(m.theme.Muted).Bold(true).Render(fmt.Sprintf("%-9s %-6s %-16s %s", "TYPE", "AGE", "REASON", "MESSAGE")),
		m.theme.StyleFG(m.theme.Border).Render(strings.Repeat("─", innerW+2)),
		fmt.Sprintf(" %s %-6s %-16s Successfully assigned %s/%s to %s",
			m.theme.StyleFG(m.theme.OK).Render("● Normal "), m.theme.StyleFG(m.theme.Muted).Render(emptyDash(p.TimeSince)), "Scheduled", p.Namespace, p.Name, emptyDash(p.Node)),
	}
	if p.Restarts > 0 {
		lines = append(lines, fmt.Sprintf(" %s %-6s %-16s Back-off restarting failed container (%d restarts)",
			m.theme.StyleFG(m.theme.Warn).Bold(true).Render("▲ Warning"), m.theme.StyleFG(m.theme.Muted).Render("2m"), "BackOff", p.Restarts))
	}
	return sliceScroll(lines, m.inspector.scrollLines, innerH)
}

func (m *OverviewModel) renderPodModalYAML(p snapshot.PodData, innerW, innerH int) string {
	raw := []string{
		"apiVersion: v1",
		"kind: Pod",
		"metadata:",
		"  name: " + p.Name,
		"  namespace: " + p.Namespace,
		"spec:",
		"  nodeName: " + emptyDash(p.Node),
		"status:",
		"  phase: " + emptyDash(p.Status),
		"  podIP: " + emptyDash(p.IP),
		fmt.Sprintf("  readyContainers: %d/%d", p.ReadyContainers, p.TotalContainers),
		fmt.Sprintf("  restarts: %d", p.Restarts),
	}
	styled := make([]string, len(raw))
	for i, line := range raw {
		styled[i] = " " + m.highlightYAMLLine(line)
	}
	return sliceScroll(styled, m.inspector.scrollLines, innerH)
}

func (m *OverviewModel) highlightYAMLLine(line string) string {
	if m.theme.Monochrome {
		return line
	}
	idx := strings.Index(line, ":")
	if idx < 0 {
		return m.theme.StyleFG(m.theme.Text).Render(line)
	}
	key := line[:idx+1]
	val := line[idx+1:]
	return m.theme.StyleFG(m.theme.Accent).Render(key) + m.theme.StyleFG(m.theme.Text).Render(val)
}

func sliceScroll(lines []string, offset, height int) string {
	if len(lines) == 0 {
		return ""
	}
	if offset < 0 {
		offset = 0
	}
	if offset >= len(lines) {
		offset = len(lines) - 1
	}
	end := min(len(lines), offset+max(1, height))
	return strings.Join(lines[offset:end], "\n")
}

func maxPSI(p snapshot.PSIData) float64 {
	return math.Max(p.CPUStallPct, math.Max(p.MemStallPct, p.IOStallPct))
}
