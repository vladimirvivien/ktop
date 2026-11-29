package workloads

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/vladimirvivien/ktop/application"
	"github.com/vladimirvivien/ktop/ui"
	"github.com/vladimirvivien/ktop/views/model"
)

// Page is the top-level Workloads multi-page view managing Summary,
// Deployments, StatefulSets, DaemonSets, Jobs, and Workload Detail drill-down.
type Page struct {
	app             *application.Application
	title           string
	root            *tview.Flex
	grid            *tview.Grid
	summary         *summaryPanel
	deployments     *workloadTable[model.DeploymentModel]
	statefulsets    *workloadTable[model.StatefulSetModel]
	daemonsets      *workloadTable[model.DaemonSetModel]
	jobs            *workloadTable[model.JobModel]
	children        []tview.Primitive
	childPanels     []ui.Panel
	namespaceFilter string
	expandedSection string
	lastSnap        model.WorkloadsSnapshot

	detailMu     sync.RWMutex
	detailActive bool
	detailKind   model.WorkloadKind
	detailNS     string
	detailName   string
	detailPanel  *DetailPanel
}

// New constructs the Workloads top-level page controller.
func New(app *application.Application, title string) *Page {
	p := &Page{
		app:   app,
		title: title,
	}
	p.Layout(nil)
	return p
}

