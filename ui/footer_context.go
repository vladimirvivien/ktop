package ui

import "fmt"

// FooterContext defines the interface for footer content providers
type FooterContext interface {
	GetItems() []FooterItem
}

func appendPageSwitchFooterItem(items []FooterItem, pageCount int) []FooterItem {
	if pageCount > 1 {
		return append(items, FooterItem{Key: fmt.Sprintf("[1-%d]", pageCount), Action: "page"})
	}
	return items
}

func expandFooterItem(expanded bool) FooterItem {
	if expanded {
		return FooterItem{Key: "[x]", Action: "restore"}
	}
	return FooterItem{Key: "[x]", Action: "expand"}
}

// OverviewContext provides footer items for Overview page panels
type OverviewContext struct {
	FocusedPanel string // "header", "summary", "nodes", "pods"
	PageCount    int
	Expanded     bool
}

// GetItems returns footer items based on focused panel
func (c OverviewContext) GetItems() []FooterItem {
	switch c.FocusedPanel {
	case "header":
		items := appendPageSwitchFooterItem([]FooterItem{{Key: "[Tab]", Action: "next"}}, c.PageCount)
		return append(items,
			FooterItem{Key: "[/]", Action: "filter"},
			FooterItem{Key: "[?]", Action: "help"},
			FooterItem{Key: "[ESC | Ctrl+C]", Action: "quit"},
		)
	case "nodes", "pods":
		items := []FooterItem{
			{Key: "[↑/↓]", Action: "navigate"},
			{Key: "[Enter]", Action: "detail"},
			{Key: "[Tab]", Action: "next"},
		}
		items = appendPageSwitchFooterItem(items, c.PageCount)
		return append(items,
			FooterItem{Key: "[=]", Action: "cols"},
			FooterItem{Key: "[/]", Action: "filter"},
			FooterItem{Key: "[y]", Action: "copy"},
			expandFooterItem(c.Expanded),
			FooterItem{Key: "[?]", Action: "help"},
			FooterItem{Key: "[ESC | Ctrl+C]", Action: "quit"},
		)
	default: // summary or unknown
		items := appendPageSwitchFooterItem([]FooterItem{{Key: "[Tab]", Action: "next"}}, c.PageCount)
		return append(items,
			FooterItem{Key: "[?]", Action: "help"},
			FooterItem{Key: "[ESC | Ctrl+C]", Action: "quit"},
		)
	}
}

// WorkloadsContext provides footer items for the Workloads top-level page.
type WorkloadsContext struct {
	FocusedPanel string // "header", "summary", "deployments", "statefulsets", "daemonsets", "jobs"
	PageCount    int
	Expanded     bool
}

// GetItems returns footer items based on the focused Workloads section.
func (c WorkloadsContext) GetItems() []FooterItem {
	switch c.FocusedPanel {
	case "header":
		items := appendPageSwitchFooterItem([]FooterItem{{Key: "[Tab]", Action: "next"}}, c.PageCount)
		return append(items,
			FooterItem{Key: "[/]", Action: "filter"},
			FooterItem{Key: "[?]", Action: "help"},
			FooterItem{Key: "[ESC | Ctrl+C]", Action: "quit"},
		)
	case "deployments", "statefulsets", "daemonsets", "jobs":
		items := []FooterItem{
			{Key: "[↑/↓]", Action: "navigate"},
			{Key: "[Enter]", Action: "detail"},
			{Key: "[Tab]", Action: "section"},
		}
		items = appendPageSwitchFooterItem(items, c.PageCount)
		return append(items,
			FooterItem{Key: "[/]", Action: "filter"},
			FooterItem{Key: "[y]", Action: "copy"},
			expandFooterItem(c.Expanded),
			FooterItem{Key: "[?]", Action: "help"},
			FooterItem{Key: "[ESC | Ctrl+C]", Action: "quit"},
		)
	default:
		items := appendPageSwitchFooterItem([]FooterItem{{Key: "[Tab]", Action: "section"}}, c.PageCount)
		return append(items,
			FooterItem{Key: "[?]", Action: "help"},
			FooterItem{Key: "[ESC | Ctrl+C]", Action: "quit"},
		)
	}
}

