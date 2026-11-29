package container

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	"github.com/vladimirvivien/ktop/k8s"
	"github.com/vladimirvivien/ktop/metrics"
	"github.com/vladimirvivien/ktop/ui"
	corev1 "k8s.io/api/core/v1"
)

// DetailPanel displays detailed information about a container including its logs
type DetailPanel struct {
	root    *ui.ModalBox
	content *tview.Flex
	laidout bool

	// Dynamic layout tracking
	lastHeightCategory   int
	lastInfoHeaderHeight int

	// Container identity
	namespace     string
	podName       string
	containerName string

	// Container data (from pod)
	containerSpec   *corev1.Container
	containerStatus *corev1.ContainerStatus
	pod             *corev1.Pod

	// Container metrics (usage)
	cpuUsage string
	memUsage string

	// UI components - Info header
	infoHeaderPanel *tview.Flex

	// UI components - Container Detail section
	containerDetailPanel *tview.Flex
	leftDetailTable      *tview.Table
	centerDetailTable    *tview.Table
	rightDetailTable     *tview.Table
	detailCols           *ui.DetailColumns

	// UI components - Log section
	logsView *tview.TextView

	// Log state
	following        bool
	timestamps       bool
	wrapText         bool
	tailLines        int64
	lineCount        int
	totalLinesLoaded int64  // Cumulative lines requested for "load more"
	expandedSection  string // "", "detail", or "logs"

	// Filter state
	filterMode  bool
	filterQuery string
	allLogs     []string // Store full logs for filtering
	filterInput *tview.InputField

	// Streaming control
	streamer *k8s.LogStreamer
	streamMu sync.Mutex

	// Focus management for Tab cycling
	focusedChildIdx int               // 0 = Container Detail, 1 = Logs
	focusableItems  []tview.Primitive // Ordered list of focusable primitives
	focusablePanels []*tview.Flex     // Corresponding parent panels (for border updates)
	setAppFocus     func(p tview.Primitive)

	// Callbacks
	onBack                func()
	onShowSpec            func(namespace, podName, containerName string, containerSpec *corev1.Container)
	onFooterContextChange func(focusedPanel string)
	getLogStream          func(ctx context.Context, namespace, podName string, opts k8s.LogOptions) (io.ReadCloser, error)
	getPod                func(ctx context.Context, namespace, podName string) (*corev1.Pod, error)
	getPodMetrics         func(ctx context.Context, namespace, podName string) (*metrics.PodMetrics, error)
	queueUpdate           func(func())
	getTerminalHeight     func() int
}

// NewDetailPanel creates a new container detail panel
func NewDetailPanel() *DetailPanel {
	content := tview.NewFlex().SetDirection(tview.FlexRow)
	content.SetBorder(false)
	p := &DetailPanel{
		content:          content,
		root:             ui.NewModalBox(content, " Container Logs "),
		following:        true,  // Default to streaming (auto-tail)
		wrapText:         false, // Default to no wrap
		tailLines:        100,   // Default tail lines (fast initial load)
		totalLinesLoaded: 100,   // Track cumulative for "load more"
		streamer:         k8s.NewLogStreamer(),
	}

	p.setupInputCapture()
	return p
}

// SetOnBack sets the callback for when user wants to go back
func (p *DetailPanel) SetOnBack(callback func()) {
	p.onBack = callback
}

// SetOnShowSpec sets the callback for when user wants to view container spec
func (p *DetailPanel) SetOnShowSpec(callback func(namespace, podName, containerName string, containerSpec *corev1.Container)) {
	p.onShowSpec = callback
}

// SetOnFooterContextChange sets the callback for when focused panel changes
func (p *DetailPanel) SetOnFooterContextChange(callback func(focusedPanel string)) {
	p.onFooterContextChange = callback
}

// SetAppFocus sets the function to change application focus
func (p *DetailPanel) SetAppFocus(fn func(p tview.Primitive)) {
	p.setAppFocus = fn
}

// SetLogStreamFunc sets the function to get log streams
func (p *DetailPanel) SetLogStreamFunc(fn func(ctx context.Context, namespace, podName string, opts k8s.LogOptions) (io.ReadCloser, error)) {
	p.getLogStream = fn
}

// SetGetPodFunc sets the function to fetch pod data
func (p *DetailPanel) SetGetPodFunc(fn func(ctx context.Context, namespace, podName string) (*corev1.Pod, error)) {
	p.getPod = fn
}

// SetQueueUpdateFunc sets the function for queuing UI updates
func (p *DetailPanel) SetQueueUpdateFunc(fn func(func())) {
	p.queueUpdate = fn
}

// SetGetPodMetricsFunc sets the function to fetch pod metrics
func (p *DetailPanel) SetGetPodMetricsFunc(fn func(ctx context.Context, namespace, podName string) (*metrics.PodMetrics, error)) {
	p.getPodMetrics = fn
}

// SetGetTerminalHeightFunc sets the function to get actual terminal height
// Deprecated: This is no longer used for layout decisions which now use panel height directly.
// Kept for backward compatibility.
func (p *DetailPanel) SetGetTerminalHeightFunc(fn func() int) {
	p.getTerminalHeight = fn
}

// UpdateFromSnapshot updates container CPU and memory usage from a Snapshot.
func (p *DetailPanel) UpdateFromSnapshot(snap *snapshot.Snapshot) {
	if cpu, mem, ok := snapshot.ContainerUsageFromSnapshot(snap, p.namespace, p.podName, p.containerName); ok {
		p.cpuUsage = cpu
		p.memUsage = mem
	}
}

// GetRootView returns the root view for this panel
func (p *DetailPanel) GetRootView() tview.Primitive {
	return p.root
}

// ShowContainer displays detail and logs for the specified container
func (p *DetailPanel) ShowContainer(namespace, podName, containerName string) {
	p.streamMu.Lock()

	// Cancel any existing stream
	if p.streamer != nil {
		p.streamer.Stop()
	}

	p.namespace = namespace
	p.podName = podName
	p.containerName = containerName
	p.lineCount = 0
	p.totalLinesLoaded = 100 // Reset to default for new container
	p.allLogs = nil          // Clear stored logs
	p.filterMode = false     // Exit filter mode
	p.filterQuery = ""
	wasExpanded := p.expandedSection != ""
	p.expandedSection = ""
	if p.detailCols != nil {
		p.detailCols.SetExpanded(false)
		p.detailCols.Reset()
	}
	p.cpuUsage = ""
	p.memUsage = ""

	p.streamMu.Unlock()

	// Build UI if not laid out
	if !p.laidout {
		p.buildLayout()
		p.laidout = true
	} else if wasExpanded {
		p.rebuildLayoutForExpand()
	}

	// Check if terminal size changed and rebuild layout if needed
	p.checkAndRebuildLayout()

	// Fetch pod data to get container spec and status
	p.fetchContainerData()

	// Update title
	p.updateTitle()

	// Only draw info header if it's visible (hidden at panel height ≤31, which corresponds to terminal ≤35)
	_, _, _, panelHeight := p.root.GetRect()
	if panelHeight > 31 {
		p.drawInfoHeader()
	}

	// Draw container detail section
	p.drawContainerDetail()

	// Update logs title and start streaming
	p.updateLogsTitle()
	p.logsView.Clear()
	p.startLogStream(false)
}

