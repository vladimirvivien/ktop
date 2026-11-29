package pod

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	"github.com/vladimirvivien/ktop/metrics"
	"github.com/vladimirvivien/ktop/ui"
	"github.com/vladimirvivien/ktop/views/model"
	corev1 "k8s.io/api/core/v1"
)

// NodeNavigationCallback is called when user wants to navigate to the pod's node
type NodeNavigationCallback func(nodeName string)

// ContainerSelectedCallback is called when user selects a container to view logs
type ContainerSelectedCallback func(namespace, podName, containerName string)

// DetailPanel displays detailed information about a pod
type DetailPanel struct {
	root    *ui.ModalBox
	content *tview.Flex
	data    *model.PodDetailData
	laidout bool

	// Track current pod to detect when pod changes (for resetting sparklines)
	currentPodKey string

	// Two-phase layout: laidout=components created, layoutBuilt=sizes applied
	layoutBuilt     bool
	expandedSection string // "", "detail", or "containers"

	// Dynamic layout tracking
	lastHeightCategory   int
	lastSparklineHeight  int
	lastInfoHeaderHeight int

	// Focus management for tab cycling
	focusedChildIdx int               // Index of currently focused child (0=detail, 1=containers)
	focusableItems  []tview.Primitive // Ordered list of focusable primitives
	focusablePanels []*tview.Flex     // Corresponding parent panels (for border updates)
	setAppFocus     func(p tview.Primitive)

	// Sub-panels
	infoHeaderPanel *tview.Flex
	sparklinePanel  *tview.Flex
	podDetailPanel  *tview.Flex
	containersPanel *tview.Flex

	// Tables and detail columns controller
	leftDetailTable   *tview.Table
	middleDetailTable *tview.Table
	metadataTextView  *tview.TextView
	detailCols        *ui.DetailColumns
	containersTable   *tview.Table

	containersTableCtrl *ui.TableController
	filteredContainers  []model.ContainerInfo

	// Sparkline row component for metrics visualization
	sparklineRow *ui.SparklineRow

	// Adaptive scaling for Disk sparkline
	peakDiskRate float64

	// Callbacks
	onNodeNavigate        NodeNavigationCallback
	onContainerSelected   ContainerSelectedCallback
	onShowYAML            func(pod *corev1.Pod)
	onBack                func()
	onFooterContextChange func(focusedPanel string)
}

// NewDetailPanel creates a new pod detail panel
func NewDetailPanel() *DetailPanel {
	p := &DetailPanel{}
	p.Layout(nil)
	return p
}

// SetOnNodeNavigate sets the callback for navigating to the pod's node
func (p *DetailPanel) SetOnNodeNavigate(callback NodeNavigationCallback) {
	p.onNodeNavigate = callback
}

// SetOnContainerSelected sets the callback for when a container is selected (for logs)
func (p *DetailPanel) SetOnContainerSelected(callback ContainerSelectedCallback) {
	p.onContainerSelected = callback
}

// SetOnShowYAML sets the callback for inspecting the full Pod YAML.
func (p *DetailPanel) SetOnShowYAML(callback func(pod *corev1.Pod)) {
	p.onShowYAML = callback
}

// SetOnBack sets the callback for when user navigates back
func (p *DetailPanel) SetOnBack(callback func()) {
	p.onBack = callback
}

// SetOnFooterContextChange sets the callback for when focused panel changes
func (p *DetailPanel) SetOnFooterContextChange(callback func(focusedPanel string)) {
	p.onFooterContextChange = callback
}

// GetTitle returns the panel title
func (p *DetailPanel) GetTitle() string {
	if p.data != nil && p.data.PodModel != nil {
		return fmt.Sprintf("Pod: %s/%s", p.data.PodModel.Namespace, p.data.PodModel.Name)
	}
	return "Pod Detail"
}

