package btui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/vladimirvivien/ktop/ui/bt"
)

func TestOverviewModel_RenderPreview(t *testing.T) {
	hist := NewHistoryStore()
	_, snap := NewDemoGenerator(hist)
	m := NewOverviewModel(bt.ThemeDark, "all", true, hist, snap)
	m.Update(tea.WindowSizeMsg{Width: 126, Height: 34})

	plain := ansi.Strip(m.View().Content)
	for _, want := range []string{"1 Overview", "2 Nodes", "Cluster Health", "Fleet Status", "CPU", "Memory", "Network I/O", "Disk I/O", "Kernel Pressure", "Hotspots"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected rendered Overview to contain %q", want)
		}
	}
	t.Log("\n=== OVERVIEW ===\n" + plain)

	// Switch to Nodes page and log preview.
	m.Update(tea.KeyPressMsg{Code: '2', Text: "2"})
	nodesPlain := ansi.Strip(m.View().Content)
	for _, want := range []string{"Nodes Summary", "Nodes (5/5)", "worker-us-1a", "control-plane-1"} {
		if !strings.Contains(nodesPlain, want) {
			t.Fatalf("expected rendered Nodes page to contain %q", want)
		}
	}
	t.Log("\n=== NODES PAGE ===\n" + nodesPlain)

	// Open Node Inspector Modal and log preview.
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	modalPlain := ansi.Strip(m.View().Content)
	for _, want := range []string{"Node:", "1 Info", "2 Pods", "3 Events", "4 YAML"} {
		if !strings.Contains(modalPlain, want) {
			t.Fatalf("expected rendered Node modal to contain %q", want)
		}
	}
	t.Log("\n=== NODE MODAL ===\n" + modalPlain)
}

func TestOverviewModel_ResponsiveGeometry(t *testing.T) {
	sizes := []struct {
		name string
		w, h int
	}{
		{"compact_80x24", 80, 24},
		{"laptop_120x36", 120, 36},
		{"desktop_180x50", 180, 50},
	}

	for _, page := range []pageID{pageOverview, pageNodes} {
		for _, tc := range sizes {
			t.Run(tc.name, func(t *testing.T) {
				hist := NewHistoryStore()
				_, snap := NewDemoGenerator(hist)
				m := NewOverviewModel(bt.ThemeDark, "all", true, hist, snap)
				m.activePage = page
				m.Update(tea.WindowSizeMsg{Width: tc.w, Height: tc.h})

				view := m.View()
				if !view.AltScreen {
					t.Fatalf("expected AltScreen=true")
				}
				lines := strings.Split(view.Content, "\n")
				if len(lines) != tc.h {
					t.Fatalf("page %d expected %d lines, got %d", page, tc.h, len(lines))
				}
				for i, line := range lines {
					if lw := lipgloss.Width(line); lw > tc.w {
						t.Fatalf("page %d line %d width %d exceeds viewport width %d", page, i, lw, tc.w)
					}
				}
			})
		}
	}
}