func (p *DetailPanel) buildLayout() {
	// === Info Header Panel (3 rows) ===
	p.infoHeaderPanel = tview.NewFlex().SetDirection(tview.FlexColumn)
	p.infoHeaderPanel.SetBorder(true)
	p.infoHeaderPanel.SetTitle(" Info ")
	p.infoHeaderPanel.SetTitleAlign(tview.AlignLeft)
	ui.SetFlexFocused(p.infoHeaderPanel, false)

	// === Container Detail Section (12 rows) ===
	p.containerDetailPanel = tview.NewFlex().SetDirection(tview.FlexColumn)
	p.containerDetailPanel.SetBorder(true)
	p.containerDetailPanel.SetTitle(" Container Detail ")
	p.containerDetailPanel.SetTitleAlign(tview.AlignLeft)
	ui.SetFlexFocused(p.containerDetailPanel, false)

	// Left column: Container Info table
	p.leftDetailTable = tview.NewTable()
	p.leftDetailTable.SetBorder(false)
	p.leftDetailTable.SetBorders(false)
	p.leftDetailTable.SetSelectable(false, false)
	ui.StyleTable(p.leftDetailTable)

	// Center column: State Details table
	p.centerDetailTable = tview.NewTable()
	p.centerDetailTable.SetBorder(false)
	p.centerDetailTable.SetBorders(false)
	p.centerDetailTable.SetSelectable(false, false)
	ui.StyleTable(p.centerDetailTable)

	// Right column: Probes & Resources table
	p.rightDetailTable = tview.NewTable()
	p.rightDetailTable.SetBorder(false)
	p.rightDetailTable.SetBorders(false)
	p.rightDetailTable.SetSelectable(false, false)
	ui.StyleTable(p.rightDetailTable)

	p.containerDetailPanel.AddItem(p.leftDetailTable, 0, 1, false)
	p.containerDetailPanel.AddItem(p.centerDetailTable, 0, 1, false)
	p.containerDetailPanel.AddItem(p.rightDetailTable, 0, 1, false)

	p.detailCols = ui.NewDetailColumns(
		p.containerDetailPanel,
		"Container Detail",
		[]ui.DetailColumn{
			{Title: "Container Info", Primitive: p.leftDetailTable},
			{Title: "State Details", Primitive: p.centerDetailTable},
			{Title: "Probes & Resources", Primitive: p.rightDetailTable},
		},
		func() { p.showSpec() },
		func() { p.toggleDetailExpand() },
		func() { p.drawContainerDetail() },
	)

	// === Logs View (remaining space) ===
	p.logsView = tview.NewTextView()
	p.logsView.SetDynamicColors(true)
	p.logsView.SetScrollable(true)
	p.logsView.SetWrap(p.wrapText)
	p.logsView.SetBorder(true)
	p.logsView.SetTitle(" Logs ")
	p.logsView.SetTitleAlign(tview.AlignLeft)
	ui.SetBoxFocused(p.logsView.Box, false)

	// Assemble main layout with dynamic heights
	// Use default height (50) during initial layout since root may not be rendered yet
	p.content.Clear()
	terminalHeight := 50 // Default to medium during initial layout
	heights := p.calculatePanelHeights(terminalHeight)
	p.lastHeightCategory = ui.GetHeightCategory(terminalHeight)
	p.lastInfoHeaderHeight = heights.infoHeader

	p.content.AddItem(p.infoHeaderPanel, heights.infoHeader, 0, false)
	p.content.AddItem(p.containerDetailPanel, heights.containerDetail, 0, false)
	p.content.AddItem(p.logsView, 0, 1, true) // Logs: remaining space (flex)

	// Set up focusable items for Tab cycling
	// Index 0: Container Detail panel, Index 1: Logs view
	p.focusableItems = []tview.Primitive{p.containerDetailPanel, p.logsView}
	p.focusablePanels = []*tview.Flex{p.containerDetailPanel, nil} // logsView is TextView, not Flex
	p.focusedChildIdx = 1                                          // Default focus on logs

	p.containerDetailPanel.SetInputCapture(p.handlePanelInput)
	p.logsView.SetInputCapture(p.handlePanelInput)

	// Initialize focus visuals
	p.updateFocusVisuals()
}

func (p *DetailPanel) fetchContainerData() {
	if p.getPod == nil {
		return
	}

	ctx := context.Background()
	pod, err := p.getPod(ctx, p.namespace, p.podName)
	if err != nil {
		return
	}
	p.pod = pod

	// Find container spec
	for i := range pod.Spec.Containers {
		if pod.Spec.Containers[i].Name == p.containerName {
			p.containerSpec = &pod.Spec.Containers[i]
			break
		}
	}
	// Check init containers if not found
	if p.containerSpec == nil {
		for i := range pod.Spec.InitContainers {
			if pod.Spec.InitContainers[i].Name == p.containerName {
				p.containerSpec = &pod.Spec.InitContainers[i]
				break
			}
		}
	}

	// Find container status
	for i := range pod.Status.ContainerStatuses {
		if pod.Status.ContainerStatuses[i].Name == p.containerName {
			p.containerStatus = &pod.Status.ContainerStatuses[i]
			break
		}
	}
	// Check init container statuses if not found
	if p.containerStatus == nil {
		for i := range pod.Status.InitContainerStatuses {
			if pod.Status.InitContainerStatuses[i].Name == p.containerName {
				p.containerStatus = &pod.Status.InitContainerStatuses[i]
				break
			}
		}
	}

	// Fetch container metrics
	p.cpuUsage = ""
	p.memUsage = ""
	if p.getPodMetrics != nil {
		if podMetrics, err := p.getPodMetrics(ctx, p.namespace, p.podName); err == nil && podMetrics != nil {
			// Try actual container name first
			for _, cm := range podMetrics.Containers {
				if cm.Name == p.containerName {
					if cm.CPUUsage != nil {
						p.cpuUsage = fmt.Sprintf("%dm", cm.CPUUsage.MilliValue())
					}
					if cm.MemoryUsage != nil {
						p.memUsage = strings.TrimSpace(ui.FormatMemory(cm.MemoryUsage))
					}
					break
				}
			}
			// Fallback to "main" for single-container static pods (aggregate metrics)
			if p.cpuUsage == "" && p.memUsage == "" && p.pod != nil && len(p.pod.Spec.Containers) == 1 {
				for _, cm := range podMetrics.Containers {
					if cm.Name == "main" {
						if cm.CPUUsage != nil {
							p.cpuUsage = fmt.Sprintf("%dm", cm.CPUUsage.MilliValue())
						}
						if cm.MemoryUsage != nil {
							p.memUsage = strings.TrimSpace(ui.FormatMemory(cm.MemoryUsage))
						}
						break
					}
				}
			}
		}
	}
}

