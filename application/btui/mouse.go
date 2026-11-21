package btui

import (
	"math"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/vladimirvivien/ktop/ui/bt"
)

const doubleClickWindow = 450 * time.Millisecond

type rect struct {
	x, y, w, h int
}

func (r rect) contains(px, py int) bool {
	return px >= r.x && px < r.x+r.w && py >= r.y && py < r.y+r.h
}

type overviewLayout struct {
	showND   bool
	single   bool
	health   rect
	fleet    rect
	cpu      rect
	mem      rect
	net      rect
	disk     rect
	psi      rect
	hotspots rect
}

func (m *OverviewModel) computeOverviewLayout(w, h int) overviewLayout {
	const topY = 3
	availH := max(8, h-4)

	if w < 92 {
		h1 := clampInt(availH/5, 5, 6)
		h2 := clampInt(availH/4, 5, 9)
		h3 := clampInt(availH/4, 5, 9)
		h4 := max(5, availH-h1-h2-h3)
		return overviewLayout{
			single:   true,
			health:   rect{0, topY, w, h1},
			cpu:      rect{0, topY + h1, w, h2},
			mem:      rect{0, topY + h1 + h2, w, h3},
			hotspots: rect{0, topY + h1 + h2 + h3, w, h4},
		}
	}

	leftW := w / 2
	rightW := w - leftW
	showND := m.showNetDisk() && availH >= 20

	var r1H, r2H, r3H, r4H int
	if showND {
		r1H = clampInt(int(math.Round(float64(availH)*0.18)), 5, 7)
		r4H = clampInt(int(math.Round(float64(availH)*0.22)), 6, 9)
		rem := max(6, availH-r1H-r4H)
		r2H = max(5, int(math.Round(float64(rem)*0.60)))
		r3H = max(4, rem-r2H)
		diff := availH - (r1H + r2H + r3H + r4H)
		r2H = max(4, r2H+diff)
	} else {
		r1H = clampInt(int(math.Round(float64(availH)*0.20)), 5, 7)
		r4H = clampInt(int(math.Round(float64(availH)*0.30)), 6, 12)
		r2H = max(5, availH-r1H-r4H)
	}

	y1 := topY
	y2 := y1 + r1H
	y3 := y2 + r2H
	y4 := y3
	if showND {
		y4 = y3 + r3H
	}

	return overviewLayout{
		showND:   showND,
		health:   rect{0, y1, leftW, r1H},
		fleet:    rect{leftW, y1, rightW, r1H},
		cpu:      rect{0, y2, leftW, r2H},
		mem:      rect{leftW, y2, rightW, r2H},
		net:      rect{0, y3, leftW, r3H},
		disk:     rect{leftW, y3, rightW, r3H},
		psi:      rect{0, y4, leftW, r4H},
		hotspots: rect{leftW, y4, rightW, r4H},
	}
}

func (m *OverviewModel) computeModalRect(w, h int) rect {
	mw := clampInt(int(float64(w)*0.86), 58, 124)
	mh := clampInt(int(float64(h)*0.82), 16, 36)
	mx := max(0, (w-mw)/2)
	my := max(0, (h-mh)/2)
	return rect{x: mx, y: my, w: mw, h: mh}
}

func (m *OverviewModel) handleMouseClick(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	if msg.Button != tea.MouseLeft {
		return m, nil
	}

	w := max(m.width, 40)
	h := max(m.height, 16)
	x, y := msg.X, msg.Y

	if m.inspector.open && m.snap != nil {
		return m.handleModalClick(x, y, w, h)
	}

	// Top 3-row bordered tabs hit-test.
	if y >= 0 && y < 3 {
		for _, tb := range bt.TabBounds(w, overviewTabs) {
			if x >= tb.StartX && x < tb.EndX {
				if tb.Index < int(pageActiveCount) {
					m.activePage = pageID(tb.Index)
					m.nodeFiltering = false
				}
				return m, nil
			}
		}
		return m, nil
	}

	if m.snap == nil {
		return m, nil
	}

	if m.activePage == pageNodes {
		return m.handleNodesClick(x, y, w, h)
	}
	return m.handleOverviewClick(x, y, w, h)
}