func (p *Page) Layout(_ any) {
	if p.root != nil {
		return
	}

	p.summary = newSummaryPanel(fmt.Sprintf(" %s  Summary ", ui.Icons.Thermometer))

	workloadCols := []string{"NS", "NAME", "READY", "CPU", "MEM", "AGE", "STATUS"}
	workloadKeys := map[string]rune{
		"NS":     'n',
		"NAME":   'm',
		"READY":  'r',
		"CPU":    'c',
		"MEM":    'e',
		"AGE":    'a',
		"STATUS": 's',
	}

	p.deployments = newWorkloadTable(p.app, workloadTableConfig[model.DeploymentModel]{
		title:          "Deployments",
		icon:           ui.Icons.Rocket,
		columns:        workloadCols,
		columnToKey:    workloadKeys,
		defaultSortCol: "NS",
		defaultSortAsc: true,
		sortFn:         model.SortDeploymentModelsBy,
		namespaceFn:    func(d model.DeploymentModel) string { return d.Namespace },
		nameFn:         func(d model.DeploymentModel) string { return d.Name },
		statusFn:       func(d model.DeploymentModel) string { return d.Status },
		filterCellsFn: func(d model.DeploymentModel) []string {
			return []string{d.Namespace, d.Name, d.Status, fmt.Sprintf("%d/%d", d.Ready, d.Desired)}
		},
		cellFn: renderDeploymentCell,
		onSelect: func(d model.DeploymentModel) {
			if p.app != nil {
				p.app.NavigateToWorkloadDetail(string(model.WorkloadKindDeployment), d.Namespace, d.Name)
			}
		},
		onExpand: func() {
			p.toggleExpand("deployments")
		},
	})

	p.statefulsets = newWorkloadTable(p.app, workloadTableConfig[model.StatefulSetModel]{
		title:          "StatefulSets",
		icon:           ui.Icons.Package,
		columns:        workloadCols,
		columnToKey:    workloadKeys,
		defaultSortCol: "NS",
		defaultSortAsc: true,
		sortFn:         model.SortStatefulSetModelsBy,
		namespaceFn:    func(s model.StatefulSetModel) string { return s.Namespace },
		nameFn:         func(s model.StatefulSetModel) string { return s.Name },
		statusFn:       func(s model.StatefulSetModel) string { return s.Status },
		filterCellsFn: func(s model.StatefulSetModel) []string {
			return []string{s.Namespace, s.Name, s.Status, fmt.Sprintf("%d/%d", s.Ready, s.Desired)}
		},
		cellFn: renderStatefulSetCell,
		onSelect: func(s model.StatefulSetModel) {
			if p.app != nil {
				p.app.NavigateToWorkloadDetail(string(model.WorkloadKindStatefulSet), s.Namespace, s.Name)
			}
		},
		onExpand: func() {
			p.toggleExpand("statefulsets")
		},
	})

	p.daemonsets = newWorkloadTable(p.app, workloadTableConfig[model.DaemonSetModel]{
		title:          "DaemonSets",
		icon:           ui.Icons.Controller,
		columns:        workloadCols,
		columnToKey:    workloadKeys,
		defaultSortCol: "NS",
		defaultSortAsc: true,
		sortFn:         model.SortDaemonSetModelsBy,
		namespaceFn:    func(ds model.DaemonSetModel) string { return ds.Namespace },
		nameFn:         func(ds model.DaemonSetModel) string { return ds.Name },
		statusFn:       func(ds model.DaemonSetModel) string { return ds.Status },
		filterCellsFn: func(ds model.DaemonSetModel) []string {
			return []string{ds.Namespace, ds.Name, ds.Status, fmt.Sprintf("%d/%d", ds.Ready, ds.Desired)}
		},
		cellFn: renderDaemonSetCell,
		onSelect: func(ds model.DaemonSetModel) {
			if p.app != nil {
				p.app.NavigateToWorkloadDetail(string(model.WorkloadKindDaemonSet), ds.Namespace, ds.Name)
			}
		},
		onExpand: func() {
			p.toggleExpand("daemonsets")
		},
	})

	p.jobs = newWorkloadTable(p.app, workloadTableConfig[model.JobModel]{
		title: "Jobs",
		icon:  ui.Icons.Clock,
		columns: []string{
			"NS", "NAME", "COMPLETIONS", "AGE", "STATUS",
		},
		columnToKey: map[string]rune{
			"NS":          'n',
			"NAME":        'm',
			"COMPLETIONS": 'c',
			"AGE":         'a',
			"STATUS":      's',
		},
		defaultSortCol: "NS",
		defaultSortAsc: true,
		sortFn:         model.SortJobModelsBy,
		namespaceFn:    func(j model.JobModel) string { return j.Namespace },
		nameFn:         func(j model.JobModel) string { return j.Name },
		statusFn:       func(j model.JobModel) string { return j.Status },
		filterCellsFn: func(j model.JobModel) []string {
			return []string{j.Namespace, j.Name, j.Status}
		},
		cellFn: renderJobCell,
		onSelect: func(j model.JobModel) {
			if p.app != nil {
				p.app.NavigateToWorkloadDetail(string(model.WorkloadKindJob), j.Namespace, j.Name)
			}
		},
		onExpand: func() {
			p.toggleExpand("jobs")
		},
	})

	p.children = []tview.Primitive{
		p.deployments.TablePrimitive(),
		p.statefulsets.TablePrimitive(),
		p.daemonsets.TablePrimitive(),
		p.jobs.TablePrimitive(),
	}
	p.childPanels = []ui.Panel{
		p.deployments,
		p.statefulsets,
		p.daemonsets,
		p.jobs,
	}

	p.grid = tview.NewGrid().
		SetRows(-1, -1).
		SetColumns(-1, -1).
		SetGap(1, 1).
		AddItem(p.deployments.GetRootView(), 0, 0, 1, 1, 0, 0, false).
		AddItem(p.statefulsets.GetRootView(), 0, 1, 1, 1, 0, 0, false).
		AddItem(p.daemonsets.GetRootView(), 1, 0, 1, 1, 0, 0, false).
		AddItem(p.jobs.GetRootView(), 1, 1, 1, 1, 0, 0, false)

	p.root = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(p.summary.GetRootView(), 3, 0, false).
		AddItem(p.grid, 0, 1, false)
}