func (p *DetailPanel) updateTitle() {
	// Use breadcrumb navigation format: Pods > pod-name > container-name
	p.root.SetTitle(fmt.Sprintf(" %s Pods > %s > [::b]%s[::] ", ui.Icons.Drum, p.podName, p.containerName))
}

// drawInfoHeader draws the condensed info header row (similar to Pod detail)
func (p *DetailPanel) drawInfoHeader() {
	p.infoHeaderPanel.Clear()

	// Get status
	status := "Unknown"
	if p.containerStatus != nil {
		if p.containerStatus.State.Running != nil {
			status = "Running"
		} else if p.containerStatus.State.Waiting != nil {
			status = p.containerStatus.State.Waiting.Reason
			if status == "" {
				status = "Waiting"
			}
		} else if p.containerStatus.State.Terminated != nil {
			status = p.containerStatus.State.Terminated.Reason
			if status == "" {
				status = "Terminated"
			}
		}
	}

	// Get node name
	nodeName := "n/a"
	if p.pod != nil {
		nodeName = p.pod.Spec.NodeName
	}

	// Get pod IP
	podIP := "n/a"
	if p.pod != nil && p.pod.Status.PodIP != "" {
		podIP = p.pod.Status.PodIP
	}

	// Calculate age from container start time or pod creation
	age := "n/a"
	if p.containerStatus != nil && p.containerStatus.State.Running != nil && !p.containerStatus.State.Running.StartedAt.IsZero() {
		age = ui.FormatDuration(time.Since(p.containerStatus.State.Running.StartedAt.Time))
	} else if p.pod != nil && !p.pod.CreationTimestamp.IsZero() {
		age = ui.FormatDuration(time.Since(p.pod.CreationTimestamp.Time))
	}

	// Get restart count
	restarts := 0
	if p.containerStatus != nil {
		restarts = int(p.containerStatus.RestartCount)
	}

	var mutedOpen, valOpen, closeTag string
	if !ui.IsMonochrome() {
		pal := ui.ActivePalette()
		mutedOpen = "[" + ui.TagFg(pal.StatusMuted) + "]"
		valOpen = "[" + ui.TagFg(pal.DataSecondary) + "]"
		closeTag = "[-]"
	}

	// Build info items
	items := []string{
		fmt.Sprintf("%sStatus:%s %s%s", mutedOpen, valOpen, status, closeTag),
		fmt.Sprintf("%sNode:%s %s%s", mutedOpen, valOpen, nodeName, closeTag),
		fmt.Sprintf("%sNS:%s %s%s", mutedOpen, valOpen, p.namespace, closeTag),
		fmt.Sprintf("%sIP:%s %s%s", mutedOpen, valOpen, podIP, closeTag),
		fmt.Sprintf("%sAge:%s %s%s", mutedOpen, valOpen, age, closeTag),
		fmt.Sprintf("%sRestarts:%s %d%s", mutedOpen, valOpen, restarts, closeTag),
	}

	// Create a text view with all items on one line
	infoText := tview.NewTextView()
	infoText.SetDynamicColors(true)
	infoText.SetText("  " + strings.Join(items, "  │  "))

	p.infoHeaderPanel.AddItem(infoText, 0, 1, false)
}

func (p *DetailPanel) drawContainerDetail() {
	if p.detailCols != nil {
		p.detailCols.PreserveScroll(p.renderContainerDetail)
		return
	}
	p.renderContainerDetail()
}