// Layout initializes the panel UI
func (p *DetailPanel) Layout(_ any) {
	if !p.laidout {
		// Initialize sparkline row (starts in non-prometheus mode, self-sizing)
		p.sparklineRow = ui.NewSparklineRow(false)

		// Create info header panel
		p.infoHeaderPanel = tview.NewFlex().SetDirection(tview.FlexColumn)
		p.infoHeaderPanel.SetBorder(true)
		p.infoHeaderPanel.SetTitle(" Info ")
		p.infoHeaderPanel.SetTitleAlign(tview.AlignLeft)
		ui.SetFlexFocused(p.infoHeaderPanel, false)

		// Create sparkline panel and add sparkline row to it
		p.sparklinePanel = tview.NewFlex().SetDirection(tview.FlexColumn)
		p.sparklinePanel.AddItem(p.sparklineRow, 0, 1, false)

		// Create pod detail panel (4 columns)
		p.podDetailPanel = tview.NewFlex().SetDirection(tview.FlexColumn)
		p.podDetailPanel.SetBorder(true)
		p.podDetailPanel.SetTitle(" Pod Detail ")
		p.podDetailPanel.SetTitleAlign(tview.AlignLeft)
		ui.SetFlexFocused(p.podDetailPanel, false)

		// Left column: Pod info table
		p.leftDetailTable = tview.NewTable()
		p.leftDetailTable.SetBorder(false)
		p.leftDetailTable.SetBorders(false)
		p.leftDetailTable.SetSelectable(false, false)
		ui.StyleTable(p.leftDetailTable)

		// Middle column: Conditions, Resources & Events table
		p.middleDetailTable = tview.NewTable()
		p.middleDetailTable.SetBorder(false)
		p.middleDetailTable.SetBorders(false)
		p.middleDetailTable.SetSelectable(false, false)
		ui.StyleTable(p.middleDetailTable)

		// Right column: Labels & Annotations (scrollable, sorted)
		p.metadataTextView = tview.NewTextView()
		p.metadataTextView.SetDynamicColors(true)
		p.metadataTextView.SetScrollable(true)
		p.metadataTextView.SetBorder(false)

		p.podDetailPanel.AddItem(p.leftDetailTable, 0, 1, false)
		p.podDetailPanel.AddItem(p.middleDetailTable, 0, 1, false)
		p.podDetailPanel.AddItem(p.metadataTextView, 0, 1, false)

		p.detailCols = ui.NewDetailColumns(
			p.podDetailPanel,
			"Pod Detail",
			[]ui.DetailColumn{
				{Title: "Pod Info", Primitive: p.leftDetailTable},
				{Title: "Conditions & Resources", Primitive: p.middleDetailTable},
				{Title: "Labels & Annotations", Primitive: p.metadataTextView},
			},
			func() {
				if p.data != nil && p.data.Pod != nil && p.onShowYAML != nil {
					p.onShowYAML(p.data.Pod)
				}
			},
			func() { p.toggleDetailExpand() },
			func() { p.drawPodDetailSection() },
		)
		p.podDetailPanel.SetInputCapture(p.handleDetailInput)

		// Create containers panel with scrollable table
		p.containersPanel = tview.NewFlex().SetDirection(tview.FlexRow)
		p.containersPanel.SetBorder(true)
		p.containersPanel.SetTitle(" Containers ")
		p.containersPanel.SetTitleAlign(tview.AlignLeft)
		ui.SetFlexFocused(p.containersPanel, false)

		p.containersTable = tview.NewTable()
		p.containersTable.SetFixed(1, 0)              // Fixed header row
		p.containersTable.SetSelectable(false, false) // Start unselectable, enable on focus
		p.containersTable.SetBorder(false)
		p.containersTable.SetBorders(false)
		ui.StyleTable(p.containersTable)
		p.containersTable.SetFocusFunc(func() {
			if p.containersTableCtrl != nil {
				p.containersTableCtrl.OnFocus()
			}
		})
		p.containersTable.SetBlurFunc(func() {
			if p.containersTableCtrl != nil {
				p.containersTableCtrl.OnBlur()
			}
		})

		containerColToKey := map[string]rune{
			"CONTAINER": 'o',
			"IMAGE":     'i',
			"STATE":     's',
			"READY":     'r',
			"RESTARTS":  't',
			"CPU":       'c',
			"MEM":       'm',
			"THROTTLE":  'h',
		}

		p.containersTableCtrl = ui.NewTableController(p.containersTable, ui.TableControllerConfig{
			DefaultSortColumn: "CONTAINER",
			DefaultSortAsc:    true,
			ColumnToKey:       containerColToKey,
			OnRedraw:          p.drawContainersTable,
			OnExpand:          p.toggleContainersExpand,
			OnSelect: func(row int) bool {
				if row > 0 && row-1 < len(p.filteredContainers) {
					p.handleContainerSelect()
					return true
				}
				return false
			},
			OnYank: func(row int) bool {
				if row > 0 && row-1 < len(p.filteredContainers) {
					c := p.filteredContainers[row-1]
					_ = ui.CopyToClipboard(c.Name)
					return true
				}
				return false
			},
		})

		// Handle keyboard input on containers table
		p.containersTable.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
			if p.containersTableCtrl != nil {
				if handled := p.containersTableCtrl.HandleInput(event); handled == nil {
					return nil
				}
			}
			switch event.Key() {
			case tcell.KeyTab:
				p.cycleFocus()
				return nil
			case tcell.KeyBacktab:
				p.cycleFocusReverse()
				return nil
			case tcell.KeyEscape:
				if p.HandleEscape() {
					return nil
				}
			case tcell.KeyEnter:
				p.handleContainerSelect()
				return nil
			case tcell.KeyRune:
				switch event.Rune() {
				case 'l', 'L':
					p.handleContainerSelect()
					return nil
				case 'v', 'V':
					if p.data != nil && p.data.Pod != nil && p.onShowYAML != nil {
						p.onShowYAML(p.data.Pod)
						return nil
					}
				case 'n', 'N':
					if p.data != nil && p.data.PodModel != nil && p.onNodeNavigate != nil {
						p.onNodeNavigate(p.data.PodModel.Node)
						return nil
					}
				}
			}
			return event
		})

		p.containersPanel.AddItem(p.containersTable, 0, 1, true)

		p.content = tview.NewFlex().SetDirection(tview.FlexRow)
		p.content.SetBorder(false)

		// Don't add items here - defer to buildLayout() to avoid jitter
		// layoutBuilt tracks whether sizes have been applied
		p.layoutBuilt = false

		p.root = ui.NewModalBox(p.content, fmt.Sprintf(" %s Pod Detail ", ui.Icons.Package))

		// Set up focusable items for tab cycling (0=Pod Detail, 1=Containers)
		p.focusableItems = []tview.Primitive{p.podDetailPanel, p.containersTable}
		p.focusablePanels = []*tview.Flex{p.podDetailPanel, p.containersPanel}
		p.focusedChildIdx = 1 // Start with containers focused

		// Set up input capture on root for Tab when page first opens
		p.root.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
			switch event.Key() {
			case tcell.KeyTab:
				p.cycleFocus()
				return nil
			case tcell.KeyBacktab:
				p.cycleFocusReverse()
				return nil
			case tcell.KeyEscape:
				if p.HandleEscape() {
					return nil
				}
			case tcell.KeyRune:
				switch event.Rune() {
				case 'v', 'V':
					if p.data != nil && p.data.Pod != nil && p.onShowYAML != nil {
						p.onShowYAML(p.data.Pod)
						return nil
					}
				case 'n', 'N':
					if p.data != nil && p.data.PodModel != nil && p.onNodeNavigate != nil {
						p.onNodeNavigate(p.data.PodModel.Node)
						return nil
					}
				}
			}
			return event
		})

		p.laidout = true
	}
}

// handleContainerSelect handles Enter/l on the containers table
func (p *DetailPanel) handleContainerSelect() {
	row, _ := p.containersTable.GetSelection()
	if row > 0 && p.data != nil && row-1 < len(p.filteredContainers) {
		container := p.filteredContainers[row-1]
		if p.onContainerSelected != nil {
			p.onContainerSelected(
				p.data.PodModel.Namespace,
				p.data.PodModel.Name,
				container.Name,
			)
		}
	}
}

// DrawHeader draws the header row
func (p *DetailPanel) DrawHeader(data any) {
	// Header is part of the layout
}

// DrawBody draws the main content
func (p *DetailPanel) DrawBody(data any) {
	var detailData *model.PodDetailData
	switch v := data.(type) {
	case *snapshot.PodDetailProjection:
		detailData = v.ToPodDetailData()
	case *model.PodDetailData:
		detailData = v
	default:
		return
	}
	if detailData == nil {
		return
	}

	// Validate data consistency: if both PodModel and Pod exist, they must refer to the same pod
	// This prevents displaying mismatched data (e.g., one pod's title with another's labels)
	if detailData.PodModel != nil && detailData.Pod != nil {
		if detailData.PodModel.Namespace != detailData.Pod.Namespace ||
			detailData.PodModel.Name != detailData.Pod.Name {
			// Data mismatch - skip this draw to avoid showing inconsistent data
			return
		}
	}

	p.data = detailData

	// Build layout on first draw when dimensions are available
	if !p.layoutBuilt {
		p.buildLayout()
	}

	// Check if terminal size category changed and rebuild layout if needed
	p.checkAndRebuildLayout()

	// Detect if we're viewing a different pod - if so, reset sparklines
	newPodKey := ""
	if p.data.PodModel != nil {
		newPodKey = p.data.PodModel.Namespace + "/" + p.data.PodModel.Name
	}
	if newPodKey != p.currentPodKey {
		if p.expandedSection != "" {
			p.CollapseExpanded()
		}
		if p.detailCols != nil {
			p.detailCols.Reset()
		}
		if p.containersTableCtrl != nil {
			p.containersTableCtrl.ResetSelection()
		}
		p.resetSparklines()
		p.peakDiskRate = 0 // Reset adaptive scaling peak
		p.currentPodKey = newPodKey

		// Populate sparklines from history if available
		if p.data.MetricsHistory != nil {
			if samples, ok := p.data.MetricsHistory["pod"]; ok && len(samples) > 0 {
				for _, sample := range samples {
					p.sparklineRow.UpdateCPU(sample.CPURatio, "")
					p.sparklineRow.UpdateMEM(sample.MemRatio, "")
				}
			}
		}
	}

	// Update main title
	if p.data.PodModel != nil {
		p.root.SetTitle(fmt.Sprintf(" %s Pod: [::b]%s/%s[::] ", ui.Icons.Package, p.data.PodModel.Namespace, p.data.PodModel.Name))
	}

	// Only draw info header if it's visible (hidden at panel height ≤31)
	if p.effectiveHeight() > 31 {
		p.drawInfoHeader()
	}
	p.drawSparklines() // Always draw sparklines (height varies based on terminal size)
	p.drawPodDetailSection()
	p.drawContainersTable()
}

// resetSparklines clears all sparkline state for a fresh start
func (p *DetailPanel) resetSparklines() {
	p.sparklineRow.Reset()
}