func (p *Page) Run(ctx context.Context) error {
	p.Layout(nil)

	if p.app != nil {
		p.app.AddNamespaceFilterListener(func(namespace string) {
			p.SetNamespaceFilter(namespace)
			p.app.Refresh()
		})
		p.app.SetWorkloadDetailCallback(p.showWorkloadDetail)
		p.app.AddDetailResetListener(func() {
			p.clearDetailState()
		})

		if client := p.app.GetK8sClient(); client != nil {
			ctrl := client.Controller()
			ctrl.SetWorkloadsRefreshFunc(p.RefreshWorkloads)
		}
	}
	return nil
}

// RefreshWorkloads updates all workload tables, summary counters, and any open
// Workload Detail view on the UI goroutine.
func (p *Page) RefreshWorkloads(ctx context.Context, snap model.WorkloadsSnapshot) error {
	var detailData *model.WorkloadDetailData
	detailActive, detailKind, detailNS, detailName := p.getDetailTarget()
	if detailActive && p.app != nil && p.app.GetK8sClient() != nil {
		if d, err := p.app.GetK8sClient().Controller().BuildWorkloadDetailData(ctx, detailKind, detailNS, detailName); err == nil {
			detailData = d
		}
	}

	if p.app != nil {
		p.app.QueueUpdateDraw(func() {
			p.applySnapshot(snap)
			if detailData != nil && p.detailPanel != nil {
				active, curKind, curNS, curName := p.getDetailTarget()
				if active && curKind == detailKind && curNS == detailNS && curName == detailName {
					p.detailPanel.DrawBody(detailData)
				}
			}
		})
	} else {
		p.applySnapshot(snap)
	}
	return nil
}

func (p *Page) applySnapshot(snap model.WorkloadsSnapshot) {
	p.lastSnap = snap
	p.deployments.DrawBody(snap.Deployments)
	p.statefulsets.DrawBody(snap.StatefulSets)
	p.daemonsets.DrawBody(snap.DaemonSets)
	p.jobs.DrawBody(snap.Jobs)
	p.summary.DrawBody(model.ComputeWorkloadSummary(snap, p.namespaceFilter))
}

// SetNamespaceFilter updates the namespace filter across all workload tables and summary counts.
func (p *Page) SetNamespaceFilter(ns string) {
	p.namespaceFilter = strings.TrimSpace(ns)
	p.deployments.SetNamespaceFilter(p.namespaceFilter)
	p.statefulsets.SetNamespaceFilter(p.namespaceFilter)
	p.daemonsets.SetNamespaceFilter(p.namespaceFilter)
	p.jobs.SetNamespaceFilter(p.namespaceFilter)
	p.summary.DrawBody(model.ComputeWorkloadSummary(p.lastSnap, p.namespaceFilter))
}

