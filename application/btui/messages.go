package btui

import (
	"time"

	tea "charm.land/bubbletea/v2"
	apprt "github.com/vladimirvivien/ktop/application/runtime"
	"github.com/vladimirvivien/ktop/health"
	"github.com/vladimirvivien/ktop/internal/history"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	"github.com/vladimirvivien/ktop/metrics"
	"github.com/vladimirvivien/ktop/ui/bt"
)

// Rect represents a screen-space cell rectangle [X, X+W) x [Y, Y+H) shared by
// both layout rendering and mouse hit-testing.
type Rect struct {
	X, Y, W, H int
}

// Contains reports whether screen coordinate (px, py) falls inside r.
func (r Rect) Contains(px, py int) bool {
	return r.W > 0 && r.H > 0 && px >= r.X && px < r.X+r.W && py >= r.Y && py < r.Y+r.H
}

// SnapshotMsg delivers a fresh immutable cluster snapshot to the Bubble Tea model.
type SnapshotMsg struct {
	Snapshot *snapshot.Snapshot
}

// StatusMsg carries startup progress or transient capture errors.
type StatusMsg struct {
	Text string
	Err  error
}

// APIHealthMsg reports a Kubernetes API connectivity transition.
type APIHealthMsg struct {
	State   health.APIState
	Message string
}

// MetricsHealthMsg reports a debounced metrics backend health update.
type MetricsHealthMsg struct {
	Healthy    bool
	Transition apprt.MetricsHealthTransition
	Info       metrics.SourceInfo
}

// OpenInspectorMsg requests opening the shared floating InspectorModal.
type OpenInspectorMsg struct {
	Target InspectorTarget
}

type toastExpireMsg struct {
	id int
}

type animTickMsg time.Time

type spinnerTickMsg time.Time

// PageModel is the composable contract implemented by each top-level workspace tab.
type PageModel interface {
	ID() string
	Title() string
	ShortTitle() string
	Key() string

	ApplySnapshot(snap *snapshot.Snapshot, hist *history.Store, animate bool)
	StepAnimations() bool
	SnapAnimations()
	HasActiveAnimations() bool

	HandleKey(msg tea.KeyPressMsg) (handled bool, cmd tea.Cmd)
	HandleMouseClick(x, y, bodyW, bodyH int) tea.Cmd
	HandleMouseWheel(x, y, bodyW, bodyH int, up bool) tea.Cmd

	KeyHints() []bt.KeyHint
	View(theme bt.Theme, w, h int, snap *snapshot.Snapshot, hist *history.Store) string
}

// YAMLResolver fetches Secret-redacted YAML for a Kubernetes object by kind/namespace/name.
type YAMLResolver func(kind, namespace, name string) (string, error)