// StorageContext provides footer items for the Storage top-level page.
type StorageContext struct {
	FocusedPanel string // "header", "pvcs", "pvs"
	PageCount    int
	Expanded     bool
}

// GetItems returns footer items based on the focused Storage panel.
func (c StorageContext) GetItems() []FooterItem {
	return sectionTableFooterItems(c.FocusedPanel, c.PageCount, c.Expanded, "pvcs", "pvs")
}

// NetworkContext provides footer items for the Network top-level page.
type NetworkContext struct {
	FocusedPanel string // "header", "services", "ingresses"
	PageCount    int
	Expanded     bool
}

// GetItems returns footer items based on the focused Network panel.
func (c NetworkContext) GetItems() []FooterItem {
	return sectionTableFooterItems(c.FocusedPanel, c.PageCount, c.Expanded, "services", "ingresses")
}

// DevicesContext provides footer items for the Devices top-level page.
type DevicesContext struct {
	FocusedPanel string // "header", "devices", "claims"
	PageCount    int
	Expanded     bool
}

// GetItems returns footer items based on the focused Devices panel.
func (c DevicesContext) GetItems() []FooterItem {
	return sectionTableFooterItems(c.FocusedPanel, c.PageCount, c.Expanded, "devices", "claims")
}

func sectionTableFooterItems(focusedPanel string, pageCount int, expanded bool, tablePanels ...string) []FooterItem {
	if focusedPanel == "header" {
		items := appendPageSwitchFooterItem([]FooterItem{{Key: "[Tab]", Action: "next"}}, pageCount)
		return append(items,
			FooterItem{Key: "[/]", Action: "filter"},
			FooterItem{Key: "[?]", Action: "help"},
			FooterItem{Key: "[ESC | Ctrl+C]", Action: "quit"},
		)
	}
	for _, panel := range tablePanels {
		if focusedPanel == panel {
			items := []FooterItem{
				{Key: "[↑/↓]", Action: "navigate"},
				{Key: "[Enter]", Action: "yaml"},
				{Key: "[Tab]", Action: "section"},
			}
			items = appendPageSwitchFooterItem(items, pageCount)
			return append(items,
				FooterItem{Key: "[/]", Action: "filter"},
				FooterItem{Key: "[y]", Action: "copy"},
				expandFooterItem(expanded),
				FooterItem{Key: "[?]", Action: "help"},
				FooterItem{Key: "[ESC | Ctrl+C]", Action: "quit"},
			)
		}
	}
	items := appendPageSwitchFooterItem([]FooterItem{{Key: "[Tab]", Action: "section"}}, pageCount)
	return append(items,
		FooterItem{Key: "[?]", Action: "help"},
		FooterItem{Key: "[ESC | Ctrl+C]", Action: "quit"},
	)
}

// EventsContext provides footer items for the standalone Events page.
type EventsContext struct {
	FocusedPanel string // "header" or "events"
	PageCount    int
	WarningsOnly bool
	Paused       bool
}

// GetItems returns footer items based on the focused Events panel and active toggles.
func (c EventsContext) GetItems() []FooterItem {
	switch c.FocusedPanel {
	case "header":
		items := appendPageSwitchFooterItem([]FooterItem{{Key: "[Tab]", Action: "next"}}, c.PageCount)
		return append(items,
			FooterItem{Key: "[/]", Action: "filter"},
			FooterItem{Key: "[?]", Action: "help"},
			FooterItem{Key: "[ESC | Ctrl+C]", Action: "quit"},
		)
	default: // events table
		warnAction := "warnings"
		if c.WarningsOnly {
			warnAction = "all"
		}
		followAction := "pause"
		if c.Paused {
			followAction = "live"
		}
		items := []FooterItem{
			{Key: "[↑/↓]", Action: "navigate"},
			{Key: "[Enter]", Action: "detail"},
			{Key: "[w]", Action: warnAction},
			{Key: "[f]", Action: followAction},
			{Key: "[Tab]", Action: "next"},
		}
		items = appendPageSwitchFooterItem(items, c.PageCount)
		return append(items,
			FooterItem{Key: "[/]", Action: "filter"},
			FooterItem{Key: "[y]", Action: "copy"},
			FooterItem{Key: "[?]", Action: "help"},
			FooterItem{Key: "[ESC | Ctrl+C]", Action: "quit"},
		)
	}
}

