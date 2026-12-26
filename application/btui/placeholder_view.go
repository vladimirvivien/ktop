package btui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/vladimirvivien/ktop/internal/history"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	"github.com/vladimirvivien/ktop/ui/bt"
)

// placeholderPage renders a live-telemetry preview stub for tabs not yet ported
// to the Bubble Tea v2 workspace while keeping the full 8-tab bar navigable.
type placeholderPage struct {
	id          string
	title       string
	shortTitle  string
	key         string
	description string
}

func newPlaceholderPage(id, title, shortTitle, key, description string) *placeholderPage {
	return &placeholderPage{
		id:          id,
		title:       title,
		shortTitle:  shortTitle,
		key:         key,
		description: description,
	}
}

func (p *placeholderPage) ID() string         { return p.id }
func (p *placeholderPage) Title() string      { return p.title }
func (p *placeholderPage) ShortTitle() string { return p.shortTitle }
func (p *placeholderPage) Key() string        { return p.key }

func (p *placeholderPage) ApplySnapshot(*snapshot.Snapshot, *history.Store, bool) {}
func (p *placeholderPage) StepAnimations() bool                                   { return false }
func (p *placeholderPage) SnapAnimations()                                        {}
func (p *placeholderPage) HasActiveAnimations() bool                              { return false }
func (p *placeholderPage) IsEditing() bool                                        { return false }
func (p *placeholderPage) HandleEscape() bool                                     { return false }
func (p *placeholderPage) HandleKey(tea.KeyPressMsg) (bool, tea.Cmd)              { return false, nil }
func (p *placeholderPage) HandleMouseClick(int, int, int, int) tea.Cmd            { return nil }
func (p *placeholderPage) HandleMouseWheel(int, int, int, int, bool) tea.Cmd      { return nil }
func (p *placeholderPage) RenderOverlay(_ bt.Theme, _, _ int) string              { return "" }
func (p *placeholderPage) KeyHints() []bt.KeyHint                                 { return nil }

func (p *placeholderPage) View(theme bt.Theme, w, h int, snap *snapshot.Snapshot, _ *history.Store) string {
	liveLine := p.liveStats(snap)
	lines := []string{
		"",
		"  " + theme.StyleFG(theme.Accent).Bold(true).Render("● "+p.title) + "  " + theme.StyleFG(theme.Muted).Render("(v2 workspace in progress)"),
		"",
		"  " + theme.StyleFG(theme.Text).Render(p.description),
		"",
		"  " + theme.StyleFG(theme.Muted).Render("Live snapshot telemetry: ") + theme.StyleFG(theme.OK).Render(liveLine),
		"",
		"  " + theme.StyleFG(theme.Subtle).Render("Press 1 to return to [1] Overview Telemetry Wall, or run with --ui=v1 for the current full tab."),
	}
	return bt.RenderPanel(theme, bt.PanelOpts{
		Title:   fmt.Sprintf("[%s] %s", p.key, p.title),
		Width:   w,
		Height:  h,
		Focused: true,
	}, strings.Join(lines, "\n"))
}

func (p *placeholderPage) liveStats(snap *snapshot.Snapshot) string {
	if snap == nil {
		return "waiting for snapshot..."
	}
	switch p.id {
	case "nodes":
		return fmt.Sprintf("%d/%d nodes ready", snap.Summary.NodesReady, snap.Summary.NodesCount)
	case "pods":
		return fmt.Sprintf("%d/%d pods running (%d restarts)", snap.Summary.PodsRunning, snap.Summary.PodsAvailable, snap.Summary.ContainerRestarts)
	case "workloads":
		if snap.Workloads != nil {
			return fmt.Sprintf("%d deploys · %d sts · %d ds · %d jobs",
				len(snap.Workloads.Deployments), len(snap.Workloads.StatefulSets),
				len(snap.Workloads.DaemonSets), len(snap.Workloads.Jobs))
		}
		return fmt.Sprintf("%d/%d deployments ready", snap.Summary.DeploymentsReady, snap.Summary.DeploymentsTotal)
	case "storage":
		if snap.Storage != nil {
			return fmt.Sprintf("%d PVCs · %d PVs · %d high-fill", len(snap.Storage.PVCs), len(snap.Storage.PVs), snap.Storage.Summary.HighFillCount)
		}
		return fmt.Sprintf("%d PVCs · %d PVs", snap.Summary.PVCCount, snap.Summary.PVCount)
	case "network":
		if snap.Network != nil {
			return fmt.Sprintf("%d Services · %d Ingresses", len(snap.Network.Services), len(snap.Network.Ingresses))
		}
		return "network informer ready"
	case "events":
		if snap.Events != nil {
			return fmt.Sprintf("%d events (%d warnings)", snap.Events.Summary.Total, snap.Events.Summary.WarningCount)
		}
		return "events stream ready"
	case "devices":
		if snap.Devices != nil {
			return fmt.Sprintf("%d pools · %d consumers", len(snap.Devices.Pools), len(snap.Devices.Consumers))
		}
		return "CPU-only cluster (0 accelerator pools)"
	default:
		return "connected"
	}
}
