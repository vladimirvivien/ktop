package btui

import (
	"fmt"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	"github.com/vladimirvivien/ktop/ui/bt"
)

// NamespaceAware is implemented by pages that filter displayed resources by namespace.
type NamespaceAware interface {
	SetNamespace(ns string)
}

// RenderHelpModal renders the floating '?' keyboard & mouse shortcut reference.
func RenderHelpModal(theme bt.Theme, screenW, screenH int) string {
	mw := clampInt(screenW*80/100, 56, min(104, max(56, screenW-4)))
	mh := clampInt(screenH*76/100, 16, min(26, max(16, screenH-4)))
	innerW := max(20, mw-2)

	sec := func(title string) string {
		return " " + theme.StyleFG(theme.Accent).Bold(true).Render(title)
	}
	row := func(key, desc string) string {
		return fmt.Sprintf("  %s  %s",
			theme.StyleFG(theme.Text).Bold(true).Render(fmt.Sprintf("%-11s", key)),
			theme.StyleFG(theme.Muted).Render(desc),
		)
	}

	left := []string{
		sec("Navigation & Global"),
		row("1 - 8", "Jump directly to workspace tab"),
		row("< / >", "Previous / next workspace tab"),
		row("N", "Global namespace switcher"),
		row("T", "Cycle theme (dark/light/ansi/mono)"),
		row("A", "Toggle smooth spring animations"),
		row("M", "Toggle mouse support"),
		row("? / F1", "Toggle this help overlay"),
		row("R", "Retry Kubernetes API when offline"),
		row("q / Esc×2", "Quit ktop (or Ctrl+C)"),
		"",
		sec("Overview ([1])"),
		row("v", "Toggle Telemetry Wall ↔ Classic Tables"),
		row("t", "Cycle time window (5m / 15m / 1h)"),
		row("y", "Toggle auto-Y / 100% chart ceiling"),
		row("g", "Toggle per-node CPU/MEM overlay"),
	}

	right := []string{
		sec("Tables & Workspaces ([2]-[8])"),
		row("↑↓ / j k", "Move selection (persists on refresh)"),
		row("g / G", "Jump to top / bottom row (PgUp/PgDn)"),
		row("tab", "Switch focused table pane"),
		row("n/c/m/a/s", "Sort by Name/CPU/Mem/Age/Status"),
		row("/", "Inline filter (Enter apply, Esc clear)"),
		row("=", "Column visibility picker"),
		row("x / X", "Expand / restore focused table"),
		row("y / Y", "Copy selected resource to clipboard"),
		row("w / f / g", "Events: warn-only / pause / jump"),
		"",
		sec("Floating Inspector Modal"),
		row("Enter / v", "Open Inspector / jump directly to YAML"),
		row("1-5 / tab", "Switch Info / Pods / Logs / Events / YAML"),
		row("f / w / C", "Logs: follow / wrap / cycle container"),
		row("/ + n / N", "YAML search / next & prev match"),
		row("x / Esc", "Expand modal / Back or Close"),
	}

	var body string
	if innerW >= 82 {
		colW := (innerW - 3) / 2
		div := theme.StyleFG(theme.Border).Render(" │ ")
		n := max(len(left), len(right))
		lines := make([]string, 0, n)
		for i := 0; i < n; i++ {
			l, r := "", ""
			if i < len(left) {
				l = left[i]
			}
			if i < len(right) {
				r = right[i]
			}
			lines = append(lines, bt.FitLine(l, colW)+div+bt.FitLine(r, innerW-3-colW))
		}
		body = strings.Join(lines, "\n")
	} else {
		body = strings.Join(append(left, append([]string{""}, right...)...), "\n")
	}

	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:       "ktop Help · Keyboard & Mouse Reference",
		RightTitle:  "? / esc ✕",
		FooterLeft:  "Mouse: click tabs, focus panels, select/double-click rows, scroll wheel",
		FooterRight: "esc close",
		Width:       mw,
		Height:      mh,
		Focused:     true,
	}, body)
}

// NamespacePicker is an interactive floating modal for switching the global
// namespace filter across all workspaces.
type NamespacePicker struct {
	all      []string
	filtered []string
	query    string
	selected int
	current  string
}