// drawInfoHeader draws the condensed info header row
func (p *DetailPanel) drawInfoHeader() {
	p.infoHeaderPanel.Clear()

	if p.data == nil || p.data.PodModel == nil {
		return
	}
	pod := p.data.PodModel

	// Calculate total restarts from all containers
	totalRestarts := 0
	containers := p.data.GetContainers()
	for _, c := range containers {
		totalRestarts += int(c.RestartCount)
	}

	pal := ui.ActivePalette()
	mono := ui.IsMonochrome()
	var mutedOpen, valOpen, hintOpen, closeTag string
	hintText := "[n]"
	if mono {
		hintText = "[::b][n][::-]"
	} else {
		mutedOpen = "[" + ui.TagFg(pal.StatusMuted) + "]"
		valOpen = "[" + ui.TagFg(pal.DataSecondary) + "]"
		hintOpen = "[" + ui.TagFg(pal.DataPrimary) + "]"
		closeTag = "[-]"
		hintText = hintOpen + "[n]" + closeTag
	}

	cfsText := ui.FormatThrottleCell(pod.CPUThrottledPct)
	if p.data.MetricsSourceType == metrics.SourceTypeMetricsServer || p.data.MetricsSourceType == "none" {
		if mono {
			cfsText = "n/a"
		} else {
			cfsText = fmt.Sprintf("[%s]n/a[-]", ui.TagFg(pal.StatusMuted))
		}
	}

	// Build info items
	items := []string{
		fmt.Sprintf("%sStatus:%s %s%s", mutedOpen, valOpen, pod.Status, closeTag),
		fmt.Sprintf("%sNode:%s %s%s %s", mutedOpen, valOpen, pod.Node, closeTag, hintText),
		fmt.Sprintf("%sNS:%s %s%s", mutedOpen, valOpen, pod.Namespace, closeTag),
		fmt.Sprintf("%sIP:%s %s%s", mutedOpen, valOpen, pod.IP, closeTag),
		fmt.Sprintf("%sAge:%s %s%s", mutedOpen, valOpen, pod.TimeSince, closeTag),
		fmt.Sprintf("%sRestarts:%s %d%s", mutedOpen, valOpen, totalRestarts, closeTag),
		ui.FormatPSIInfo(pod.PSI, pod.NodePSIKernelSupported),
		fmt.Sprintf("%sCFS:%s %s", mutedOpen, closeTag, cfsText),
	}

	// Create a text view with all items on one line
	infoText := tview.NewTextView()
	infoText.SetDynamicColors(true)
	infoText.SetText("  " + strings.Join(items, "  │  "))

	p.infoHeaderPanel.AddItem(infoText, 0, 1, false)
}

// drawSparklines draws the sparkline row
func (p *DetailPanel) drawSparklines() {
	if p.data == nil || p.data.PodModel == nil {
		return
	}
	pod := p.data.PodModel

	// Update prometheus mode based on metrics source type
	prometheusMode := (p.data.MetricsSourceType == metrics.SourceTypePrometheus)
	p.sparklineRow.SetPrometheusMode(prometheusMode)

	// Calculate CPU and MEM ratios
	var cpuRatio, memRatio float64

	if pod.PodUsageCpuQty != nil && pod.NodeAllocatableCpuQty != nil && pod.NodeAllocatableCpuQty.MilliValue() > 0 {
		cpuRatio = float64(pod.PodUsageCpuQty.MilliValue()) / float64(pod.NodeAllocatableCpuQty.MilliValue())
	} else if pod.PodRequestedCpuQty != nil && pod.NodeAllocatableCpuQty != nil && pod.NodeAllocatableCpuQty.MilliValue() > 0 {
		cpuRatio = float64(pod.PodRequestedCpuQty.MilliValue()) / float64(pod.NodeAllocatableCpuQty.MilliValue())
	}

	if pod.PodUsageMemQty != nil && pod.NodeAllocatableMemQty != nil && pod.NodeAllocatableMemQty.Value() > 0 {
		memRatio = float64(pod.PodUsageMemQty.Value()) / float64(pod.NodeAllocatableMemQty.Value())
	} else if pod.PodRequestedMemQty != nil && pod.NodeAllocatableMemQty != nil && pod.NodeAllocatableMemQty.Value() > 0 {
		memRatio = float64(pod.PodRequestedMemQty.Value()) / float64(pod.NodeAllocatableMemQty.Value())
	}

	// Label each resource "used" only when an active metrics source supplied
	// actual usage; otherwise label request fallback honestly as "requests".
	hasMetricsSource := prometheusMode || p.data.MetricsSourceType == metrics.SourceTypeMetricsServer
	cpuMetricsLabel := "requests"
	if hasMetricsSource && pod.PodUsageCpuQty != nil {
		cpuMetricsLabel = "used"
	}
	memMetricsLabel := "requests"
	if hasMetricsSource && pod.PodUsageMemQty != nil {
		memMetricsLabel = "used"
	}

	cpuPercent := cpuRatio * 100
	cpuPercentColor := ui.GetResourcePercentageColor(cpuPercent)
	cpuTrend := p.sparklineRow.CPUTrend(cpuPercent)
	cpuUsed := "n/a"
	cpuTotal := "n/a"
	if pod.PodUsageCpuQty != nil {
		cpuUsed = fmt.Sprintf("%dm", pod.PodUsageCpuQty.MilliValue())
	} else if pod.PodRequestedCpuQty != nil {
		cpuUsed = fmt.Sprintf("%dm", pod.PodRequestedCpuQty.MilliValue())
	}
	if pod.NodeAllocatableCpuQty != nil {
		cpuTotal = fmt.Sprintf("%dm", pod.NodeAllocatableCpuQty.MilliValue())
	}

	memPercent := memRatio * 100
	memPercentColor := ui.GetResourcePercentageColor(memPercent)
	memTrend := p.sparklineRow.MEMTrend(memPercent)
	memUsed := "n/a"
	memTotal := "n/a"
	if pod.PodUsageMemQty != nil {
		memUsed = ui.FormatMemory(pod.PodUsageMemQty)
	} else if pod.PodRequestedMemQty != nil {
		memUsed = ui.FormatMemory(pod.PodRequestedMemQty)
	}
	if pod.NodeAllocatableMemQty != nil {
		memTotal = ui.FormatMemory(pod.NodeAllocatableMemQty)
	}

	mono := ui.IsMonochrome()
	var cpuColorOpen, memColorOpen, pctClose string
	if !mono {
		cpuColorOpen = "[" + cpuPercentColor + "]"
		memColorOpen = "[" + memPercentColor + "]"
		pctClose = "[-]"
	}
	cpuTitle := fmt.Sprintf(" CPU %s/%s (%s%.1f%% %s%s) %s ", cpuUsed, cpuTotal, cpuColorOpen, cpuPercent, cpuMetricsLabel, pctClose, cpuTrend)
	memTitle := fmt.Sprintf(" MEM %s/%s (%s%.1f%% %s%s) %s ", memUsed, memTotal, memColorOpen, memPercent, memMetricsLabel, pctClose, memTrend)

	// Update sparkline row with new values and titles
	p.sparklineRow.UpdateCPU(cpuRatio, cpuTitle)
	p.sparklineRow.UpdateMEM(memRatio, memTitle)

	// Update network/disk sparklines in prometheus mode
	if prometheusMode {
		// Network sparkline - pod-level network metrics unavailable on containerd
		netTitle := " Net (unavailable) "
		if !mono {
			netTitle = fmt.Sprintf(" Net [%s](unavailable)[-] ", ui.TagFg(ui.ActivePalette().StatusMuted))
		}
		p.sparklineRow.UpdateNET(0, netTitle)

		// Disk sparkline with adaptive scaling
		diskTitle := fmt.Sprintf(" Disk R:%s W:%s ",
			ui.FormatBytesRate(p.data.DiskReadRate),
			ui.FormatBytesRate(p.data.DiskWriteRate))
		combinedDiskRate := p.data.DiskReadRate + p.data.DiskWriteRate

		// Adaptive scaling: track peak, use minimum 512 KB/s baseline
		effectiveDiskMax := ui.AdaptiveRateMax(combinedDiskRate, &p.peakDiskRate, 512*1024)
		diskNormalized := combinedDiskRate / effectiveDiskMax
		if diskNormalized > 1 {
			diskNormalized = 1
		}
		p.sparklineRow.UpdateDisk(diskNormalized, diskTitle)
	}
}

