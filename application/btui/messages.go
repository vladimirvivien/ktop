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

// ClusterConnectedMsg updates top-bar metadata once an asynchronous startup
// connection to the Kubernetes API succeeds.
type ClusterConnectedMsg struct {
	Context        string
	User           string
	MetricsSource  string
	MetricsHealthy bool
}

// MetricsRetryMsg reports an active startup retry attempt for a metrics backend
// (e.g. metrics-server) before falling back to metrics=none.
type MetricsRetryMsg struct {
	Source     string
	Attempt    int
	MaxRetries int
	Delay      time.Duration
}

// MetricsFallbackMsg reports that a requested metrics backend was unavailable
// after retries (or skipped by the user) and ktop fell back to none.
// When Silent is true (user already dismissed the retry modal), the UI switches
// to unavailable/tabular mode without re-opening a second toast modal.
type MetricsFallbackMsg struct {
	Source  string
	Message string
	Silent  bool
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

// BreakdownKind identifies which contextual Overview breakdown modal to display.
type BreakdownKind uint8

const (
	BreakdownCPU BreakdownKind = iota
	BreakdownMemory
	BreakdownPressure
)

// OpenBreakdownMsg requests opening a contextual telemetry breakdown modal from [1] Overview.
type OpenBreakdownMsg struct {
	Kind BreakdownKind
}

// SwitchTabMsg switches the active workspace tab (e.g. clicking Network I/O -> [6] Network,
// Disk I/O -> [5] Storage, or clicking a Cluster Summary signal pill).
type SwitchTabMsg struct {
	TabID string
}

// ToastMsg requests displaying a transient toast banner from any page or modal.
type ToastMsg struct {
	Opts bt.ToastOpts
	TTL  time.Duration
}

// LogBatchMsg delivers a batched slice of container log lines (flushed at 50ms)
// from a live k8s.LogStreamer into the active Pod Inspector modal.
type LogBatchMsg struct {
	StreamID int
	Lines    []string
	Err      error
	Done     bool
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

	IsEditing() bool
	HandleEscape() bool
	HandleKey(msg tea.KeyPressMsg) (handled bool, cmd tea.Cmd)
	HandleMouseClick(x, y, bodyW, bodyH int) tea.Cmd
	HandleMouseWheel(x, y, bodyW, bodyH int, up bool) tea.Cmd
	RenderOverlay(theme bt.Theme, w, h int) string

	KeyHints() []bt.KeyHint
	View(theme bt.Theme, w, h int, snap *snapshot.Snapshot, hist *history.Store) string
}

// YAMLResolver fetches Secret-redacted YAML for a Kubernetes object by kind/namespace/name.
type YAMLResolver func(kind, namespace, name string) (string, error)