func (p *DetailPanel) renderContainerDetail() {
	p.leftDetailTable.Clear()
	p.centerDetailTable.Clear()
	p.rightDetailTable.Clear()
	ui.StyleTable(p.leftDetailTable)
	ui.StyleTable(p.centerDetailTable)
	ui.StyleTable(p.rightDetailTable)

	expanded := p.expandedSection == "detail"
	sectionHeader := func(colIdx int, title string) string {
		if p.detailCols != nil {
			return p.detailCols.SectionHeader(colIdx, title)
		}
		if ui.IsMonochrome() {
			return "[::b]" + title + "[::-]"
		}
		return fmt.Sprintf("[%s::b]%s[::-]", ui.TagFg(ui.ActivePalette().Accent), title)
	}

	// === LEFT COLUMN: Container Info ===
	row := 0
	p.leftDetailTable.SetCell(row, 0, ui.NewDataCell(sectionHeader(0, "Container Info")).SetSelectable(false))
	row++

	if p.containerSpec != nil {
		// Image
		image := p.containerSpec.Image
		if !expanded && len(image) > 35 {
			image = image[:32] + "..."
		}
		ui.AddDetailRow(p.leftDetailTable, row, "Image", image)
		row++

		// Image Pull Policy
		ui.AddDetailRow(p.leftDetailTable, row, "ImgPull", string(p.containerSpec.ImagePullPolicy))
		row++

		// Working Directory
		workDir := p.containerSpec.WorkingDir
		if workDir == "" {
			workDir = "(default)"
		}
		ui.AddDetailRow(p.leftDetailTable, row, "WorkDir", workDir)
		row++

		// Command
		cmd := "(default)"
		if len(p.containerSpec.Command) > 0 {
			cmd = strings.Join(p.containerSpec.Command, " ")
			if !expanded && len(cmd) > 30 {
				cmd = cmd[:27] + "..."
			}
		}
		ui.AddDetailRow(p.leftDetailTable, row, "Command", cmd)
		row++

		// Args
		args := "(none)"
		if len(p.containerSpec.Args) > 0 {
			args = strings.Join(p.containerSpec.Args, " ")
			if !expanded && len(args) > 30 {
				args = args[:27] + "..."
			}
		}
		ui.AddDetailRow(p.leftDetailTable, row, "Args", args)
		row++

		// Ports
		if len(p.containerSpec.Ports) > 0 {
			var ports []string
			for _, port := range p.containerSpec.Ports {
				portStr := fmt.Sprintf("%d/%s", port.ContainerPort, port.Protocol)
				if port.Name != "" {
					portStr = fmt.Sprintf("%s(%s)", portStr, port.Name)
				}
				ports = append(ports, portStr)
			}
			portsStr := strings.Join(ports, ", ")
			if !expanded && len(portsStr) > 30 {
				portsStr = portsStr[:27] + "..."
			}
			ui.AddDetailRow(p.leftDetailTable, row, "Ports", portsStr)
		} else {
			ui.AddDetailRow(p.leftDetailTable, row, "Ports", "(none)")
		}
		row++

		ui.AddDetailRow(p.leftDetailTable, row, "EnvVars", fmt.Sprintf("%d", len(p.containerSpec.Env)))
		row++
		ui.AddDetailRow(p.leftDetailTable, row, "VolMounts", fmt.Sprintf("%d", len(p.containerSpec.VolumeMounts)))
		row++

		if expanded {
			for _, env := range p.containerSpec.Env {
				val := env.Value
				if val == "" && env.ValueFrom != nil {
					val = "<valueFrom>"
				}
				ui.AddDetailRow(p.leftDetailTable, row, "Env:"+env.Name, val)
				row++
			}
			for _, vm := range p.containerSpec.VolumeMounts {
				mode := "rw"
				if vm.ReadOnly {
					mode = "ro"
				}
				ui.AddDetailRow(p.leftDetailTable, row, "Mount", fmt.Sprintf("%s <- %s (%s)", vm.MountPath, vm.Name, mode))
				row++
			}
		}
	}

	// === CENTER COLUMN: State Details ===
	row = 0
	p.centerDetailTable.SetCell(row, 0, ui.NewDataCell(sectionHeader(1, "State Details")).SetSelectable(false))
	row++

	pal := ui.ActivePalette()
	mono := ui.IsMonochrome()
	okColor := pal.StatusOK
	warnColor := pal.StatusWarning
	errColor := pal.StatusError
	mutedColor := pal.StatusMuted
	if mono {
		okColor = tcell.ColorDefault
		warnColor = tcell.ColorDefault
		errColor = tcell.ColorDefault
		mutedColor = tcell.ColorDefault
	}

	if p.containerStatus != nil {
		// State
		state := "Unknown"
		stateColor := mutedColor
		if p.containerStatus.State.Running != nil {
			state = "Running"
			stateColor = okColor
		} else if p.containerStatus.State.Waiting != nil {
			state = "Waiting"
			stateColor = warnColor
		} else if p.containerStatus.State.Terminated != nil {
			state = "Terminated"
			if mono {
				state = "! " + state
			}
			stateColor = errColor
		}
		ui.AddDetailRowColor(p.centerDetailTable, row, "State", state, stateColor)
		row++

		startedAt := "n/a"
		if p.containerStatus.State.Running != nil && !p.containerStatus.State.Running.StartedAt.IsZero() {
			startedAt = p.containerStatus.State.Running.StartedAt.Format("2006-01-02 15:04")
		}
		ui.AddDetailRow(p.centerDetailTable, row, "Started", startedAt)
		row++

		var readyStr string
		var readyColor tcell.Color
		if p.containerStatus.Ready {
			readyStr = "Yes"
			readyColor = okColor
		} else {
			if mono {
				readyStr = "! No"
			} else {
				readyStr = "No"
			}
			readyColor = errColor
		}
		ui.AddDetailRowColor(p.centerDetailTable, row, "Ready", readyStr, readyColor)
		row++

		restartColor := okColor
		if p.containerStatus.RestartCount > 5 {
			restartColor = errColor
		} else if p.containerStatus.RestartCount > 0 {
			restartColor = warnColor
		}
		ui.AddDetailRowColor(p.centerDetailTable, row, "Restarts", fmt.Sprintf("%d", p.containerStatus.RestartCount), restartColor)
		row++

		exitCode := "n/a"
		if p.containerStatus.State.Terminated != nil {
			exitCode = fmt.Sprintf("%d", p.containerStatus.State.Terminated.ExitCode)
		} else if p.containerStatus.LastTerminationState.Terminated != nil {
			exitCode = fmt.Sprintf("%d (last)", p.containerStatus.LastTerminationState.Terminated.ExitCode)
		}
		ui.AddDetailRow(p.centerDetailTable, row, "ExitCode", exitCode)
		row++

		reason := "n/a"
		if p.containerStatus.State.Waiting != nil && p.containerStatus.State.Waiting.Reason != "" {
			reason = p.containerStatus.State.Waiting.Reason
		} else if p.containerStatus.State.Terminated != nil && p.containerStatus.State.Terminated.Reason != "" {
			reason = p.containerStatus.State.Terminated.Reason
		}
		if !expanded && len(reason) > 25 {
			reason = reason[:22] + "..."
		}
		ui.AddDetailRow(p.centerDetailTable, row, "Reason", reason)
		row++

		message := "n/a"
		if p.containerStatus.State.Waiting != nil && p.containerStatus.State.Waiting.Message != "" {
			message = p.containerStatus.State.Waiting.Message
		} else if p.containerStatus.State.Terminated != nil && p.containerStatus.State.Terminated.Message != "" {
			message = p.containerStatus.State.Terminated.Message
		}
		if !expanded && len(message) > 25 {
			message = message[:22] + "..."
		}
		ui.AddDetailRow(p.centerDetailTable, row, "Message", message)
		row++

		if expanded {
			if p.containerStatus.ContainerID != "" {
				ui.AddDetailRow(p.centerDetailTable, row, "ContainerID", p.containerStatus.ContainerID)
				row++
			}
			if p.containerStatus.ImageID != "" {
				ui.AddDetailRow(p.centerDetailTable, row, "ImageID", p.containerStatus.ImageID)
				row++
			}
			if term := p.containerStatus.LastTerminationState.Terminated; term != nil {
				if term.Reason != "" {
					ui.AddDetailRow(p.centerDetailTable, row, "LastReason", term.Reason)
					row++
				}
				if !term.FinishedAt.IsZero() {
					ui.AddDetailRow(p.centerDetailTable, row, "LastFinish", term.FinishedAt.Format("2006-01-02 15:04"))
					row++
				}
			}
		}
	}

	// === RIGHT COLUMN: Probes & Resources ===
	row = 0
	p.rightDetailTable.SetCell(row, 0, ui.NewDataCell(sectionHeader(2, "Probes")).SetSelectable(false))
	row++

	if p.containerSpec != nil {
		ui.AddDetailRow(p.rightDetailTable, row, "Liveness", p.formatProbe(p.containerSpec.LivenessProbe, expanded))
		row++
		ui.AddDetailRow(p.rightDetailTable, row, "Readiness", p.formatProbe(p.containerSpec.ReadinessProbe, expanded))
		row++
		ui.AddDetailRow(p.rightDetailTable, row, "Startup", p.formatProbe(p.containerSpec.StartupProbe, expanded))
		row++

		row++
		p.addDetailHeader(p.rightDetailTable, row, "Resources")
		row++

		cpuUse := p.cpuUsage
		cpuUseColor := okColor
		if cpuUse == "" {
			cpuUse = "n/a"
			cpuUseColor = mutedColor
		}
		ui.AddDetailRowColor(p.rightDetailTable, row, "CPU Use", cpuUse, cpuUseColor)
		row++

		memUse := p.memUsage
		memUseColor := okColor
		if memUse == "" {
			memUse = "n/a"
			memUseColor = mutedColor
		}
		ui.AddDetailRowColor(p.rightDetailTable, row, "Mem Use", memUse, memUseColor)
		row++

		cpuReq := "n/a"
		if p.containerSpec.Resources.Requests.Cpu() != nil && !p.containerSpec.Resources.Requests.Cpu().IsZero() {
			cpuReq = fmt.Sprintf("%dm", p.containerSpec.Resources.Requests.Cpu().MilliValue())
		}
		ui.AddDetailRow(p.rightDetailTable, row, "CPU Req", cpuReq)
		row++

		cpuLim := "n/a"
		if p.containerSpec.Resources.Limits.Cpu() != nil && !p.containerSpec.Resources.Limits.Cpu().IsZero() {
			cpuLim = fmt.Sprintf("%dm", p.containerSpec.Resources.Limits.Cpu().MilliValue())
		}
		ui.AddDetailRow(p.rightDetailTable, row, "CPU Lim", cpuLim)
		row++

		memReq := "n/a"
		if p.containerSpec.Resources.Requests.Memory() != nil && !p.containerSpec.Resources.Requests.Memory().IsZero() {
			memReq = ui.FormatBytes(p.containerSpec.Resources.Requests.Memory().Value())
		}
		ui.AddDetailRow(p.rightDetailTable, row, "Mem Req", memReq)
		row++

		memLim := "n/a"
		if p.containerSpec.Resources.Limits.Memory() != nil && !p.containerSpec.Resources.Limits.Memory().IsZero() {
			memLim = ui.FormatBytes(p.containerSpec.Resources.Limits.Memory().Value())
		}
		ui.AddDetailRow(p.rightDetailTable, row, "Mem Lim", memLim)
		row++

		if expanded && p.containerSpec.SecurityContext != nil {
			sc := p.containerSpec.SecurityContext
			row++
			p.addDetailHeader(p.rightDetailTable, row, "Security")
			row++
			if sc.RunAsUser != nil {
				ui.AddDetailRow(p.rightDetailTable, row, "RunAsUser", fmt.Sprintf("%d", *sc.RunAsUser))
				row++
			}
			if sc.Privileged != nil {
				ui.AddDetailRow(p.rightDetailTable, row, "Privileged", fmt.Sprintf("%t", *sc.Privileged))
				row++
			}
			if sc.ReadOnlyRootFilesystem != nil {
				ui.AddDetailRow(p.rightDetailTable, row, "ReadOnlyFS", fmt.Sprintf("%t", *sc.ReadOnlyRootFilesystem))
				row++
			}
		}
	}
}