// drawPodDetailSection draws the 3-column pod detail section.
func (p *DetailPanel) drawPodDetailSection() {
	if p.detailCols != nil {
		p.detailCols.PreserveScroll(p.renderPodDetailSection)
		return
	}
	p.renderPodDetailSection()
}

func (p *DetailPanel) renderPodDetailSection() {
	p.leftDetailTable.Clear()
	p.middleDetailTable.Clear()
	ui.StyleTable(p.leftDetailTable)
	ui.StyleTable(p.middleDetailTable)
	p.metadataTextView.Clear()

	if p.data == nil || p.data.PodModel == nil {
		return
	}
	pod := p.data.PodModel
	expanded := p.expandedSection == "detail"
	p.metadataTextView.SetWrap(expanded)

	pal := ui.ActivePalette()
	mono := ui.IsMonochrome()
	mutedColor := pal.StatusMuted
	okColor := pal.StatusOK
	warnColor := pal.StatusWarning
	errColor := pal.StatusError
	valColor := pal.DataSecondary
	var mutedOpen, warnOpen, errOpen, closeTag string
	sectionOpen := "[::b]"
	nodeHint := "[n]"
	if mono {
		mutedColor = tcell.ColorDefault
		okColor = tcell.ColorDefault
		warnColor = tcell.ColorDefault
		errColor = tcell.ColorDefault
		valColor = tcell.ColorDefault
		nodeHint = "[::b][n][::-]"
		p.metadataTextView.SetBackgroundColor(tcell.ColorDefault)
		p.metadataTextView.SetTextColor(tcell.ColorDefault)
	} else {
		mutedOpen = "[" + ui.TagFg(pal.StatusMuted) + "]"
		warnOpen = "[" + ui.TagFg(pal.StatusWarning) + "]"
		errOpen = "[" + ui.TagFg(pal.StatusError) + "]"
		sectionOpen = "[" + ui.TagFg(pal.Accent) + "::b]"
		closeTag = "[-]"
		nodeHint = fmt.Sprintf("[%s][n][-]", ui.TagFg(pal.DataPrimary))
		p.metadataTextView.SetBackgroundColor(pal.CanvasBg)
		p.metadataTextView.SetTextColor(pal.DataSecondary)
	}

	sectionHeader := func(colIdx int, title string) string {
		if p.detailCols != nil {
			return p.detailCols.SectionHeader(colIdx, title)
		}
		return sectionOpen + title + "[::-]"
	}

	// === LEFT COLUMN: Pod Info ===
	row := 0
	p.leftDetailTable.SetCell(row, 0, ui.NewDataCell(sectionHeader(0, "Pod Info")).SetSelectable(false))
	row++

	if p.data.Pod != nil {
		spec := p.data.Pod.Spec
		status := p.data.Pod.Status

		ui.AddDetailRow(p.leftDetailTable, row, "ServiceAcct", spec.ServiceAccountName)
		row++

		if spec.Priority != nil {
			ui.AddDetailRow(p.leftDetailTable, row, "Priority", fmt.Sprintf("%d", *spec.Priority))
		} else {
			ui.AddDetailRow(p.leftDetailTable, row, "Priority", "default")
		}
		row++

		ui.AddDetailRow(p.leftDetailTable, row, "QoS", string(status.QOSClass))
		row++
		ui.AddDetailRow(p.leftDetailTable, row, "DNSPolicy", string(spec.DNSPolicy))
		row++
		ui.AddDetailRow(p.leftDetailTable, row, "RestartPol", string(spec.RestartPolicy))
		row++

		termGrace := "30s"
		if spec.TerminationGracePeriodSeconds != nil {
			termGrace = fmt.Sprintf("%ds", *spec.TerminationGracePeriodSeconds)
		}
		ui.AddDetailRow(p.leftDetailTable, row, "TermGrace", termGrace)
		row++

		imgPull := "n/a"
		if len(spec.Containers) > 0 {
			imgPull = string(spec.Containers[0].ImagePullPolicy)
		}
		ui.AddDetailRow(p.leftDetailTable, row, "ImgPull", imgPull)
		row++

		scheduler := spec.SchedulerName
		if scheduler == "" {
			scheduler = "default"
		}
		ui.AddDetailRow(p.leftDetailTable, row, "Scheduler", scheduler)
		row++

		ui.AddDetailRow(p.leftDetailTable, row, "Node", fmt.Sprintf("%s %s", pod.Node, nodeHint))
		row++
		ui.AddDetailRow(p.leftDetailTable, row, "HostIP", status.HostIP)
		row++
		ui.AddDetailRow(p.leftDetailTable, row, "PodIP", pod.IP)
		row++
		ui.AddDetailRow(p.leftDetailTable, row, "Volumes", fmt.Sprintf("%d", len(spec.Volumes)))
		row++
		ui.AddDetailRow(p.leftDetailTable, row, "Tolerations", fmt.Sprintf("%d", len(spec.Tolerations)))
		row++

		nodeSel := "None"
		if len(spec.NodeSelector) > 0 {
			nodeSel = fmt.Sprintf("%d keys", len(spec.NodeSelector))
		}
		ui.AddDetailRow(p.leftDetailTable, row, "NodeSel", nodeSel)
		row++

		owner := "None"
		if len(p.data.Pod.OwnerReferences) > 0 {
			ref := p.data.Pod.OwnerReferences[0]
			kind := ref.Kind
			if !expanded {
				switch kind {
				case "ReplicaSet":
					kind = "RS"
				case "DaemonSet":
					kind = "DS"
				case "StatefulSet":
					kind = "STS"
				case "Deployment":
					kind = "Deploy"
				}
			}
			owner = fmt.Sprintf("%s/%s", kind, ref.Name)
			if !expanded && len(owner) > 25 {
				owner = owner[:22] + "..."
			}
		}
		ui.AddDetailRow(p.leftDetailTable, row, "Owner", owner)
		row++

		boolToYN := func(b bool) string {
			if b {
				return "Y"
			}
			return "N"
		}
		hostNS := fmt.Sprintf("%s/%s/%s", boolToYN(spec.HostNetwork), boolToYN(spec.HostPID), boolToYN(spec.HostIPC))
		ui.AddDetailRow(p.leftDetailTable, row, "HostNS", hostNS)
		row++

		runAsUser := "-"
		runAsGroup := "-"
		if spec.SecurityContext != nil {
			if spec.SecurityContext.RunAsUser != nil {
				runAsUser = fmt.Sprintf("%d", *spec.SecurityContext.RunAsUser)
			}
			if spec.SecurityContext.RunAsGroup != nil {
				runAsGroup = fmt.Sprintf("%d", *spec.SecurityContext.RunAsGroup)
			}
		}
		privileged := "N"
		for _, c := range spec.Containers {
			if c.SecurityContext != nil && c.SecurityContext.Privileged != nil && *c.SecurityContext.Privileged {
				privileged = "Y"
				break
			}
		}
		security := fmt.Sprintf("%s:%s Priv:%s", runAsUser, runAsGroup, privileged)
		ui.AddDetailRow(p.leftDetailTable, row, "Security", security)
		row++

		if expanded {
			if len(spec.NodeSelector) > 0 {
				for _, k := range slices.Sorted(maps.Keys(spec.NodeSelector)) {
					ui.AddDetailRow(p.leftDetailTable, row, "NodeSel", fmt.Sprintf("%s=%s", k, spec.NodeSelector[k]))
					row++
				}
			}
			for _, vol := range spec.Volumes {
				ui.AddDetailRow(p.leftDetailTable, row, "Volume", describePodVolume(vol))
				row++
			}
			for _, tol := range spec.Tolerations {
				ui.AddDetailRow(p.leftDetailTable, row, "Toleration", describePodToleration(tol))
				row++
			}
		}
	} else {
		ui.AddDetailRow(p.leftDetailTable, row, "Node", fmt.Sprintf("%s %s", pod.Node, nodeHint))
		row++
		ui.AddDetailRow(p.leftDetailTable, row, "PodIP", pod.IP)
	}

	// === CENTER COLUMN: Conditions + Resources + Events ===
	row = 0
	p.middleDetailTable.SetCell(row, 0, ui.NewDataCell(sectionHeader(1, "Conditions")).SetSelectable(false))
	row++

	conditions := p.data.GetConditions()
	for _, cond := range conditions {
		statusColor := okColor
		statusAttrs := tcell.AttrNone
		statusText := cond.Status
		if !cond.Healthy {
			statusColor = errColor
			if mono {
				statusText = "! " + statusText
				statusAttrs = tcell.AttrUnderline | tcell.AttrBold
			}
		}
		p.middleDetailTable.SetCell(row, 0, ui.NewDataCell(fmt.Sprintf("%-18s", cond.Type)).SetTextColor(mutedColor).SetSelectable(false))
		p.middleDetailTable.SetCell(row, 1, ui.NewDataCell(statusText).SetTextColor(statusColor).SetAttributes(statusAttrs).SetSelectable(false))
		row++
		if expanded && cond.Message != "" {
			ui.AddDetailRowColor(p.middleDetailTable, row, "  Msg", cond.Message, mutedColor)
			row++
		}
	}

	// Resources summary inside scrollable center column
	row++
	effRes := p.data.GetEffectiveResources()
	resHeading := "Resources"
	if effRes.PodLevel {
		resHeading = "Resources (pod-level)"
	}
	p.middleDetailTable.SetCell(row, 0, ui.NewDataCell(sectionOpen+resHeading+"[::-]").SetSelectable(false))
	row++

	if p.data.Pod != nil {
		reqCPU, reqMem := "n/a", "n/a"
		if effRes.ReqCPUMillis > 0 {
			reqCPU = fmt.Sprintf("%dm", effRes.ReqCPUMillis)
		}
		if effRes.ReqMemBytes > 0 {
			reqMem = ui.FormatBytes(effRes.ReqMemBytes)
		}
		ui.AddDetailRow(p.middleDetailTable, row, "Requests", fmt.Sprintf("%s / %s", reqCPU, reqMem))
		row++

		limCPU, limMem := "n/a", "n/a"
		if effRes.LimCPUMillis > 0 {
			limCPU = fmt.Sprintf("%dm", effRes.LimCPUMillis)
		}
		if effRes.LimMemBytes > 0 {
			limMem = ui.FormatBytes(effRes.LimMemBytes)
		}
		limVal := fmt.Sprintf("%s / %s", limCPU, limMem)
		if effRes.ResizeStatus != "" {
			limVal += "  Resize:" + effRes.ResizeStatus
		}
		ui.AddDetailRow(p.middleDetailTable, row, "Limits", limVal)
		row++

		var failingProbes []string
		for _, pr := range p.data.Probes {
			if pr.Failing {
				failingProbes = append(failingProbes, fmt.Sprintf("%s/%s (%.0f fail)", pr.Container, pr.ProbeType, pr.FailureCount))
			}
		}
		if len(failingProbes) > 0 {
			ui.AddDetailRowColor(p.middleDetailTable, row, "Probes", strings.Join(failingProbes, ", "), warnColor)
			row++
		}
		if p.data.DisruptionReason != "" {
			ui.AddDetailRowColor(p.middleDetailTable, row, "Disrupt", p.data.DisruptionReason, warnColor)
			row++
		}
		if len(p.data.ResourceClaims) > 0 {
			ui.AddDetailRow(p.middleDetailTable, row, "Claims", strings.Join(p.data.ResourceClaims, ", "))
			row++
		}
		if len(p.data.VolumeUsages) > 0 {
			pvcParts := make([]string, 0, len(p.data.VolumeUsages))
			for _, vu := range p.data.VolumeUsages {
				var part string
				if vu.HasUsage {
					text := fmt.Sprintf("%s %.0f%% (%s/%s)", vu.PVCName, vu.FillPct, ui.FormatBytes(vu.UsedBytes), ui.FormatBytes(vu.CapacityBytes))
					switch {
					case vu.FillPct >= 95:
						part = errOpen + text + closeTag
					case vu.FillPct >= 85:
						part = warnOpen + text + closeTag
					default:
						part = text
					}
				} else {
					part = fmt.Sprintf("%s (n/a)", vu.PVCName)
				}
				pvcParts = append(pvcParts, part)
			}
			ui.AddDetailRow(p.middleDetailTable, row, "PVCs", strings.Join(pvcParts, ", "))
			row++
		}
		totalDrops := p.data.NetworkRxDroppedRate + p.data.NetworkTxDroppedRate
		totalErrs := p.data.NetworkRxErrorRate + p.data.NetworkTxErrorRate
		if totalDrops > 0 || totalErrs > 0 {
			netColor := warnColor
			if totalErrs > 0 {
				netColor = errColor
			}
			ui.AddDetailRowColor(p.middleDetailTable, row, "NetErr", fmt.Sprintf("drops %.1f/s, errs %.1f/s", totalDrops, totalErrs), netColor)
			row++
		}
	} else {
		ui.AddDetailRowColor(p.middleDetailTable, row, "Resources", "n/a", mutedColor)
		row++
	}

	// Events Summary
	row++
	p.middleDetailTable.SetCell(row, 0, ui.NewDataCell(sectionOpen+"Events[::-]").SetSelectable(false))
	row++

	if p.data != nil && len(p.data.Events) > 0 {
		normalCount, warningCount := 0, 0
		var recentWarning *corev1.Event
		for i := range p.data.Events {
			e := &p.data.Events[i]
			if e.Type == "Warning" {
				warningCount++
				if recentWarning == nil {
					recentWarning = e
				}
			} else {
				normalCount++
			}
		}

		ui.AddDetailRowColor(p.middleDetailTable, row, "Total", fmt.Sprintf("%d", len(p.data.Events)), valColor)
		row++
		ui.AddDetailRowColor(p.middleDetailTable, row, "Normal", fmt.Sprintf("%d", normalCount), valColor)
		row++

		warningColor := okColor
		if warningCount > 0 {
			warningColor = warnColor
		}
		ui.AddDetailRowColor(p.middleDetailTable, row, "Warning", fmt.Sprintf("%d", warningCount), warningColor)
		row++

		if recentWarning != nil {
			reason := recentWarning.Reason
			if !expanded && len(reason) > 18 {
				reason = reason[:15] + "..."
			}
			ui.AddDetailRow(p.middleDetailTable, row, "Recent", fmt.Sprintf("%s (%s)", reason, ui.FormatEventAge(*recentWarning)))
			row++
		}
		if expanded {
			for i := range p.data.Events {
				ev := &p.data.Events[i]
				evColor := mutedColor
				if ev.Type == "Warning" {
					evColor = warnColor
				}
				label := fmt.Sprintf("%s %s", ui.FormatEventAge(*ev), ev.Reason)
				ui.AddDetailRowColor(p.middleDetailTable, row, label, strings.Join(strings.Fields(ev.Message), " "), evColor)
				row++
			}
		}
	} else {
		ui.AddDetailRow(p.middleDetailTable, row, "Total", "0")
	}

	// === RIGHT COLUMN: Labels & Annotations ===
	var metaBuilder strings.Builder
	metaBuilder.WriteString(sectionHeader(2, "Labels") + "\n")

	labels := p.data.GetLabels()
	if len(labels) == 0 {
		metaBuilder.WriteString(mutedOpen + "None" + closeTag + "\n")
	} else {
		for _, k := range slices.Sorted(maps.Keys(labels)) {
			key := k
			val := labels[k]
			if !expanded {
				key = ui.TruncateKey(key)
				if len(val) > 25 {
					val = val[:22] + "..."
				}
			}
			metaBuilder.WriteString(fmt.Sprintf("%s%s:%s %s\n", mutedOpen, key, closeTag, val))
		}
	}

	metaBuilder.WriteString("\n" + sectionOpen + "Annotations[::-]\n")
	annotations := p.data.GetAnnotations()
	if len(annotations) == 0 {
		metaBuilder.WriteString(mutedOpen + "None" + closeTag)
	} else {
		for _, k := range slices.Sorted(maps.Keys(annotations)) {
			key := k
			val := annotations[k]
			if !expanded {
				key = ui.TruncateKey(key)
				if len(val) > 25 {
					val = val[:22] + "..."
				}
			}
			metaBuilder.WriteString(fmt.Sprintf("%s%s:%s %s\n", mutedOpen, key, closeTag, val))
		}
	}
	p.metadataTextView.SetText(metaBuilder.String())
}