func TestOverviewModel_NodesAndSingleModalSwap(t *testing.T) {
	hist := NewHistoryStore()
	gen, snap := NewDemoGenerator(hist)
	m := NewOverviewModel(bt.ThemeDark, "all", true, hist, snap)
	m.Update(tea.WindowSizeMsg{Width: 130, Height: 40})

	// Switch to Nodes tab, cycle sort, filter to worker-us-1a.
	m.Update(tea.KeyPressMsg{Code: '2', Text: "2"})
	if m.activePage != pageNodes {
		t.Fatalf("expected pageNodes")
	}
	m.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
	if m.nodeSort != sortNodeMem {
		t.Fatalf("expected sortNodeMem after 's', got %d", m.nodeSort)
	}
	m.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	for _, r := range "worker-us-1a" {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(m.filteredSortedNodes()) != 1 {
		t.Fatalf("expected 1 filtered node, got %d", len(m.filteredSortedNodes()))
	}

	// Open floating Node Inspector Modal.
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.inspector.open || m.inspector.kind != hotspotNode || m.inspector.nodeName != "worker-us-1a" {
		t.Fatalf("expected floating Node modal for worker-us-1a, got %+v", m.inspector)
	}

	// Switch modal internal tab to [2 Pods], then Enter to swap inline into Pod Inspector.
	m.Update(tea.KeyPressMsg{Code: '2', Text: "2"})
	if m.inspector.activeTab != modalTabSecond {
		t.Fatalf("expected modalTabSecond ([2 Pods])")
	}
	_ = m.View()

	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.inspector.open || m.inspector.kind != hotspotPod || m.inspector.parentNode != "worker-us-1a" {
		t.Fatalf("expected inline Pod swap with parentNode=worker-us-1a, got %+v", m.inspector)
	}
	podSwapPlain := ansi.Strip(m.View().Content)
	if !strings.Contains(podSwapPlain, "← Node: worker-us-1a") {
		t.Fatalf("expected inline back crumb in swapped Pod modal")
	}

	// First Esc steps back to parent Node modal [2 Pods]; second Esc closes modal.
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if !m.inspector.open || m.inspector.kind != hotspotNode || m.inspector.nodeName != "worker-us-1a" {
		t.Fatalf("expected Esc to return to parent Node modal, got %+v", m.inspector)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.inspector.open {
		t.Fatalf("expected second Esc to close modal")
	}

	// Verify harmonica spring gauges settle to idle.
	snap2 := gen.NextSnapshot(time.Now())
	snap2.Summary.HealthScore = 60
	m.Update(SnapshotMsg{Snapshot: snap2})
	for i := 0; i < 120 && m.animating; i++ {
		m.Update(animTickMsg(time.Now()))
	}
	if m.animating {
		t.Fatalf("expected harmonica spring gauges to settle to idle")
	}
}

func TestOverviewModel_MouseInteractions(t *testing.T) {
	hist := NewHistoryStore()
	_, snap := NewDemoGenerator(hist)
	m := NewOverviewModel(bt.ThemeDark, "all", true, hist, snap)
	m.Update(tea.WindowSizeMsg{Width: 126, Height: 34})

	if m.View().MouseMode != tea.MouseModeCellMotion {
		t.Fatalf("expected MouseModeCellMotion enabled by default")
	}

	// Click "2 Nodes" tab in top bar.
	bounds := bt.TabBounds(126, overviewTabs)
	nodesTab := bounds[1]
	m.Update(tea.MouseClickMsg{X: nodesTab.StartX + 2, Y: 1, Button: tea.MouseLeft})
	if m.activePage != pageNodes {
		t.Fatalf("expected clicking Nodes tab to switch to pageNodes, got %d", m.activePage)
	}

	// Wheel down in Nodes table moves selection.
	m.Update(tea.MouseWheelMsg{X: 30, Y: 15, Button: tea.MouseWheelDown})
	if m.nodeIdx != 1 {
		t.Fatalf("expected wheel down to select row 1, got %d", m.nodeIdx)
	}

	// Click row 0 twice (double-click) opens Node Inspector Modal.
	availH := 34 - 4
	summaryH := clampInt(availH/4, 5, 11)
	row0Y := 3 + summaryH + 3
	m.Update(tea.MouseClickMsg{X: 20, Y: row0Y, Button: tea.MouseLeft})
	if m.nodeIdx != 0 || m.inspector.open {
		t.Fatalf("expected single click to select row 0 without opening modal")
	}
	m.Update(tea.MouseClickMsg{X: 20, Y: row0Y, Button: tea.MouseLeft})
	if !m.inspector.open || m.inspector.kind != hotspotNode {
		t.Fatalf("expected double-click on node row to open Node Inspector Modal")
	}

	// Click modal [2 Pods] pill tab.
	mr := m.computeModalRect(126, 34)
	// Locate "2 Pods" inside modal top border.
	labels := []string{"1 Info", "2 Pods", "3 Events", "4 YAML"}
	clickedTab := -1
	for relX := 0; relX < mr.w; relX++ {
		if idx, ok := hitTestModalPills(mr.w, relX, labels); ok && idx == 1 {
			m.Update(tea.MouseClickMsg{X: mr.x + relX, Y: mr.y, Button: tea.MouseLeft})
			clickedTab = int(m.inspector.activeTab)
			break
		}
	}
	if clickedTab != int(modalTabSecond) {
		t.Fatalf("expected clicking [2 Pods] pill to switch modal tab, got %d", clickedTab)
	}

	// Click outside modal on dimmed backdrop dismisses it.
	m.Update(tea.MouseClickMsg{X: 0, Y: 0, Button: tea.MouseLeft})
	if m.inspector.open {
		t.Fatalf("expected clicking dimmed backdrop to dismiss modal")
	}
}