func (p *DetailPanel) formatProbe(probe *corev1.Probe, expanded bool) string {
	if probe == nil {
		return "None"
	}

	var base string
	switch {
	case probe.HTTPGet != nil:
		base = fmt.Sprintf("HTTP:%s%s", probe.HTTPGet.Port.String(), probe.HTTPGet.Path)
	case probe.TCPSocket != nil:
		base = fmt.Sprintf("TCP:%s", probe.TCPSocket.Port.String())
	case probe.Exec != nil:
		cmd := strings.Join(probe.Exec.Command, " ")
		if !expanded && len(cmd) > 20 {
			cmd = cmd[:17] + "..."
		}
		base = fmt.Sprintf("Exec:%s", cmd)
	case probe.GRPC != nil:
		base = fmt.Sprintf("GRPC:%d", probe.GRPC.Port)
	default:
		base = "Configured"
	}

	if expanded {
		return fmt.Sprintf("%s (delay=%ds period=%ds timeout=%ds)", base, probe.InitialDelaySeconds, probe.PeriodSeconds, probe.TimeoutSeconds)
	}
	return base
}

func (p *DetailPanel) addDetailHeader(table *tview.Table, row int, title string) {
	sectionColor := ui.ActivePalette().Accent
	if ui.IsMonochrome() {
		sectionColor = tcell.ColorDefault
	}
	table.SetCell(row, 0, ui.NewDataCell(fmt.Sprintf("[::b]%s[::-]", title)).SetTextColor(sectionColor).SetSelectable(false))
}

func formatLogsTitle(count int, following, expanded bool) string {
	mono := ui.IsMonochrome()
	pal := ui.ActivePalette()

	expandIndicator := ""
	if expanded {
		if mono {
			expandIndicator = " [::b]expanded[::-]"
		} else {
			expandIndicator = fmt.Sprintf(" [%s]expanded[-]", ui.TagFg(pal.StatusInfo))
		}
	}

	if following {
		if mono {
			return fmt.Sprintf(" Logs (%d lines streaming)%s ", count, expandIndicator)
		}
		return fmt.Sprintf(" Logs (%d lines [%s]streaming[-])%s ", count, ui.TagFg(pal.StatusOK), expandIndicator)
	}
	return fmt.Sprintf(" Logs (%d lines)%s ", count, expandIndicator)
}

// updateLogsTitle updates the logs panel title with line count and streaming status
// Use this only when called from the main goroutine (e.g., toggleFollow)
func (p *DetailPanel) updateLogsTitle() {
	p.logsView.SetTitle(formatLogsTitle(p.lineCount, p.following, p.expandedSection == "logs"))
}

// updateLogsTitleWithCount updates the logs panel title with the given line count
// Use this when called from closures in queueUpdate to avoid race conditions
func (p *DetailPanel) updateLogsTitleWithCount(count int) {
	p.streamMu.Lock()
	following := p.following
	expanded := p.expandedSection == "logs"
	p.streamMu.Unlock()

	p.logsView.SetTitle(formatLogsTitle(count, following, expanded))
}

func (p *DetailPanel) setupInputCapture() {
	p.root.SetInputCapture(p.handlePanelInput)
}

func (p *DetailPanel) handlePanelInput(event *tcell.EventKey) *tcell.EventKey {
	if event.Key() == tcell.KeyEscape {
		if p.filterMode {
			p.exitFilterMode()
			return nil
		}
		if p.expandedSection != "" {
			p.CollapseExpanded()
			return nil
		}
		if p.onBack != nil {
			p.onBack()
			return nil
		}
		return nil
	}

	if p.filterMode {
		return event
	}

	if event.Key() == tcell.KeyTab || event.Key() == tcell.KeyBacktab {
		if p.expandedSection != "" {
			p.CollapseExpanded()
		}
		p.cycleFocus(event.Key() == tcell.KeyBacktab)
		return nil
	}

	if p.focusedChildIdx == 0 {
		if p.detailCols != nil {
			if rem := p.detailCols.HandleInput(event); rem == nil {
				return nil
			}
		}
		if event.Key() == tcell.KeyRune && (event.Rune() == 's' || event.Rune() == 'S') {
			p.showSpec()
			return nil
		}
		return event
	}

	if event.Key() == tcell.KeyRune {
		switch event.Rune() {
		case 's', 'S':
			p.toggleFollow()
			return nil
		case 't', 'T':
			p.toggleTimestamps()
			return nil
		case 'w', 'W':
			p.toggleWrap()
			return nil
		case 'g':
			p.logsView.ScrollToBeginning()
			return nil
		case 'G':
			p.logsView.ScrollToEnd()
			return nil
		case 'm', 'M':
			p.loadMoreLogs()
			return nil
		case '/':
			p.enterFilterMode()
			return nil
		case 'x', 'X':
			p.toggleLogsExpand()
			return nil
		}
	}
	return event
}

func (p *DetailPanel) toggleFollow() {
	p.streamMu.Lock()
	p.following = !p.following
	following := p.following
	p.streamMu.Unlock()

	// Just toggle auto-scroll behavior - stream keeps running
	// No need to stop/restart the stream
	p.updateLogsTitle()

	// If re-enabling follow, scroll to end
	if following {
		p.logsView.ScrollToEnd()
	}
}