// NewNamespacePicker constructs a NamespacePicker populated from snap.
func NewNamespacePicker(snap *snapshot.Snapshot, current string) *NamespacePicker {
	if current == "" {
		current = "all"
	}
	nsSet := map[string]struct{}{}
	if snap != nil {
		for _, p := range snap.Pods {
			if p.Namespace != "" {
				nsSet[p.Namespace] = struct{}{}
			}
		}
		if snap.Workloads != nil {
			for _, d := range snap.Workloads.Deployments {
				if d.Namespace != "" {
					nsSet[d.Namespace] = struct{}{}
				}
			}
			for _, s := range snap.Workloads.StatefulSets {
				if s.Namespace != "" {
					nsSet[s.Namespace] = struct{}{}
				}
			}
			for _, d := range snap.Workloads.DaemonSets {
				if d.Namespace != "" {
					nsSet[d.Namespace] = struct{}{}
				}
			}
			for _, j := range snap.Workloads.Jobs {
				if j.Namespace != "" {
					nsSet[j.Namespace] = struct{}{}
				}
			}
		}
		if snap.Storage != nil {
			for _, pvc := range snap.Storage.PVCs {
				if pvc.Namespace != "" {
					nsSet[pvc.Namespace] = struct{}{}
				}
			}
		}
		if snap.Network != nil {
			for _, svc := range snap.Network.Services {
				if svc.Namespace != "" {
					nsSet[svc.Namespace] = struct{}{}
				}
			}
			for _, ing := range snap.Network.Ingresses {
				if ing.Namespace != "" {
					nsSet[ing.Namespace] = struct{}{}
				}
			}
		}
		if snap.Events != nil {
			for _, ev := range snap.Events.Items {
				if ev.Namespace != "" {
					nsSet[ev.Namespace] = struct{}{}
				}
			}
		}
		if snap.Devices != nil {
			for _, c := range snap.Devices.Consumers {
				if c.Namespace != "" {
					nsSet[c.Namespace] = struct{}{}
				}
			}
		}
	}
	if current != "all" {
		nsSet[current] = struct{}{}
	}

	sorted := make([]string, 0, len(nsSet))
	for ns := range nsSet {
		sorted = append(sorted, ns)
	}
	sort.Strings(sorted)

	all := append([]string{"all"}, sorted...)
	np := &NamespacePicker{
		all:     all,
		current: current,
	}
	np.refilter()
	for i, ns := range np.filtered {
		if ns == current {
			np.selected = i
			break
		}
	}
	return np
}

func (np *NamespacePicker) refilter() {
	q := strings.ToLower(strings.TrimSpace(np.query))
	np.filtered = np.filtered[:0]
	for _, ns := range np.all {
		if q == "" || strings.Contains(strings.ToLower(ns), q) {
			np.filtered = append(np.filtered, ns)
		}
	}
	if np.selected >= len(np.filtered) {
		np.selected = max(0, len(np.filtered)-1)
	}
}

// HandleKey processes keyboard input. Returns (chosenNamespace, closed).
func (np *NamespacePicker) HandleKey(msg tea.KeyPressMsg) (string, bool) {
	switch msg.String() {
	case "esc":
		return "", true
	case "enter":
		if len(np.filtered) > 0 && np.selected >= 0 && np.selected < len(np.filtered) {
			return np.filtered[np.selected], true
		}
		return "", true
	case "up", "ctrl+p":
		if np.selected > 0 {
			np.selected--
		}
		return "", false
	case "down", "ctrl+n":
		if np.selected < len(np.filtered)-1 {
			np.selected++
		}
		return "", false
	case "backspace":
		if len(np.query) > 0 {
			r := []rune(np.query)
			np.query = string(r[:len(r)-1])
			np.refilter()
		}
		return "", false
	default:
		if txt := msg.Text; txt != "" && !strings.ContainsAny(txt, "\r\n\t") {
			np.query += txt
			np.refilter()
		}
		return "", false
	}
}

// View renders the floating namespace switcher modal.
func (np *NamespacePicker) View(theme bt.Theme, screenW, screenH int) string {
	mw := clampInt(screenW*44/100, 38, min(58, max(38, screenW-4)))
	mh := clampInt(len(np.all)+6, 10, min(22, max(10, screenH-4)))
	innerW := max(18, mw-2)
	listH := max(3, mh-5)

	prompt := fmt.Sprintf(" %s %s",
		theme.StyleFG(theme.Accent).Bold(true).Render("Filter:"),
		theme.StyleFG(theme.Text).Render(np.query+"█"),
	)
	sep := theme.StyleFG(theme.Border).Render(strings.Repeat("─", innerW))

	lines := []string{prompt, sep}
	start := 0
	if np.selected >= listH {
		start = np.selected - listH + 1
	}
	end := min(len(np.filtered), start+listH)
	if len(np.filtered) == 0 {
		lines = append(lines, " "+theme.StyleFG(theme.Muted).Render("No matching namespaces"))
	} else {
		for i := start; i < end; i++ {
			ns := np.filtered[i]
			mark := " "
			if ns == np.current {
				mark = "●"
			}
			label := fmt.Sprintf(" %s %s", mark, ns)
			if i == np.selected {
				st := lipgloss.NewStyle().Bold(true)
				if theme.Monochrome {
					st = st.Reverse(true)
				} else {
					st = st.Background(theme.SelectBg).Foreground(theme.SelectFg)
				}
				lines = append(lines, st.Render(bt.FitLine("▸"+label, innerW)))
			} else {
				lines = append(lines, bt.FitLine(" "+theme.StyleFG(theme.Text).Render(label), innerW))
			}
		}
	}

	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:       "Switch Namespace",
		RightTitle:  fmt.Sprintf("%d/%d", len(np.filtered), len(np.all)),
		FooterLeft:  "type filter · ↑↓ select · ↵ apply",
		FooterRight: "esc cancel",
		Width:       mw,
		Height:      mh,
		Focused:     true,
	}, strings.Join(lines, "\n"))
}