func (p *Page) ensureDetailPanel() {
	if p.detailPanel != nil {
		return
	}
	p.detailPanel = NewDetailPanel()
	p.detailPanel.SetOnBack(func() {
		p.clearDetailState()
		p.app.NavigateBack()
	})
	p.detailPanel.SetOnPodSelected(func(namespace, podName string) {
		p.app.NavigateToPodDetail(namespace, podName)
	})
	p.detailPanel.SetAppFocus(func(prim tview.Primitive) {
		p.app.Focus(prim)
	})
	p.detailPanel.SetOnFooterContextChange(func(focusedPanel string) {
		p.app.SetFooterContext(ui.WorkloadDetailContext{
			FocusedPanel: focusedPanel,
			Expanded:     p.detailPanel.IsExpanded(),
		})
	})
	p.detailPanel.SetOnYank(func(target string) {
		if p.app != nil {
			p.app.ShowToast(fmt.Sprintf("Copied %q to clipboard", target), ui.ToastSuccess, 2_000_000_000)
		}
	})
	p.detailPanel.SetOnViewYAML(func(detail *model.WorkloadDetailData) {
		if p.app == nil || detail == nil {
			return
		}
		yamlText, err := ui.FormatObjectYAML(detail.RawObject)
		if err != nil {
			p.app.ShowToast(fmt.Sprintf("Unable to render YAML: %v", err), ui.ToastError, 3_000_000_000)
			return
		}
		const modalID = "workload-yaml-modal"
		modal := ui.NewYAMLModal(ui.YAMLModalConfig{
			Title:   fmt.Sprintf("%s YAML: %s/%s", detail.Kind, detail.Namespace, detail.Name),
			Content: yamlText,
			OnClose: func() {
				p.app.DismissModalPage(modalID)
				if p.detailPanel != nil {
					p.detailPanel.RestoreFocus()
				}
			},
			OnYank: func(_ string) {
				p.app.ShowToast(fmt.Sprintf("Copied %s %s/%s YAML to clipboard", detail.Kind, detail.Namespace, detail.Name), ui.ToastSuccess, 2_000_000_000)
			},
		})
		p.app.ShowModalPage(modalID, modal.GetRootView())
	})
	p.detailPanel.SetGetTerminalHeightFunc(func() int {
		if p.app != nil {
			return p.app.GetTerminalHeight()
		}
		return 50
	})
	p.app.AddDetailPage("workload_detail", p.detailPanel.GetRootView())
}

func (p *Page) showWorkloadDetail(kindRaw, namespace, name string) {
	if p.app == nil {
		return
	}
	p.ensureDetailPanel()
	kind := model.ParseWorkloadKind(kindRaw)
	p.setDetailTarget(kind, namespace, name)

	if client := p.app.GetK8sClient(); client != nil {
		if detail, err := client.Controller().BuildWorkloadDetailData(context.Background(), kind, namespace, name); err == nil && detail != nil {
			p.detailPanel.DrawBody(detail)
		}
	}
	p.app.ShowDetailPage("workload_detail")
	p.detailPanel.InitFocus()
}

func (p *Page) setDetailTarget(kind model.WorkloadKind, ns, name string) {
	p.detailMu.Lock()
	defer p.detailMu.Unlock()
	p.detailActive = true
	p.detailKind = kind
	p.detailNS = ns
	p.detailName = name
}

func (p *Page) clearDetailState() {
	p.detailMu.Lock()
	defer p.detailMu.Unlock()
	p.detailActive = false
	p.detailKind = ""
	p.detailNS = ""
	p.detailName = ""
}

func (p *Page) getDetailTarget() (bool, model.WorkloadKind, string, string) {
	p.detailMu.RLock()
	defer p.detailMu.RUnlock()
	return p.detailActive, p.detailKind, p.detailNS, p.detailName
}

// GetActiveDetailPanel implements application detail focus/escape resolution.
func (p *Page) GetActiveDetailPanel() ui.EscapablePanel {
	p.detailMu.RLock()
	active := p.detailActive
	p.detailMu.RUnlock()
	if active && p.detailPanel != nil {
		return p.detailPanel
	}
	return nil
}

// IsFilterEditing reports whether any child workload table is actively editing its filter.
func (p *Page) IsFilterEditing() bool {
	return p.deployments.IsFilterEditing() ||
		p.statefulsets.IsFilterEditing() ||
		p.daemonsets.IsFilterEditing() ||
		p.jobs.IsFilterEditing()
}

// IsExpanded reports whether a workload section is currently expanded to full height.
func (p *Page) IsExpanded() bool {
	return p.expandedSection != ""
}