func (p *DetailPanel) showPreviousLogs() {
	p.stopStream()
	p.logsView.Clear()
	p.lineCount = 0
	p.startLogStream(true)
}

func (p *DetailPanel) toggleTimestamps() {
	p.streamMu.Lock()
	p.timestamps = !p.timestamps
	p.streamMu.Unlock()

	p.stopStream()
	p.logsView.Clear()
	p.lineCount = 0
	p.startLogStream(false)
}

func (p *DetailPanel) toggleWrap() {
	p.wrapText = !p.wrapText
	p.logsView.SetWrap(p.wrapText)
	// No need to queue redraw - SetWrap triggers redraw automatically
}

func (p *DetailPanel) toggleDetailExpand() {
	if p.expandedSection == "detail" {
		p.expandedSection = ""
	} else {
		p.expandedSection = "detail"
	}
	p.rebuildLayoutForExpand()
	p.updateLogsTitle()
	p.notifyFooterContextChange()
}

// toggleLogsExpand toggles between expanded (full height) and normal logs view
func (p *DetailPanel) toggleLogsExpand() {
	if p.expandedSection == "logs" {
		p.expandedSection = ""
	} else {
		p.expandedSection = "logs"
	}
	p.rebuildLayoutForExpand()
	p.updateLogsTitle()
	p.notifyFooterContextChange()
}

// rebuildLayoutForExpand rebuilds layout based on expandedSection state
func (p *DetailPanel) rebuildLayoutForExpand() {
	if p.detailCols != nil {
		p.detailCols.SetExpanded(p.expandedSection == "detail")
	}
	p.content.Clear()

	switch p.expandedSection {
	case "detail":
		p.content.AddItem(p.containerDetailPanel, 0, 1, true)
		p.focusedChildIdx = 0
	case "logs":
		p.content.AddItem(p.logsView, 0, 1, true)
		p.focusedChildIdx = 1
	default:
		_, _, _, height := p.root.GetRect()
		if height <= 0 {
			height = 50 // Default during initial layout
		}
		heights := p.calculatePanelHeights(height)
		if heights.infoHeader > 0 {
			p.content.AddItem(p.infoHeaderPanel, heights.infoHeader, 0, false)
		}
		p.content.AddItem(p.containerDetailPanel, heights.containerDetail, 0, p.focusedChildIdx == 0)
		p.content.AddItem(p.logsView, 0, 1, p.focusedChildIdx != 0)
	}

	p.drawContainerDetail()
	p.updateFocusVisuals()
}

// loadMoreLogs fetches 100 additional older lines
func (p *DetailPanel) loadMoreLogs() {
	if p.getLogStream == nil {
		return
	}

	// Stop current stream and clear logs
	p.stopStream()

	// Store current state
	currentRow, currentCol := p.logsView.GetScrollOffset()
	prevLineCount := p.lineCount

	// Increase tail lines by 100
	p.streamMu.Lock()
	p.totalLinesLoaded += 100
	p.tailLines = p.totalLinesLoaded
	wasFollowing := p.following // Remember if we were streaming
	p.following = false         // Temporarily disable following during historical fetch
	p.streamMu.Unlock()

	// Clear and show loading state
	p.logsView.Clear()
	p.lineCount = 0
	p.allLogs = nil
	p.logsView.SetTitle(" Logs (loading...) ")

	// Fetch in background goroutine
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		opts := k8s.LogOptions{
			Container:  p.containerName,
			Follow:     false, // Historical fetch without streaming
			Timestamps: p.timestamps,
			TailLines:  p.tailLines,
		}

		stream, err := p.getLogStream(ctx, p.namespace, p.podName, opts)
		if err != nil {
			p.appendLog(ui.ErrorMarkup(fmt.Sprintf("Error loading more logs: %v", err)))
			return
		}
		defer stream.Close()

		scanner := bufio.NewScanner(stream)
		buf := make([]byte, 0, 64*1024)
		scanner.Buffer(buf, 1024*1024)

		for scanner.Scan() {
			line := scanner.Text()
			formatted := p.formatLogLine(line)

			p.streamMu.Lock()
			p.lineCount++
			p.allLogs = append(p.allLogs, formatted)
			p.streamMu.Unlock()

			fmt.Fprintln(p.logsView, formatted)
		}

		// Calculate scroll position adjustment
		newLinesAdded := p.lineCount - prevLineCount
		if newLinesAdded < 0 {
			newLinesAdded = 0
		}
		newRow := currentRow + newLinesAdded

		// Final UI update
		p.streamMu.Lock()
		finalCount := p.lineCount
		p.streamMu.Unlock()

		if p.queueUpdate != nil {
			p.queueUpdate(func() {
				p.logsView.ScrollTo(newRow, currentCol)
				p.updateLogsTitleWithCount(finalCount)

				// Restart streaming if it was active before loading more
				if wasFollowing {
					p.streamMu.Lock()
					p.following = true
					p.streamMu.Unlock()
					p.startLogStream(false)
				}
			})
		}
	}()
}

// enterFilterMode enters filter mode and shows the filter input
func (p *DetailPanel) enterFilterMode() {
	// Already in filter mode - don't add another input
	if p.filterMode {
		return
	}

	// Create filter input if not exists
	if p.filterInput == nil {
		p.filterInput = tview.NewInputField()
		if ui.IsMonochrome() {
			p.filterInput.SetLabel("/ ")
			p.filterInput.SetFieldBackgroundColor(tcell.ColorDefault)
			p.filterInput.SetFieldTextColor(tcell.ColorDefault)
			p.filterInput.SetLabelColor(tcell.ColorDefault)
		} else {
			pal := ui.ActivePalette()
			p.filterInput.SetLabel(fmt.Sprintf("[%s]/[-] ", ui.TagFg(pal.DataPrimary)))
			p.filterInput.SetFieldBackgroundColor(pal.HeaderBg)
			p.filterInput.SetFieldTextColor(pal.HeaderFg)
			p.filterInput.SetLabelColor(pal.DataPrimary)
		}

		// Handle Enter and Escape keys via DoneFunc
		p.filterInput.SetDoneFunc(func(key tcell.Key) {
			switch key {
			case tcell.KeyEnter:
				query := p.filterInput.GetText()
				p.applyFilter(query)
			case tcell.KeyEscape:
				p.exitFilterMode()
			}
		})
	}

	p.filterInput.SetText("")
	p.filterMode = true

	// Add filter input to the layout
	p.content.AddItem(p.filterInput, 1, 0, true)

	// Focus the input
	if p.setAppFocus != nil {
		p.setAppFocus(p.filterInput)
	}
}