func (m *OverviewModel) handleMouseWheel(msg tea.MouseWheelMsg) (tea.Model, tea.Cmd) {
	delta := 0
	switch msg.Button {
	case tea.MouseWheelUp:
		delta = -1
	case tea.MouseWheelDown:
		delta = 1
	default:
		return m, nil
	}

	if m.inspector.open && m.snap != nil {
		if m.inspector.kind == hotspotNode && m.inspector.activeTab == modalTabSecond {
			pods := m.snap.PodsOnNode(m.inspector.nodeName)
			if len(pods) > 0 {
				m.inspector.podRowIdx = clampInt(m.inspector.podRowIdx+delta, 0, len(pods)-1)
			}
		} else {
			m.inspector.scrollLines = max(0, m.inspector.scrollLines+delta)
		}
		return m, nil
	}

	if m.activePage == pageNodes {
		nodes := m.filteredSortedNodes()
		if len(nodes) > 0 {
			m.nodeIdx = clampInt(m.nodeIdx+delta, 0, len(nodes)-1)
		}
		return m, nil
	}

	if len(m.hotspots) > 0 {
		m.focus = panelHotspots
		m.hotspotIdx = clampInt(m.hotspotIdx+delta, 0, len(m.hotspots)-1)
	}
	return m, nil
}

func (m *OverviewModel) handleOverviewClick(x, y, w, h int) (tea.Model, tea.Cmd) {
	lay := m.computeOverviewLayout(w, h)
	switch {
	case lay.hotspots.contains(x, y):
		m.focus = panelHotspots
		row := y - (lay.hotspots.y + 1)
		if row >= 0 && row < len(m.hotspots) && row < lay.hotspots.h-2 {
			now := time.Now()
			isSecondClick := row == m.hotspotIdx && m.lastClickTarget == "hotspot" && now.Sub(m.lastClickAt) <= doubleClickWindow
			m.hotspotIdx = row
			m.lastClickTarget = "hotspot"
			m.lastClickAt = now
			if isSecondClick {
				m.openSelectedHotspot()
			}
		}
	case lay.health.contains(x, y):
		m.focus = panelHealth
	case !lay.single && lay.fleet.contains(x, y):
		m.focus = panelFleet
	case lay.cpu.contains(x, y):
		m.focus = panelCPU
	case lay.mem.contains(x, y):
		m.focus = panelMem
	case lay.showND && lay.net.contains(x, y):
		m.focus = panelNet
	case lay.showND && lay.disk.contains(x, y):
		m.focus = panelDisk
	case !lay.single && lay.psi.contains(x, y):
		m.focus = panelPSI
	}
	return m, nil
}

func (m *OverviewModel) handleNodesClick(x, y, w, h int) (tea.Model, tea.Cmd) {
	const topY = 3
	availH := max(8, h-4)
	summaryH := clampInt(availH/4, 5, 11)
	listY := topY + summaryH
	listH := max(5, availH-summaryH)

	if y < listY || y >= listY+listH {
		return m, nil
	}

	// Table header row sits 1 row inside the list panel top border (y == listY+1).
	if y == listY+1 {
		m.nodeSort = (m.nodeSort + 1) % sortNodeCount
		return m, nil
	}

	// Data rows start after header + divider (listY+3 when innerH >= 3, else listY+2).
	innerH := listH - 2
	dataStartY := listY + 2
	if innerH >= 3 {
		dataStartY = listY + 3
	}
	bodyH := max(0, listY+listH-1-dataStartY)
	if bodyH == 0 || y < dataStartY || y >= dataStartY+bodyH {
		return m, nil
	}

	nodes := m.filteredSortedNodes()
	if len(nodes) == 0 {
		return m, nil
	}
	scrollStart := 0
	if m.nodeIdx >= bodyH {
		scrollStart = m.nodeIdx - bodyH + 1
	}
	clickedIdx := scrollStart + (y - dataStartY)
	if clickedIdx < 0 || clickedIdx >= len(nodes) {
		return m, nil
	}

	now := time.Now()
	isSecondClick := clickedIdx == m.nodeIdx && m.lastClickTarget == "node" && now.Sub(m.lastClickAt) <= doubleClickWindow
	m.nodeIdx = clickedIdx
	m.lastClickTarget = "node"
	m.lastClickAt = now

	if isSecondClick {
		m.inspector = inspectorState{
			open:     true,
			kind:     hotspotNode,
			nodeName: nodes[clickedIdx].Name,
		}
	}
	return m, nil
}