func describePodVolume(v corev1.Volume) string {
	switch {
	case v.PersistentVolumeClaim != nil:
		return fmt.Sprintf("%s (pvc:%s)", v.Name, v.PersistentVolumeClaim.ClaimName)
	case v.ConfigMap != nil:
		return fmt.Sprintf("%s (cm:%s)", v.Name, v.ConfigMap.Name)
	case v.Secret != nil:
		return fmt.Sprintf("%s (secret:%s)", v.Name, v.Secret.SecretName)
	case v.EmptyDir != nil:
		return v.Name + " (emptyDir)"
	case v.HostPath != nil:
		return fmt.Sprintf("%s (host:%s)", v.Name, v.HostPath.Path)
	default:
		return v.Name
	}
}

func describePodToleration(t corev1.Toleration) string {
	key := t.Key
	if key == "" {
		key = "*"
	}
	if t.Value != "" {
		key += "=" + t.Value
	}
	if t.Effect != "" {
		key += ":" + string(t.Effect)
	}
	return key
}

// drawContainersTable draws the scrollable containers table
func (p *DetailPanel) drawContainersTable() {
	var keys []string
	if p.containersTableCtrl != nil {
		p.containersTableCtrl.BeginRedraw()
		defer func() {
			p.containersTableCtrl.EndRedraw(keys)
		}()
	}

	p.containersTable.Clear()
	ui.StyleTable(p.containersTable)

	pal := ui.ActivePalette()
	mono := ui.IsMonochrome()
	cellColor := pal.DataSecondary
	mutedColor := pal.StatusMuted
	okColor := pal.StatusOK
	warnColor := pal.StatusWarning
	errColor := pal.StatusError
	if mono {
		cellColor = tcell.ColorDefault
		mutedColor = tcell.ColorDefault
		okColor = tcell.ColorDefault
		warnColor = tcell.ColorDefault
		errColor = tcell.ColorDefault
	}

	allContainers := p.data.GetContainers()
	p.filteredContainers = make([]model.ContainerInfo, 0, len(allContainers))

	if p.containersTableCtrl != nil {
		filter := p.containersTableCtrl.Filter()
		filter.TotalRows = len(allContainers)

		if filter.IsFiltering() && filter.Text != "" {
			filterLower := strings.ToLower(filter.Text)
			for _, c := range allContainers {
				combined := strings.ToLower(fmt.Sprintf("%s %s %s", c.Name, c.Image, c.State))
				if strings.Contains(combined, filterLower) {
					p.filteredContainers = append(p.filteredContainers, c)
				}
			}
			filter.MatchRows = len(p.filteredContainers)
		} else {
			p.filteredContainers = append(p.filteredContainers, allContainers...)
			filter.MatchRows = len(p.filteredContainers)
		}

		sortCol, sortAsc := p.containersTableCtrl.GetSortParams()
		model.SortContainerInfosBy(p.filteredContainers, sortCol, sortAsc)
		p.containersPanel.SetTitle(p.formatContainersTitle(len(p.filteredContainers)))
	} else {
		p.filteredContainers = append(p.filteredContainers, allContainers...)
		p.containersPanel.SetTitle(p.formatContainersTitle(len(p.filteredContainers)))
	}

	// Draw header
	headers := []string{"CONTAINER", "IMAGE", "STATE", "READY", "RESTARTS", "CPU", "MEM", "THROTTLE"}
	for col, header := range headers {
		expansion := 1
		if header == "IMAGE" {
			expansion = 2
		}
		headerText := header
		if p.containersTableCtrl != nil {
			headerText = p.containersTableCtrl.FormatColumnHeader(header)
		}
		cell := ui.StyleHeaderCell(tview.NewTableCell(headerText).
			SetSelectable(false).
			SetExpansion(expansion))
		p.containersTable.SetCell(0, col, cell)
	}

	if len(p.filteredContainers) == 0 {
		return
	}

	// Draw containers
	keys = make([]string, 0, len(p.filteredContainers))
	for row, container := range p.filteredContainers {
		rowIdx := row + 1 // Offset for header
		keys = append(keys, container.Name)

		stateText := container.State
		stateColor := okColor
		stateAttrs := tcell.AttrNone
		if container.State == "Terminated" || container.State == "CrashLoopBackOff" || container.State == "Error" {
			stateColor = errColor
			if mono {
				stateText = "! " + stateText
				stateAttrs = tcell.AttrUnderline | tcell.AttrBold
			}
		} else if container.State != "Running" {
			stateColor = warnColor
			if mono {
				stateAttrs = tcell.AttrBold
			}
		}

		readyStr := "No"
		readyColor := errColor
		readyAttrs := tcell.AttrNone
		if container.Ready {
			readyStr = "Yes"
			readyColor = okColor
		} else if mono {
			readyStr = "! No"
			readyAttrs = tcell.AttrUnderline | tcell.AttrBold
		}

		restartColor := okColor
		restartAttrs := tcell.AttrNone
		if container.RestartCount > 5 {
			restartColor = errColor
			if mono {
				restartAttrs = tcell.AttrUnderline | tcell.AttrBold
			}
		} else if container.RestartCount > 0 {
			restartColor = warnColor
			if mono {
				restartAttrs = tcell.AttrBold
			}
		}

		// Truncate image if too long
		image := container.Image
		if len(image) > 40 {
			image = image[:37] + "..."
		}

		// Format CPU: usage → request → limit → "-"
		cpuStr := "-"
		cpuColor := cellColor
		if container.CPUUsage != "" {
			cpuStr = container.CPUUsage
			cpuColor = okColor
		} else if container.CPURequest != "" {
			cpuStr = container.CPURequest
			cpuColor = mutedColor
		} else if container.CPULimit != "" {
			cpuStr = container.CPULimit
			cpuColor = mutedColor
		}

		// Format MEM: usage → request → limit → "-"
		memStr := "-"
		memColor := cellColor
		if container.MemoryUsage != "" {
			memStr = container.MemoryUsage
			memColor = okColor
		} else if container.MemoryRequest != "" {
			memStr = container.MemoryRequest
			memColor = mutedColor
		} else if container.MemoryLimit != "" {
			memStr = container.MemoryLimit
			memColor = mutedColor
		}

		p.containersTable.SetCell(rowIdx, 0, ui.NewDataCell(container.Name).SetTextColor(cellColor))
		p.containersTable.SetCell(rowIdx, 1, ui.NewDataCell(image).SetTextColor(mutedColor).SetExpansion(2).SetMaxWidth(40))
		p.containersTable.SetCell(rowIdx, 2, ui.NewDataCell(stateText).SetTextColor(stateColor).SetAttributes(stateAttrs))
		p.containersTable.SetCell(rowIdx, 3, ui.NewDataCell(readyStr).SetTextColor(readyColor).SetAttributes(readyAttrs))
		p.containersTable.SetCell(rowIdx, 4, ui.NewDataCell(fmt.Sprintf("%d", container.RestartCount)).SetTextColor(restartColor).SetAttributes(restartAttrs))
		p.containersTable.SetCell(rowIdx, 5, ui.NewDataCell(cpuStr).SetTextColor(cpuColor))
		p.containersTable.SetCell(rowIdx, 6, ui.NewDataCell(memStr).SetTextColor(memColor))
		p.containersTable.SetCell(rowIdx, 7, ui.NewDataCell(ui.FormatThrottleCell(container.CPUThrottledPct)).SetTextColor(cellColor))
	}
}