// applyFilter applies the filter and shows only matching lines
func (p *DetailPanel) applyFilter(query string) {
	p.streamMu.Lock()
	p.filterQuery = query
	logs := make([]string, len(p.allLogs))
	copy(logs, p.allLogs)
	p.streamMu.Unlock()

	// Remove filter input from layout but keep filter mode active
	p.content.RemoveItem(p.filterInput)

	// Return focus to logs
	if p.setAppFocus != nil {
		p.setAppFocus(p.logsView)
	}

	// Clear and rerender filtered logs
	p.logsView.Clear()

	matchCount := 0
	if query == "" {
		// Empty query - show all logs
		for _, line := range logs {
			fmt.Fprintln(p.logsView, p.formatLogLine(line))
			matchCount++
		}
	} else {
		queryLower := strings.ToLower(query)
		for _, line := range logs {
			if strings.Contains(strings.ToLower(line), queryLower) {
				fmt.Fprintln(p.logsView, p.formatLogLine(line))
				matchCount++
			}
		}
	}

	// Update title with filter info
	if query != "" {
		p.logsView.SetTitle(fmt.Sprintf(" Logs (%d/%d matching \"%s\") ", matchCount, len(logs), query))
	} else {
		p.updateLogsTitle()
	}

	p.logsView.ScrollToEnd()
}

// exitFilterMode exits filter mode and shows all logs
func (p *DetailPanel) exitFilterMode() {
	// Remove filter input from layout if present
	if p.filterInput != nil {
		p.content.RemoveItem(p.filterInput)
	}

	wasFiltering := p.filterMode && p.filterQuery != ""

	p.streamMu.Lock()
	p.filterMode = false
	p.filterQuery = ""
	logs := make([]string, len(p.allLogs))
	copy(logs, p.allLogs)
	p.streamMu.Unlock()

	// Return focus to logs
	if p.setAppFocus != nil {
		p.setAppFocus(p.logsView)
	}

	// Only re-render if we were actually filtering
	if wasFiltering {
		p.logsView.Clear()
		for _, line := range logs {
			fmt.Fprintln(p.logsView, p.formatLogLine(line))
		}
		p.updateLogsTitle()
		p.logsView.ScrollToEnd()
	}
}

func (p *DetailPanel) startLogStream(previous bool) {
	if p.getLogStream == nil {
		p.appendLog(ui.ErrorMarkup("Error: log stream function not configured"))
		return
	}

	p.streamMu.Lock()
	if p.streamer == nil {
		p.streamer = k8s.NewLogStreamer()
	}
	streamer := p.streamer
	opts := k8s.LogOptions{
		Container:  p.containerName,
		Follow:     p.following && !previous,
		Previous:   previous,
		Timestamps: p.timestamps,
		TailLines:  p.tailLines,
	}
	namespace := p.namespace
	podName := p.podName
	p.streamMu.Unlock()

	streamer.Start(context.Background(), p.getLogStream, namespace, podName, opts, k8s.LogStreamCallbacks{
		OnLine: func(line string) {
			p.appendLog(p.formatLogLine(line))
		},
		OnError: func(err error) {
			if ui.IsMonochrome() {
				p.appendLog(fmt.Sprintf("[::b]Stream ended: %v[::-]", err))
			} else {
				p.appendLog(fmt.Sprintf("[%s]Stream ended: %v[-]", ui.TagFg(ui.ActivePalette().StatusWarning), err))
			}
		},
		OnDone: func() {
			if p.queueUpdate != nil {
				p.streamMu.Lock()
				finalCount := p.lineCount
				p.streamMu.Unlock()
				p.queueUpdate(func() {
					p.logsView.ScrollToEnd()
					p.updateLogsTitleWithCount(finalCount)
				})
			}
		},
	})
}

func (p *DetailPanel) stopStream() {
	p.streamMu.Lock()
	streamer := p.streamer
	p.streamMu.Unlock()
	if streamer != nil {
		streamer.Stop()
	}
}

func (p *DetailPanel) formatLogLine(line string) string {
	mono := ui.IsMonochrome()
	pal := ui.ActivePalette()

	// Color timestamps if present (RFC3339 format: 2024-01-15T10:30:00Z)
	if p.timestamps && len(line) > 30 && line[4] == '-' && line[7] == '-' {
		if idx := strings.Index(line, " "); idx > 0 && idx < 35 {
			timestamp := line[:idx]
			rest := line[idx+1:]
			if mono {
				return fmt.Sprintf("%s %s", timestamp, rest)
			}
			return fmt.Sprintf("[%s]%s[%s] %s[-]", ui.TagFg(pal.StatusMuted), timestamp, ui.TagFg(pal.DataSecondary), rest)
		}
	}

	// Color error/warning lines
	lineLower := strings.ToLower(line)
	if strings.Contains(lineLower, "error") || strings.Contains(lineLower, "fatal") {
		if mono {
			return "[::u]" + line + "[::-]"
		}
		return fmt.Sprintf("[%s]%s[-]", ui.TagFg(pal.StatusError), line)
	}
	if strings.Contains(lineLower, "warn") {
		if mono {
			return "[::b]" + line + "[::-]"
		}
		return fmt.Sprintf("[%s]%s[-]", ui.TagFg(pal.StatusWarning), line)
	}

	return line
}

func (p *DetailPanel) appendLog(line string) {
	p.streamMu.Lock()
	p.lineCount++
	count := p.lineCount
	following := p.following
	filterMode := p.filterMode
	filterQuery := p.filterQuery
	// Store the original line (without formatting) for filtering
	p.allLogs = append(p.allLogs, line)
	p.streamMu.Unlock()

	// In filter mode, only show matching lines
	if filterMode && filterQuery != "" {
		if !strings.Contains(strings.ToLower(line), strings.ToLower(filterQuery)) {
			return // Skip non-matching lines
		}
	}

	// Write directly to logsView (tview.TextView is goroutine-safe for writes)
	fmt.Fprintln(p.logsView, line)

	// Update title on every line for responsive count display
	if p.queueUpdate != nil {
		// Capture values for closure to avoid race conditions
		capturedCount := count
		capturedFollowing := following
		p.queueUpdate(func() {
			if capturedFollowing {
				p.logsView.ScrollToEnd()
			}
			p.updateLogsTitleWithCount(capturedCount)
		})
	}
}

func (p *DetailPanel) queueRedraw() {
	if p.queueUpdate != nil {
		p.queueUpdate(func() {
			// Just trigger a redraw
		})
	}
}

// cycleFocus cycles focus between Container Detail and Logs panels
func (p *DetailPanel) cycleFocus(reverse bool) {
	if len(p.focusableItems) == 0 {
		return
	}

	p.focusedChildIdx = ui.CycleFocus(p.focusedChildIdx, len(p.focusableItems), reverse)
	p.RestoreFocus()
}

// GetFocusedPanelName returns the name of the currently focused panel
func (p *DetailPanel) GetFocusedPanelName() string {
	switch p.focusedChildIdx {
	case 0:
		return "detail"
	case 1:
		return "logs"
	default:
		return ""
	}
}

// notifyFooterContextChange notifies listeners that the focused panel changed
func (p *DetailPanel) notifyFooterContextChange() {
	if p.onFooterContextChange != nil {
		p.onFooterContextChange(p.GetFocusedPanelName())
	}
}