// CollapseExpanded restores the 2x2 workload grid layout if currently expanded.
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
	p.deployments.SetExpanded(p.expandedSection == "deployments")
	p.statefulsets.SetExpanded(p.expandedSection == "statefulsets")
	p.daemonsets.SetExpanded(p.expandedSection == "daemonsets")
	p.jobs.SetExpanded(p.expandedSection == "jobs")

	p.root.Clear()
	var targetRoot, focusTarget tview.Primitive
	switch p.expandedSection {
	case "deployments":
		targetRoot = p.deployments.GetRootView()
		focusTarget = p.deployments.TablePrimitive()
	case "statefulsets":
		targetRoot = p.statefulsets.GetRootView()
		focusTarget = p.statefulsets.TablePrimitive()
	case "daemonsets":
		targetRoot = p.daemonsets.GetRootView()
		focusTarget = p.daemonsets.TablePrimitive()
	case "jobs":
		targetRoot = p.jobs.GetRootView()
		focusTarget = p.jobs.TablePrimitive()
	}

	if targetRoot != nil {
		p.root.AddItem(targetRoot, 0, 1, true)
		if p.app != nil {
			p.app.Focus(focusTarget)
		}
	} else {
		p.root.AddItem(p.summary.GetRootView(), 3, 0, false)
		p.root.AddItem(p.grid, 0, 1, false)
	}

	if p.app != nil {
		p.app.UpdateFooterContext()
		p.app.Refresh()
	}
}

// HasEscapableState implements ui.EscapablePanel.
func (p *Page) HasEscapableState() bool {
	return p.deployments.HasEscapableState() ||
		p.statefulsets.HasEscapableState() ||
		p.daemonsets.HasEscapableState() ||
		p.jobs.HasEscapableState() ||
		p.expandedSection != ""
}

// HandleEscape implements ui.EscapablePanel.
func (p *Page) HandleEscape() bool {
	for _, tbl := range []ui.EscapablePanel{p.deployments, p.statefulsets, p.daemonsets, p.jobs} {
		if tbl.HandleEscape() {
			return true
		}
	}
	if p.expandedSection != "" {
		p.CollapseExpanded()
		return true
	}
	return false
}

func (p *Page) DrawHeader(_ any) {}
func (p *Page) DrawBody(data any) {
	if snap, ok := data.(model.WorkloadsSnapshot); ok {
		p.applySnapshot(snap)
	}
}
func (p *Page) DrawFooter(_ any)                    {}
func (p *Page) Clear()                              {}
func (p *Page) GetTitle() string                    { return p.title }
func (p *Page) GetRootView() tview.Primitive        { return p.root }
func (p *Page) GetChildrenViews() []tview.Primitive { return p.children }

// GetChildPanel returns the ordered Panel for Tab focus highlighting.
func (p *Page) GetChildPanel(index int) ui.Panel {
	if index < 0 || index >= len(p.childPanels) {
		return nil
	}
	return p.childPanels[index]
}

func renderDeploymentCell(d model.DeploymentModel, col string, rowColor tcell.Color) *tview.TableCell {
	switch col {
	case "NS":
		return ui.NewDataCell(d.Namespace).SetTextColor(rowColor).SetMaxWidth(14)
	case "NAME":
		return ui.NewDataCell(d.Name).SetTextColor(rowColor).SetMaxWidth(24)
	case "READY":
		return ui.NewDataCell(fmt.Sprintf("%d/%d", d.Ready, d.Desired)).SetTextColor(rowColor)
	case "CPU":
		return renderCPUUsageCell(d.Usage, metricValueColor(d.Status, rowColor))
	case "MEM":
		return renderMemUsageCell(d.Usage, metricValueColor(d.Status, rowColor))
	case "AGE":
		return ui.NewDataCell(d.Age).SetTextColor(rowColor)
	case "STATUS":
		return ui.StyleStatusCell(ui.NewDataCell(d.Status), d.Status, "workload")
	default:
		return ui.NewDataCell("").SetTextColor(rowColor)
	}
}