// EventDetailModalContext provides footer items when the Event Detail modal is open.
type EventDetailModalContext struct {
	CanJump  bool
	JumpKind string
}

// GetItems returns footer items for the Event Detail modal.
func (c EventDetailModalContext) GetItems() []FooterItem {
	items := []FooterItem{
		{Key: "[↑/↓]", Action: "scroll"},
	}
	if c.CanJump {
		action := "inspect"
		if c.JumpKind != "" {
			action = "inspect " + c.JumpKind
		}
		items = append(items, FooterItem{Key: "[g]", Action: action})
	}
	return append(items,
		FooterItem{Key: "[v]", Action: "yaml"},
		FooterItem{Key: "[y]", Action: "copy"},
		FooterItem{Key: "[ESC/q]", Action: "close"},
	)
}

// WorkloadDetailContext provides footer items for Workload Detail view.
type WorkloadDetailContext struct {
	FocusedPanel string // "detail", "pods", or "events"
	Expanded     bool
}

// GetItems returns footer items based on the focused Workload Detail subpanel.
func (c WorkloadDetailContext) GetItems() []FooterItem {
	switch c.FocusedPanel {
	case "detail":
		return []FooterItem{
			{Key: "[←/→]", Action: "col"},
			{Key: "[↑/↓]", Action: "scroll"},
			{Key: "[Enter/v]", Action: "yaml"},
			{Key: "[Tab]", Action: "next"},
			expandFooterItem(c.Expanded),
			{Key: "[?]", Action: "help"},
			{Key: "[ESC]", Action: "back"},
			{Key: "[Ctrl+C]", Action: "quit"},
		}
	case "events":
		return []FooterItem{
			{Key: "[↑/↓]", Action: "scroll"},
			{Key: "[Tab]", Action: "next"},
			expandFooterItem(c.Expanded),
			{Key: "[?]", Action: "help"},
			{Key: "[ESC]", Action: "back"},
			{Key: "[Ctrl+C]", Action: "quit"},
		}
	default: // pods
		return []FooterItem{
			{Key: "[↑/↓]", Action: "navigate"},
			{Key: "[Enter]", Action: "pod detail"},
			{Key: "[Tab]", Action: "next"},
			{Key: "[y]", Action: "copy"},
			expandFooterItem(c.Expanded),
			{Key: "[?]", Action: "help"},
			{Key: "[ESC]", Action: "back"},
			{Key: "[Ctrl+C]", Action: "quit"},
		}
	}
}

// PageContext provides generic footer items for top-level pages.
type PageContext struct {
	FocusedPanel string
	PageCount    int
	Extra        []FooterItem
}

// GetItems returns footer items for a generic top-level page.
func (c PageContext) GetItems() []FooterItem {
	items := []FooterItem{{Key: "[Tab]", Action: "next"}}
	if c.PageCount > 1 {
		items = append(items, FooterItem{Key: fmt.Sprintf("[1-%d]", c.PageCount), Action: "page"})
	}
	if len(c.Extra) > 0 {
		items = append(items, c.Extra...)
	} else if c.FocusedPanel == "header" {
		items = append(items, FooterItem{Key: "[/]", Action: "filter"})
	}
	return append(items,
		FooterItem{Key: "[?]", Action: "help"},
		FooterItem{Key: "[ESC | Ctrl+C]", Action: "quit"},
	)
}

// NodeDetailContext provides footer items for Node Detail page
type NodeDetailContext struct {
	FocusedPanel string // "detail", "pods"
	Expanded     bool
}