func (m *OverviewModel) handleModalClick(x, y, w, h int) (tea.Model, tea.Cmd) {
	mr := m.computeModalRect(w, h)

	// Clicking anywhere on the dimmed backdrop outside the modal dismisses it.
	if !mr.contains(x, y) {
		m.inspector = inspectorState{}
		return m, nil
	}

	// Clicking the modal's top border: check back-crumb, internal pill tabs, or "esc ✕".
	if y == mr.y {
		relX := x - mr.x
		// Rightmost 9 columns host "esc ✕ ─╮".
		if relX >= mr.w-10 {
			m.inspector = inspectorState{}
			return m, nil
		}

		// Left back-crumb on swapped Pod modal ("╭─ ← Node: ...").
		if m.inspector.kind == hotspotPod && m.inspector.parentNode != "" && relX >= 2 && relX <= 22 {
			parent := m.inspector.parentNode
			m.inspector = inspectorState{
				open:      true,
				kind:      hotspotNode,
				nodeName:  parent,
				activeTab: modalTabSecond,
			}
			return m, nil
		}

		// Match internal pill tabs right-aligned before "esc ✕".
		labels := []string{"1 Info", "2 Pods", "3 Events", "4 YAML"}
		if m.inspector.kind == hotspotPod {
			labels = []string{"1 Info", "2 Logs", "3 Events", "4 YAML"}
		}
		if tabIdx, ok := hitTestModalPills(mr.w, relX, labels); ok {
			m.inspector.activeTab = modalTab(tabIdx)
			m.inspector.scrollLines = 0
			return m, nil
		}
		return m, nil
	}

	// Clicking rows inside Node modal's [2 Pods] table.
	if m.inspector.kind == hotspotNode && m.inspector.activeTab == modalTabSecond {
		innerH := mr.h - 2
		dataStartY := mr.y + 2
		if innerH >= 3 {
			dataStartY = mr.y + 3
		}
		bodyH := max(0, mr.y+mr.h-1-dataStartY)
		if bodyH > 0 && y >= dataStartY && y < dataStartY+bodyH {
			pods := m.snap.PodsOnNode(m.inspector.nodeName)
			sort.Slice(pods, func(i, j int) bool {
				if pods[i].UsageCPUMillis != pods[j].UsageCPUMillis {
					return pods[i].UsageCPUMillis > pods[j].UsageCPUMillis
				}
				return pods[i].Name < pods[j].Name
			})
			scrollStart := 0
			if m.inspector.podRowIdx >= bodyH {
				scrollStart = m.inspector.podRowIdx - bodyH + 1
			}
			clickedIdx := scrollStart + (y - dataStartY)
			if clickedIdx >= 0 && clickedIdx < len(pods) {
				now := time.Now()
				isSecondClick := clickedIdx == m.inspector.podRowIdx && m.lastClickTarget == "modal-pod" && now.Sub(m.lastClickAt) <= doubleClickWindow
				m.inspector.podRowIdx = clickedIdx
				m.lastClickTarget = "modal-pod"
				m.lastClickAt = now
				if isSecondClick {
					p := pods[clickedIdx]
					m.inspector = inspectorState{
						open:       true,
						kind:       hotspotPod,
						podNS:      p.Namespace,
						podName:    p.Name,
						parentNode: m.inspector.nodeName,
						activeTab:  modalTabInfo,
					}
				}
			}
		}
	}

	return m, nil
}

func (m *OverviewModel) openSelectedHotspot() {
	if len(m.hotspots) == 0 || m.hotspotIdx < 0 || m.hotspotIdx >= len(m.hotspots) {
		return
	}
	item := m.hotspots[m.hotspotIdx]
	if item.kind == hotspotNode && item.node != nil {
		m.inspector = inspectorState{
			open:     true,
			kind:     hotspotNode,
			nodeName: item.node.Name,
		}
	} else if item.kind == hotspotPod && item.pod != nil {
		m.inspector = inspectorState{
			open:    true,
			kind:    hotspotPod,
			podNS:   item.pod.Namespace,
			podName: item.pod.Name,
		}
	}
}

// hitTestModalPills maps a relative X coordinate on the modal top border to the
// clicked pill index, mirroring RenderPanel's right-aligned border segment layout.
func hitTestModalPills(modalW, relX int, labels []string) (int, bool) {
	// Right segment inside RenderPanel is: " " + pills + "  esc ✕ " followed by "─╮" (2 cols).
	pillTexts := make([]string, len(labels))
	for i, lbl := range labels {
		pillTexts[i] = " " + lbl + " "
	}
	pillsCombined := strings.Join(pillTexts, " ")
	suffixW := lipgloss.Width("  esc ✕") + 1 + 2 // trailing space + "─╮"
	pillsEndX := modalW - suffixW
	pillsStartX := pillsEndX - lipgloss.Width(pillsCombined)

	if relX < pillsStartX || relX >= pillsEndX {
		return 0, false
	}
	cursor := pillsStartX
	for i, pt := range pillTexts {
		pw := lipgloss.Width(pt)
		if relX >= cursor && relX < cursor+pw {
			return i, true
		}
		cursor += pw + 1
	}
	return 0, false
}