// DrawFooter draws the footer
func (p *DetailPanel) DrawFooter(_ any) {}

// Clear clears the panel
func (p *DetailPanel) Clear() {
	if p.containersTable != nil {
		p.containersTableCtrl.PreserveAndClear(func() {
			p.containersTable.Clear()
			ui.StyleTable(p.containersTable)
		})
	}
}

// GetRootView returns the root view
func (p *DetailPanel) GetRootView() tview.Primitive {
	return p.root
}

// GetChildrenViews returns child views
func (p *DetailPanel) GetChildrenViews() []tview.Primitive {
	return nil
}

// SetAppFocus sets the callback used to focus primitives in the tview app
func (p *DetailPanel) SetAppFocus(fn func(p tview.Primitive)) {
	p.setAppFocus = fn
}

func (p *DetailPanel) handleDetailInput(event *tcell.EventKey) *tcell.EventKey {
	if p.detailCols != nil {
		if rem := p.detailCols.HandleInput(event); rem == nil {
			return nil
		}
	}
	switch event.Key() {
	case tcell.KeyTab:
		p.cycleFocus()
		return nil
	case tcell.KeyBacktab:
		p.cycleFocusReverse()
		return nil
	case tcell.KeyEscape:
		if p.HandleEscape() {
			return nil
		}
	case tcell.KeyRune:
		if event.Rune() == 'n' || event.Rune() == 'N' {
			if p.data != nil && p.data.PodModel != nil && p.onNodeNavigate != nil {
				p.onNodeNavigate(p.data.PodModel.Node)
				return nil
			}
		}
	}
	return event
}