// updateFocusVisuals updates border colors to indicate focused panel
func (p *DetailPanel) updateFocusVisuals() {
	if p.detailCols != nil {
		p.detailCols.SetFocused(p.focusedChildIdx == 0)
	} else if p.containerDetailPanel != nil {
		ui.SetFlexFocused(p.containerDetailPanel, p.focusedChildIdx == 0)
	}
	if p.containerSpec != nil || p.containerStatus != nil {
		p.drawContainerDetail()
	}

	if p.logsView != nil {
		ui.SetBoxFocused(p.logsView.Box, p.focusedChildIdx == 1)
	}
}

// showSpec triggers the spec view if container detail is focused
func (p *DetailPanel) showSpec() {
	if p.focusedChildIdx != 0 {
		return // Only works when Container Detail panel is focused
	}

	if p.onShowSpec != nil && p.containerSpec != nil {
		p.onShowSpec(p.namespace, p.podName, p.containerName, p.containerSpec)
	}
}

// Cleanup stops any active streams
func (p *DetailPanel) Cleanup() {
	p.stopStream()
}

// SetFollowing sets the follow mode
func (p *DetailPanel) SetFollowing(follow bool) {
	p.streamMu.Lock()
	p.following = follow
	p.streamMu.Unlock()
}

// SetTailLines sets the number of tail lines to fetch
func (p *DetailPanel) SetTailLines(lines int64) {
	p.tailLines = lines
}

// InitFocus focuses the primary Logs pane when the container view opens.
func (p *DetailPanel) InitFocus() {
	if p.expandedSection != "" {
		p.CollapseExpanded()
	}
	p.focusedChildIdx = 1 // Default focus on logs
	p.RestoreFocus()
}

// RestoreFocus re-applies focus to whichever child panel was last active.
func (p *DetailPanel) RestoreFocus() {
	p.updateFocusVisuals()
	if p.setAppFocus != nil && p.focusedChildIdx >= 0 && p.focusedChildIdx < len(p.focusableItems) {
		p.setAppFocus(p.focusableItems[p.focusedChildIdx])
	}
	p.notifyFooterContextChange()
}

// Focus returns focus handling hint
func (p *DetailPanel) Focus() {
	p.InitFocus()
}

// RefreshData refreshes the container data without restarting log stream
func (p *DetailPanel) RefreshData() {
	// Check if terminal size category changed and rebuild layout if needed
	p.checkAndRebuildLayout()

	p.fetchContainerData()
	p.updateTitle()

	// Only draw info header if it's visible (hidden at panel height ≤31, which corresponds to terminal ≤35)
	_, _, _, panelHeight := p.root.GetRect()
	if panelHeight > 31 {
		p.drawInfoHeader()
	}

	p.drawContainerDetail()
	p.updateLogsTitle()
}

// UpdateMetrics updates the CPU and memory usage values and redraws.
// This is called from the main goroutine with pre-fetched values.
func (p *DetailPanel) UpdateMetrics(cpuUsage, memUsage string) {
	// Check if terminal size changed and rebuild layout if needed
	p.checkAndRebuildLayout()

	p.cpuUsage = cpuUsage
	p.memUsage = memUsage

	// Draw info header if visible (panel height > 31)
	_, _, _, panelHeight := p.root.GetRect()
	if panelHeight > 31 {
		p.drawInfoHeader()
	}

	p.drawContainerDetail()
}

// SetFocused implements ui.FocusablePanel
func (p *DetailPanel) SetFocused(focused bool) {
	if focused {
		p.updateFocusVisuals()
	}
}

// IsFilterEditing returns whether the log filter input is currently active.
func (p *DetailPanel) IsFilterEditing() bool {
	return p.filterMode
}

// IsExpanded reports whether a child subpanel is currently expanded to full modal height.
func (p *DetailPanel) IsExpanded() bool {
	return p.expandedSection != ""
}

// CollapseExpanded restores the normal container detail layout if a child subpanel is expanded.
func (p *DetailPanel) CollapseExpanded() {
	if p.expandedSection == "" {
		return
	}
	p.expandedSection = ""
	p.rebuildLayoutForExpand()
	p.updateLogsTitle()
	p.notifyFooterContextChange()
}

// HasEscapableState implements ui.EscapablePanel
func (p *DetailPanel) HasEscapableState() bool {
	return p.filterMode || p.expandedSection != ""
}

// HandleEscape implements ui.EscapablePanel
func (p *DetailPanel) HandleEscape() bool {
	// If in filter mode, exit filter mode first
	if p.filterMode {
		p.exitFilterMode()
		return true // Handled - don't navigate back
	}
	if p.expandedSection != "" {
		p.CollapseExpanded()
		return true
	}
	// Not in filter mode - let app handle navigation
	return false
}

// containerDetailHeights holds panel heights for container detail view
type containerDetailHeights struct {
	infoHeader      int
	containerDetail int
}

// calculatePanelHeights returns panel heights based on panel height
// At panel height ≤31: compact layout (no info header)
// Note: Panel height is ~4-5 less than terminal height due to ktop header/footer overhead
func (p *DetailPanel) calculatePanelHeights(panelHeight int) containerDetailHeights {
	// Compact layout when panel height ≤31 (corresponds to terminal ≤35-36)
	if panelHeight <= 31 {
		return containerDetailHeights{infoHeader: 0, containerDetail: 8}
	}

	// Normal layout for larger panels
	switch ui.GetHeightCategory(panelHeight) {
	case ui.HeightCategorySmall:
		return containerDetailHeights{infoHeader: 3, containerDetail: 8}
	case ui.HeightCategoryMedium:
		return containerDetailHeights{infoHeader: 3, containerDetail: 10}
	default:
		return containerDetailHeights{infoHeader: 3, containerDetail: 12}
	}
}

// checkAndRebuildLayout checks if terminal size category changed and rebuilds layout if needed
func (p *DetailPanel) checkAndRebuildLayout() {
	// Skip dynamic rebuild while any pane is expanded manually.
	if p.expandedSection != "" {
		return
	}

	// Get actual dimensions - don't rebuild until we have real values
	_, _, _, height := p.root.GetRect()
	if height <= 0 {
		// Panel not rendered yet, skip rebuild - initial layout will be used
		return
	}

	panelHeight := height // Use actual height from GetRect
	currentCategory := ui.GetHeightCategory(panelHeight)
	heights := p.calculatePanelHeights(panelHeight)

	// Only rebuild if height category or info header height changed
	if currentCategory == p.lastHeightCategory && heights.infoHeader == p.lastInfoHeaderHeight {
		return
	}

	// Clear and rebuild the flex layout
	p.content.Clear()
	if heights.infoHeader > 0 {
		p.content.AddItem(p.infoHeaderPanel, heights.infoHeader, 0, false)
	}
	p.content.AddItem(p.containerDetailPanel, heights.containerDetail, 0, p.focusedChildIdx == 0)
	p.content.AddItem(p.logsView, 0, 1, p.focusedChildIdx != 0)

	p.lastHeightCategory = currentCategory
	p.lastInfoHeaderHeight = heights.infoHeader
}