func renderStatefulSetCell(s model.StatefulSetModel, col string, rowColor tcell.Color) *tview.TableCell {
	switch col {
	case "NS":
		return ui.NewDataCell(s.Namespace).SetTextColor(rowColor).SetMaxWidth(14)
	case "NAME":
		return ui.NewDataCell(s.Name).SetTextColor(rowColor).SetMaxWidth(24)
	case "READY":
		return ui.NewDataCell(fmt.Sprintf("%d/%d", s.Ready, s.Desired)).SetTextColor(rowColor)
	case "CPU":
		return renderCPUUsageCell(s.Usage, metricValueColor(s.Status, rowColor))
	case "MEM":
		return renderMemUsageCell(s.Usage, metricValueColor(s.Status, rowColor))
	case "AGE":
		return ui.NewDataCell(s.Age).SetTextColor(rowColor)
	case "STATUS":
		return ui.StyleStatusCell(ui.NewDataCell(s.Status), s.Status, "workload")
	default:
		return ui.NewDataCell("").SetTextColor(rowColor)
	}
}

func renderDaemonSetCell(ds model.DaemonSetModel, col string, rowColor tcell.Color) *tview.TableCell {
	switch col {
	case "NS":
		return ui.NewDataCell(ds.Namespace).SetTextColor(rowColor).SetMaxWidth(14)
	case "NAME":
		return ui.NewDataCell(ds.Name).SetTextColor(rowColor).SetMaxWidth(24)
	case "READY":
		return ui.NewDataCell(fmt.Sprintf("%d/%d", ds.Ready, ds.Desired)).SetTextColor(rowColor)
	case "CPU":
		return renderCPUUsageCell(ds.Usage, metricValueColor(ds.Status, rowColor))
	case "MEM":
		return renderMemUsageCell(ds.Usage, metricValueColor(ds.Status, rowColor))
	case "AGE":
		return ui.NewDataCell(ds.Age).SetTextColor(rowColor)
	case "STATUS":
		return ui.StyleStatusCell(ui.NewDataCell(ds.Status), ds.Status, "workload")
	default:
		return ui.NewDataCell("").SetTextColor(rowColor)
	}
}

func metricValueColor(status string, rowColor tcell.Color) tcell.Color {
	if ui.IsMonochrome() {
		return tcell.ColorDefault
	}
	if ui.GetStatusSeverity(status, "workload") == ui.StatusSeverityOK {
		return ui.ActivePalette().DataSecondary
	}
	return rowColor
}

func renderCPUUsageCell(u model.WorkloadUsage, valueColor tcell.Color) *tview.TableCell {
	if !u.HasCPU || u.CPU == nil {
		return ui.NewDataCell("n/a").SetTextColor(mutedCellColor())
	}
	return ui.NewDataCell(ui.FormatCPU(u.CPU)).SetTextColor(valueColor)
}

func renderMemUsageCell(u model.WorkloadUsage, valueColor tcell.Color) *tview.TableCell {
	if !u.HasMem || u.Mem == nil {
		return ui.NewDataCell("n/a").SetTextColor(mutedCellColor())
	}
	return ui.NewDataCell(strings.TrimSpace(ui.FormatMemory(u.Mem))).SetTextColor(valueColor)
}

func renderJobCell(j model.JobModel, col string, rowColor tcell.Color) *tview.TableCell {
	switch col {
	case "NS":
		return ui.NewDataCell(j.Namespace).SetTextColor(rowColor).SetMaxWidth(14)
	case "NAME":
		return ui.NewDataCell(j.Name).SetTextColor(rowColor).SetMaxWidth(24)
	case "COMPLETIONS":
		return ui.NewDataCell(j.FormatCompletions()).SetTextColor(rowColor)
	case "AGE":
		return ui.NewDataCell(j.Age).SetTextColor(rowColor)
	case "STATUS":
		return ui.StyleStatusCell(ui.NewDataCell(j.Status), j.Status, "workload")
	default:
		return ui.NewDataCell("").SetTextColor(rowColor)
	}
}

func mutedCellColor() tcell.Color {
	if ui.IsMonochrome() {
		return tcell.ColorDefault
	}
	return ui.ActivePalette().StatusMuted
}