// InitFocus sets up initial focus on the Containers table when shown.
func (p *DetailPanel) InitFocus() {
	if p.expandedSection != "" {
		p.CollapseExpanded()
	}
	p.focusedChildIdx = 1 // Start with containers
	p.RestoreFocus()
}

// RestoreFocus re-applies focus to whichever child panel was last active.
func (p *DetailPanel) RestoreFocus() {
	p.updateFocusVisuals()
	p.notifyFooterContextChange()
}

// cycleFocus moves focus to the next focusable child
func (p *DetailPanel) cycleFocus() {
	if len(p.focusableItems) == 0 {
		return
	}
	if p.expandedSection != "" {
		p.CollapseExpanded()
	}
	p.focusedChildIdx = ui.CycleFocus(p.focusedChildIdx, len(p.focusableItems), false)
	p.RestoreFocus()
}

// cycleFocusReverse moves focus to the previous focusable child
func (p *DetailPanel) cycleFocusReverse() {
	if len(p.focusableItems) == 0 {
		return
	}
	if p.expandedSection != "" {
		p.CollapseExpanded()
	}
	p.focusedChildIdx = ui.CycleFocus(p.focusedChildIdx, len(p.focusableItems), true)
	p.RestoreFocus()
}

// GetFocusedPanelName returns the name of the currently focused panel ("detail" or "containers").
func (p *DetailPanel) GetFocusedPanelName() string {
	if p.focusedChildIdx == 0 {
		return "detail"
	}
	return "containers"
}

// notifyFooterContextChange calls the footer context callback if set
func (p *DetailPanel) notifyFooterContextChange() {
	if p.onFooterContextChange != nil {
		p.onFooterContextChange(p.GetFocusedPanelName())
	}
}

// updateFocusVisuals updates border colors, table selectability, and sets tview focus
func (p *DetailPanel) updateFocusVisuals() {
	for i, panel := range p.focusablePanels {
		ui.SetFlexFocused(panel, i == p.focusedChildIdx)
	}
	if p.detailCols != nil {
		p.detailCols.SetFocused(p.focusedChildIdx == 0)
	}
	if p.data != nil {
		p.drawPodDetailSection()
	}
	if p.focusedChildIdx == 1 {
		if p.containersTableCtrl != nil {
			p.containersTableCtrl.OnFocus()
		}
	} else if p.containersTableCtrl != nil {
		p.containersTableCtrl.OnBlur()
	}

	if p.setAppFocus != nil && p.focusedChildIdx >= 0 && p.focusedChildIdx < len(p.focusableItems) {
		p.setAppFocus(p.focusableItems[p.focusedChildIdx])
	}
}

// SetFocused implements ui.FocusablePanel
func (p *DetailPanel) SetFocused(focused bool) {
	if focused {
		p.updateFocusVisuals()
	}
}

// HasEscapableState implements ui.EscapablePanel
func (p *DetailPanel) HasEscapableState() bool {
	if p.containersTableCtrl != nil && p.containersTableCtrl.HasEscapableState() {
		return true
	}
	return true // Always allow ESC to go back
}

// IsFilterEditing returns whether the containers filter is being edited
func (p *DetailPanel) IsFilterEditing() bool {
	return p.containersTableCtrl != nil && p.containersTableCtrl.IsFilterEditing()
}

// IsExpanded reports whether a child subpanel is currently expanded to full modal height.
func (p *DetailPanel) IsExpanded() bool {
	return p.expandedSection != ""
}