// GetItems returns footer items based on focused panel
func (c NodeDetailContext) GetItems() []FooterItem {
	switch c.FocusedPanel {
	case "detail":
		return []FooterItem{
			{Key: "[←/→]", Action: "col"},
			{Key: "[↑/↓]", Action: "scroll"},
			{Key: "[Enter/v]", Action: "yaml"},
			{Key: "[Tab]", Action: "next"},
			expandFooterItem(c.Expanded),
			{Key: "[?]", Action: "help"},
			{Key: "[ESC]", Action: "back"},
			{Key: "[Ctrl+C]", Action: "quit"},
		}
	case "pods":
		return []FooterItem{
			{Key: "[↑/↓]", Action: "navigate"},
			{Key: "[Enter]", Action: "pod detail"},
			{Key: "[v]", Action: "yaml"},
			{Key: "[Tab]", Action: "next"},
			{Key: "[y]", Action: "copy"},
			expandFooterItem(c.Expanded),
			{Key: "[?]", Action: "help"},
			{Key: "[ESC]", Action: "back"},
			{Key: "[Ctrl+C]", Action: "quit"},
		}
	default: // events
		return []FooterItem{
			{Key: "[↑/↓]", Action: "scroll"},
			{Key: "[v]", Action: "yaml"},
			{Key: "[Tab]", Action: "next"},
			{Key: "[?]", Action: "help"},
			{Key: "[ESC]", Action: "back"},
			{Key: "[Ctrl+C]", Action: "quit"},
		}
	}
}

// PodDetailContext provides footer items for the Pod Inspector modal.
type PodDetailContext struct {
	FocusedPanel string // "detail", "containers"
	Expanded     bool
}

// GetItems returns footer items based on focused panel
func (c PodDetailContext) GetItems() []FooterItem {
	switch c.FocusedPanel {
	case "detail":
		return []FooterItem{
			{Key: "[←/→]", Action: "col"},
			{Key: "[↑/↓]", Action: "scroll"},
			{Key: "[Enter/v]", Action: "yaml"},
			{Key: "[Tab]", Action: "next"},
			expandFooterItem(c.Expanded),
			{Key: "[?]", Action: "help"},
			{Key: "[ESC]", Action: "close"},
			{Key: "[Ctrl+C]", Action: "quit"},
		}
	case "containers":
		return []FooterItem{
			{Key: "[↑/↓]", Action: "navigate"},
			{Key: "[Enter]", Action: "logs"},
			{Key: "[v]", Action: "yaml"},
			{Key: "[Tab]", Action: "next"},
			{Key: "[y]", Action: "copy"},
			expandFooterItem(c.Expanded),
			{Key: "[?]", Action: "help"},
			{Key: "[ESC]", Action: "close"},
			{Key: "[Ctrl+C]", Action: "quit"},
		}
	default: // events, volumes
		return []FooterItem{
			{Key: "[↑/↓]", Action: "scroll"},
			{Key: "[v]", Action: "yaml"},
			{Key: "[Tab]", Action: "next"},
			{Key: "[?]", Action: "help"},
			{Key: "[ESC]", Action: "close"},
			{Key: "[Ctrl+C]", Action: "quit"},
		}
	}
}

// ContainerDetailContext provides footer items for Container Detail page
type ContainerDetailContext struct {
	FocusedPanel string // "detail" or "logs"
	Expanded     bool
}

// GetItems returns footer items based on focused panel
func (c ContainerDetailContext) GetItems() []FooterItem {
	switch c.FocusedPanel {
	case "logs":
		return []FooterItem{
			{Key: "[↑/↓]", Action: "scroll"},
			{Key: "[s]", Action: "stream"},
			{Key: "[t]", Action: "time"},
			{Key: "[w]", Action: "wrap"},
			{Key: "[m]", Action: "more"},
			{Key: "[/]", Action: "filter"},
			{Key: "[Tab]", Action: "next"},
			expandFooterItem(c.Expanded),
			{Key: "[g/G]", Action: "top/btm"},
			{Key: "[?]", Action: "help"},
			{Key: "[ESC]", Action: "back"},
		}
	default: // detail panel
		return []FooterItem{
			{Key: "[←/→]", Action: "col"},
			{Key: "[↑/↓]", Action: "scroll"},
			{Key: "[Enter/v/s]", Action: "spec"},
			{Key: "[Tab]", Action: "next"},
			expandFooterItem(c.Expanded),
			{Key: "[?]", Action: "help"},
			{Key: "[ESC]", Action: "back"},
			{Key: "[Ctrl+C]", Action: "quit"},
		}
	}
}