// CollapseExpanded restores the full pod detail layout if a child subpanel is expanded.
func (p *DetailPanel) CollapseExpanded() {
	if p.expandedSection == "" {
		return
	}
	p.expandedSection = ""
	p.rebuildLayoutForExpand()
}

func (p *DetailPanel) toggleDetailExpand() {
	if p.expandedSection == "detail" {
		p.expandedSection = ""
	} else {
		p.expandedSection = "detail"
	}
	p.rebuildLayoutForExpand()
}

func (p *DetailPanel) toggleContainersExpand() {
	if p.expandedSection == "containers" {
		p.expandedSection = ""
	} else {
		p.expandedSection = "containers"
	}
	p.rebuildLayoutForExpand()
}

func (p *DetailPanel) rebuildLayoutForExpand() {
	if p.content == nil {
		return
	}
	if p.detailCols != nil {
		p.detailCols.SetExpanded(p.expandedSection == "detail")
	}
	p.content.Clear()
	switch p.expandedSection {
	case "detail":
		p.content.AddItem(p.podDetailPanel, 0, 1, true)
		p.focusedChildIdx = 0
	case "containers":
		p.content.AddItem(p.containersPanel, 0, 1, true)
		p.focusedChildIdx = 1
	default:
		terminalHeight := p.effectiveHeight()
		heights := p.calculatePanelHeights(terminalHeight)
		if heights.infoHeader > 0 {
			p.content.AddItem(p.infoHeaderPanel, heights.infoHeader, 0, false)
		}
		p.content.AddItem(p.sparklinePanel, heights.sparklines, 0, false)
		p.content.AddItem(p.podDetailPanel, heights.podDetail, 0, p.focusedChildIdx == 0)
		p.content.AddItem(p.containersPanel, 0, 1, p.focusedChildIdx != 0)
		p.lastHeightCategory = ui.GetHeightCategory(terminalHeight)
		p.lastSparklineHeight = heights.sparklines
		p.lastInfoHeaderHeight = heights.infoHeader
		p.layoutBuilt = true
	}
	p.containersPanel.SetTitle(p.formatContainersTitle(len(p.filteredContainers)))
	p.updateFocusVisuals()
	p.notifyFooterContextChange()
}

func (p *DetailPanel) formatContainersTitle(count int) string {
	pal := ui.ActivePalette()
	mono := ui.IsMonochrome()
	logsHint := "- Enter/l: logs"
	if !mono {
		logsHint = fmt.Sprintf("- [%s]Enter/l: logs[-]", ui.TagFg(pal.DataPrimary))
	}
	suffix := logsHint
	if p.expandedSection == "containers" {
		suffix += ui.FormatExpandedSuffix()
	}
	if p.containersTableCtrl != nil {
		return p.containersTableCtrl.FormatTitleWithScroll("Containers", "", count, suffix)
	}
	return fmt.Sprintf(" Containers (%d) %s ", count, suffix)
}

// HandleEscape implements ui.EscapablePanel
func (p *DetailPanel) HandleEscape() bool {
	if p.expandedSection == "detail" {
		p.CollapseExpanded()
		return true
	}
	if p.containersTableCtrl != nil && p.containersTableCtrl.HandleEscape() {
		return true
	}
	if p.expandedSection != "" {
		p.CollapseExpanded()
		return true
	}
	if p.onBack != nil {
		p.onBack()
		return true
	}
	return false
}

// podDetailHeights holds panel heights for pod detail view
type podDetailHeights struct {
	infoHeader int
	sparklines int
	podDetail  int
}

// calculatePanelHeights returns panel heights based on terminal height
// At panel height ≤31: compact layout (no info header, smaller pod detail, compact sparklines)
// Note: Panel height is ~4-5 less than terminal height due to ktop header/footer overhead
func (p *DetailPanel) calculatePanelHeights(terminalHeight int) podDetailHeights {
	// Compact layout when panel height ≤31 (corresponds to terminal ≤35-36)
	if terminalHeight <= 31 {
		return podDetailHeights{infoHeader: 0, sparklines: 3, podDetail: 8}
	}

	// Normal layout for larger terminals
	switch ui.GetHeightCategory(terminalHeight) {
	case ui.HeightCategorySmall:
		return podDetailHeights{infoHeader: 3, sparklines: 4, podDetail: 12}
	case ui.HeightCategoryMedium:
		return podDetailHeights{infoHeader: 3, sparklines: 4, podDetail: 14}
	default:
		return podDetailHeights{infoHeader: 3, sparklines: 4, podDetail: 14}
	}
}

func (p *DetailPanel) effectiveHeight() int {
	_, _, w, height := p.root.GetRect()
	// tview.NewBox initializes unrendered primitives to (0, 0, 15, 10).
	if height <= 0 || (w == 15 && height == 10) {
		return 40
	}
	return height
}

// buildLayout builds the initial layout with correct sizes based on terminal dimensions.
// Called once on first DrawBody() when dimensions are available.
func (p *DetailPanel) buildLayout() {
	terminalHeight := p.effectiveHeight()
	currentCategory := ui.GetHeightCategory(terminalHeight)
	heights := p.calculatePanelHeights(terminalHeight)

	// Build the layout with correct sizes
	p.content.Clear()
	if heights.infoHeader > 0 {
		p.content.AddItem(p.infoHeaderPanel, heights.infoHeader, 0, false)
	}
	p.content.AddItem(p.sparklinePanel, heights.sparklines, 0, false)
	p.content.AddItem(p.podDetailPanel, heights.podDetail, 0, p.focusedChildIdx == 0)
	p.content.AddItem(p.containersPanel, 0, 1, p.focusedChildIdx != 0)

	p.lastHeightCategory = currentCategory
	p.lastSparklineHeight = heights.sparklines
	p.lastInfoHeaderHeight = heights.infoHeader
	p.layoutBuilt = true
}

// checkAndRebuildLayout checks if terminal size category changed and rebuilds layout if needed
func (p *DetailPanel) checkAndRebuildLayout() {
	if p.expandedSection != "" {
		return
	}
	// Only check for rebuild after initial layout is built
	if !p.layoutBuilt {
		return
	}

	// Get actual dimensions
	_, _, w, height := p.root.GetRect()
	if height <= 0 || (w == 15 && height == 10) {
		return
	}

	terminalHeight := height
	currentCategory := ui.GetHeightCategory(terminalHeight)
	heights := p.calculatePanelHeights(terminalHeight)

	// Only rebuild if height category, sparkline height, or info header height changed
	if currentCategory == p.lastHeightCategory &&
		heights.sparklines == p.lastSparklineHeight &&
		heights.infoHeader == p.lastInfoHeaderHeight {
		return
	}

	// Track if sparkline height is changing (need to reset sparklines)
	sparklineHeightChanged := heights.sparklines != p.lastSparklineHeight

	// Clear and rebuild the flex layout
	p.content.Clear()
	if heights.infoHeader > 0 {
		p.content.AddItem(p.infoHeaderPanel, heights.infoHeader, 0, false)
	}
	p.content.AddItem(p.sparklinePanel, heights.sparklines, 0, false)
	p.content.AddItem(p.podDetailPanel, heights.podDetail, 0, p.focusedChildIdx == 0)
	p.content.AddItem(p.containersPanel, 0, 1, p.focusedChildIdx != 0)

	p.lastHeightCategory = currentCategory
	p.lastSparklineHeight = heights.sparklines
	p.lastInfoHeaderHeight = heights.infoHeader

	// Reset sparklines with new height if sparkline panel height changed
	if sparklineHeightChanged {
		p.resetSparklines()
	}
}
