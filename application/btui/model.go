package btui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	apprt "github.com/vladimirvivien/ktop/application/runtime"
	"github.com/vladimirvivien/ktop/buildinfo"
	"github.com/vladimirvivien/ktop/health"
	"github.com/vladimirvivien/ktop/internal/format"
	"github.com/vladimirvivien/ktop/internal/history"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	itheme "github.com/vladimirvivien/ktop/internal/theme"
	"github.com/vladimirvivien/ktop/ui/bt"
)

// RootConfig configures a RootModel instance.
type RootConfig struct {
	ThemePreset        bt.ThemeName
	ColorMode          itheme.ColorMode
	InitialPage        string
	OverviewMode       string
	MetricsSource      string
	ClusterContext     string
	ClusterUser        string
	Namespace          string
	MetricsHealthy     bool
	Prefill            time.Duration
	Animations         bool
	DemoMode           bool
	ShowAllColumns     bool
	NodeColumns        []string
	PodColumns         []string
	NodeSortCol        string
	NodeSortAsc        bool
	PodSortCol         string
	PodSortAsc         bool
	History            *history.Store
	InitialSnap        *snapshot.Snapshot
	YAML               YAMLResolver
	LogStarter         LogStreamStarter
	LogSend            func(tea.Msg)
	OnReconnect        func()
	OnSkipMetricsRetry func()
}

var splashSpinnerFrames = [...]string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// RootModel is the top-level Bubble Tea v2 model owning global chrome, tab routing,
// theme resolution, toast notifications, and the shared floating InspectorModal.
type RootModel struct {
	width  int
	height int

	pages     []PageModel
	activeIdx int

	themePreset    bt.ThemeName
	colorMode      itheme.ColorMode
	isDark         bool
	theme          bt.Theme
	animations     bool
	demoMode       bool
	clusterContext string
	clusterUser    string
	namespace      string
	metricsHealthy bool
	metricsName    string

	statusText string
	lastErr    error
	apiState   health.APIState

	prefill        time.Duration
	prefillStart   time.Time
	prefillSamples int
	prefillDone    bool

	snap    *snapshot.Snapshot
	history *history.Store

	inspector          *InspectorModal
	breakdown          *BreakdownModal
	helpOpen           bool
	nsPicker           *NamespacePicker
	yamlLookup         YAMLResolver
	logStarter         LogStreamStarter
	logSend            func(tea.Msg)
	onReconnect        func()
	onSkipMetricsRetry func()

	toastID              int
	toast                bt.ToastOpts
	toastShown           bool
	startupDismissed     bool
	escQuitPending       bool
	metricsRetrying      bool
	metricsRetryMsg      string
	metricsUnavailable   bool
	metricsHadDisconnect bool

	mouseEnabled  bool
	animating     bool
	spinnerActive bool
	spinnerFrame  int
}

// NewRootModel constructs a RootModel with the 8 canonical tabs registered.
func NewRootModel(cfg RootConfig) *RootModel {
	if cfg.History == nil {
		cfg.History = history.NewStore(history.DefaultMaxSamples)
	}
	if cfg.Namespace == "" {
		cfg.Namespace = "all"
	}
	if cfg.ThemePreset == "" {
		cfg.ThemePreset = bt.ThemeAuto
	}
	if cfg.ColorMode == "" {
		cfg.ColorMode = itheme.ColorModeAuto
	}

	persistCols := !cfg.DemoMode
	overviewPage := NewOverviewPageWithOptions(
		cfg.OverviewMode,
		cfg.ShowAllColumns, cfg.NodeColumns, cfg.PodColumns,
		cfg.NodeSortCol, cfg.NodeSortAsc, cfg.PodSortCol, cfg.PodSortAsc,
		persistCols,
	)
	if strings.EqualFold(cfg.MetricsSource, "none") {
		overviewPage.SetMetricsDisabled(true)
	}
	nodesPage := NewNodesPage(cfg.ShowAllColumns, cfg.NodeColumns, cfg.NodeSortCol, cfg.NodeSortAsc, persistCols)
	podsPage := NewPodsPage(cfg.ShowAllColumns, cfg.PodColumns, cfg.PodSortCol, cfg.PodSortAsc, persistCols)
	workloadsPage := NewWorkloadsPage()
	storagePage := NewStoragePage()
	networkPage := NewNetworkPage()
	eventsPage := NewEventsPage()
	devicesPage := NewDevicesPage()

	pages := []PageModel{
		overviewPage,
		nodesPage,
		podsPage,
		workloadsPage,
		storagePage,
		networkPage,
		eventsPage,
		devicesPage,
	}
	for _, p := range pages {
		if na, ok := p.(NamespaceAware); ok {
			na.SetNamespace(cfg.Namespace)
		}
	}

	m := &RootModel{
		width:              120,
		height:             36,
		pages:              pages,
		activeIdx:          0,
		themePreset:        cfg.ThemePreset,
		colorMode:          cfg.ColorMode,
		isDark:             true,
		animations:         cfg.Animations,
		demoMode:           cfg.DemoMode,
		clusterContext:     cfg.ClusterContext,
		clusterUser:        cfg.ClusterUser,
		namespace:          cfg.Namespace,
		metricsHealthy:     cfg.MetricsHealthy,
		metricsName:        cfg.MetricsSource,
		prefill:            cfg.Prefill,
		prefillDone:        cfg.Prefill <= 0,
		statusText:         "Connecting to cluster...",
		apiState:           health.APIHealthy,
		history:            cfg.History,
		yamlLookup:         cfg.YAML,
		logStarter:         cfg.LogStarter,
		logSend:            cfg.LogSend,
		onReconnect:        cfg.OnReconnect,
		onSkipMetricsRetry: cfg.OnSkipMetricsRetry,
		mouseEnabled:       true,
	}
	m.theme = bt.ResolveThemeWithMode(m.themePreset, m.colorMode, m.isDark)

	if cfg.InitialPage != "" {
		m.selectPageByID(cfg.InitialPage)
	}
	if cfg.InitialSnap != nil {
		if m.prefill > 0 && m.prefillStart.IsZero() {
			m.prefillStart = time.Now()
			m.prefillSamples = 1
		}
		m.applySnapshot(cfg.InitialSnap, false)
	}
	return m
}

// Init requests terminal background polarity for automatic dark/light theme resolution.
func (m *RootModel) Init() tea.Cmd {
	if m.needsSpinner() {
		m.spinnerActive = true
		return tea.Batch(tea.RequestBackgroundColor, scheduleSpinnerTick())
	}
	return tea.RequestBackgroundColor
}

// Update handles Bubble Tea messages and delegates page/modal events cleanly.
func (m *RootModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tea.BackgroundColorMsg:
		m.isDark = msg.IsDark()
		m.theme = bt.ResolveThemeWithMode(m.themePreset, m.colorMode, m.isDark)
		return m, nil

	case StatusMsg:
		m.statusText = msg.Text
		m.lastErr = msg.Err
		if m.needsSpinner() && !m.spinnerActive {
			m.spinnerActive = true
			return m, scheduleSpinnerTick()
		}
		return m, nil

	case ClusterConnectedMsg:
		if msg.Context != "" {
			m.clusterContext = msg.Context
		}
		if msg.User != "" {
			m.clusterUser = msg.User
		}
		if msg.MetricsSource != "" {
			m.metricsName = msg.MetricsSource
			m.setMetricsDisabled(strings.EqualFold(msg.MetricsSource, "none"))
		}
		m.metricsHealthy = msg.MetricsHealthy
		m.metricsRetrying = false
		if msg.MetricsHealthy {
			m.metricsUnavailable = false
		}
		m.apiState = health.APIHealthy
		return m, nil

	case MetricsRetryMsg:
		m.metricsRetrying = true
		m.metricsHadDisconnect = true
		m.metricsName = msg.Source
		m.metricsHealthy = false
		m.metricsRetryMsg = fmt.Sprintf("Waiting for %s · retry %d/%d in %s", msg.Source, msg.Attempt, msg.MaxRetries, msg.Delay)
		title := "Metrics Server Unavailable"
		if m.snap == nil {
			// Combine startup syncing and metrics connection into one continuous startup toast.
			title = "Starting ktop"
		}
		toastCmd := m.showToast(bt.ToastOpts{
			Level:      bt.ToastWarning,
			Title:      title,
			Message:    m.metricsRetryMsg,
			Hint:       "Press Esc or Enter to switch to metrics=none · q to quit",
			Spinner:    m.currentSpinner(),
			Persistent: true,
		}, 0)
		if m.needsSpinner() && !m.spinnerActive {
			m.spinnerActive = true
			return m, tea.Batch(toastCmd, scheduleSpinnerTick())
		}
		return m, toastCmd

	case MetricsFallbackMsg:
		m.metricsRetrying = false
		m.metricsHadDisconnect = true
		m.applyMetricsUnavailable()
		if msg.Silent {
			m.toastShown = false
			return m, nil
		}
		msgText := msg.Message
		if msgText == "" {
			msgText = fmt.Sprintf("%s unavailable — falling back to metrics=none (showing requests)", msg.Source)
		}
		return m, m.showToast(bt.ToastOpts{
			Level:      bt.ToastWarning,
			Title:      "Metrics Server Disconnected",
			Message:    msgText,
			Hint:       "Press Esc or Enter to dismiss",
			Persistent: true,
		}, 0)

	case APIHealthMsg:
		m.apiState = msg.State
		switch msg.State {
		case health.APIHealthy:
			return m, m.showToast(bt.ToastOpts{
				Level:   bt.ToastSuccess,
				Title:   "Kubernetes API",
				Message: msg.Message,
			}, 1500*time.Millisecond)
		case health.APIUnhealthy:
			toastCmd := m.showToast(bt.ToastOpts{
				Level:      bt.ToastWarning,
				Title:      "API Reconnecting",
				Message:    msg.Message,
				Hint:       "Press R to retry now · Esc to dismiss · q to quit",
				Spinner:    m.currentSpinner(),
				Persistent: true,
			}, 0)
			if m.needsSpinner() && !m.spinnerActive {
				m.spinnerActive = true
				return m, tea.Batch(toastCmd, scheduleSpinnerTick())
			}
			return m, toastCmd
		case health.APIDisconnected:
			return m, m.showToast(bt.ToastOpts{
				Level:      bt.ToastError,
				Title:      "API Disconnected",
				Message:    msg.Message,
				Hint:       "Press R to retry · Esc to view cached data · q to quit",
				Persistent: true,
			}, 0)
		}
		return m, nil

	case MetricsHealthMsg:
		m.metricsHealthy = msg.Healthy
		if msg.Info.Type != "" {
			m.metricsName = msg.Info.Type
		}
		switch msg.Transition {
		case apprt.MetricsTransitionConnected:
			wasDisconnected := m.metricsHadDisconnect || m.metricsRetrying || m.metricsUnavailable
			m.metricsRetrying = false
			m.metricsUnavailable = false
			m.metricsHadDisconnect = false
			// During initial startup, the unified startup toast already covers
			// cluster sync + metrics connection; only show a separate confirmation
			// toast when recovering from a prior disconnect or retry.
			if !wasDisconnected || m.snap == nil {
				return m, nil
			}
			return m, m.showToast(bt.ToastOpts{
				Level:   bt.ToastSuccess,
				Title:   "Metrics Connected",
				Message: fmt.Sprintf("%s metrics active", msg.Info.Type),
			}, 1500*time.Millisecond)
		case apprt.MetricsTransitionDisconnected:
			m.metricsHadDisconnect = true
			return m, m.showToast(bt.ToastOpts{
				Level:   bt.ToastError,
				Title:   "Metrics Disconnected",
				Message: fmt.Sprintf("%s connection lost — live metrics unavailable", msg.Info.Type),
				Hint:    "Press Esc or Enter to dismiss",
			}, 0)
		}
		return m, nil

	case toastExpireMsg:
		if msg.id == m.toastID && !m.toast.IsBlocking() {
			m.toastShown = false
			m.escQuitPending = false
		}
		return m, nil

	case ToastMsg:
		return m, m.showToast(msg.Opts, msg.TTL)

	case LogBatchMsg:
		if m.inspector != nil {
			m.inspector.ApplyLogBatch(msg)
		}
		return m, nil

	case OpenInspectorMsg:
		if m.inspector != nil {
			m.inspector.Close()
		}
		m.inspector = NewInspectorModal(msg.Target, m.yamlLookup, m.logStarter, m.logSend, m.demoMode)
		return m, nil

	case OpenBreakdownMsg:
		if m.inspector != nil {
			m.inspector.Close()
			m.inspector = nil
		}
		m.breakdown = NewBreakdownModal(msg.Kind)
		return m, nil

	case SwitchTabMsg:
		if m.inspector != nil {
			m.inspector.Close()
			m.inspector = nil
		}
		m.breakdown = nil
		m.selectPageByID(msg.TabID)
		return m, nil

	case SnapshotMsg:
		if msg.Snapshot != nil {
			m.statusText = ""
			m.lastErr = nil
			if m.prefill > 0 && !m.prefillDone {
				if m.prefillStart.IsZero() {
					m.prefillStart = time.Now()
				}
				m.prefillSamples++
				if time.Since(m.prefillStart) >= m.prefill {
					m.prefillDone = true
				}
			}
			shouldAnimate := m.animations && !m.theme.Monochrome && !m.inSplash()
			m.applySnapshot(msg.Snapshot, shouldAnimate)
			var cmds []tea.Cmd
			if shouldAnimate && m.anyAnimationsActive() && !m.animating {
				m.animating = true
				cmds = append(cmds, scheduleAnimTick())
			}
			if m.needsSpinner() && !m.spinnerActive {
				m.spinnerActive = true
				cmds = append(cmds, scheduleSpinnerTick())
			}
			if len(cmds) > 0 {
				return m, tea.Batch(cmds...)
			}
		}
		return m, nil

	case spinnerTickMsg:
		if m.prefill > 0 && !m.prefillDone && !m.prefillStart.IsZero() && time.Since(m.prefillStart) >= m.prefill {
			m.prefillDone = true
		}
		if !m.needsSpinner() {
			m.spinnerActive = false
			return m, nil
		}
		m.spinnerFrame = (m.spinnerFrame + 1) % len(splashSpinnerFrames)
		return m, scheduleSpinnerTick()

	case animTickMsg:
		if !m.animations || m.theme.Monochrome {
			m.snapAllAnimations()
			m.animating = false
			return m, nil
		}
		if m.stepAllAnimations() {
			return m, scheduleAnimTick()
		}
		m.animating = false
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKey(msg)

	case tea.MouseClickMsg:
		if m.mouseEnabled {
			return m.handleMouseClick(msg)
		}
		return m, nil

	case tea.MouseWheelMsg:
		if m.mouseEnabled {
			return m.handleMouseWheel(msg)
		}
		return m, nil
	}

	return m, nil
}

func (m *RootModel) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := msg.String()

	if k == "ctrl+c" {
		if m.inspector != nil {
			m.inspector.Close()
		}
		return m, tea.Quit
	}

	// Centered toast modal sits at the highest Z-layer (including startup,
	// metrics-server retries, API offline alerts, and double-Esc quit prompt).
	if m.toastShown {
		if m.escQuitPending {
			if k == "esc" || k == "q" {
				if m.inspector != nil {
					m.inspector.Close()
				}
				return m, tea.Quit
			}
			// Any other key cancels the double-Esc quit prompt and proceeds normally.
			m.escQuitPending = false
			m.toastShown = false
		} else {
			if k == "q" {
				if m.inspector != nil {
					m.inspector.Close()
				}
				return m, tea.Quit
			}
			if m.metricsRetrying && (k == "esc" || k == "enter") {
				m.metricsRetrying = false
				m.applyMetricsUnavailable()
				m.toastShown = false
				if m.onSkipMetricsRetry != nil {
					m.onSkipMetricsRetry()
				}
				return m, nil
			}
			if (k == "R" || k == "r") && m.apiState != health.APIHealthy && m.onReconnect != nil {
				m.onReconnect()
				return m, nil
			}
			if m.toast.IsBlocking() {
				if k == "esc" || k == "enter" {
					m.toastShown = false
					if m.snap == nil {
						m.startupDismissed = true
					}
				}
				return m, nil
			}
			// Quick informational/success confirmations dismiss early on any key.
			m.toastShown = false
			if k == "esc" || k == "enter" || k == " " {
				return m, nil
			}
		}
	}

	// Startup / --prefill toast overlay: allow quitting or skipping prefill early.
	if m.showStartupToast() {
		switch k {
		case "q":
			return m, tea.Quit
		case "R", "r":
			if m.apiState != health.APIHealthy && m.onReconnect != nil {
				m.onReconnect()
			}
			return m, nil
		case "enter", " ", "esc":
			if m.snap != nil && m.prefill > 0 && !m.prefillDone {
				m.prefillDone = true
				m.spinnerActive = false
			} else if k == "esc" && m.snap == nil {
				m.startupDismissed = true
			}
			return m, nil
		}
		return m, nil
	}

	if m.helpOpen {
		switch k {
		case "q":
			if m.inspector != nil {
				m.inspector.Close()
			}
			return m, tea.Quit
		case "esc", "?", "f1":
			m.helpOpen = false
		}
		return m, nil
	}

	if m.nsPicker != nil {
		chosen, closed := m.nsPicker.HandleKey(msg)
		if closed {
			m.nsPicker = nil
			if chosen != "" && chosen != m.namespace {
				m.setNamespace(chosen)
				return m, m.showToast(bt.ToastOpts{
					Level:   bt.ToastInfo,
					Title:   "Namespace",
					Message: "Scoped to " + chosen,
				}, 1500*time.Millisecond)
			}
		}
		return m, nil
	}

	if m.inspector != nil {
		if k == "q" && !m.inspector.IsEditing() {
			m.inspector.Close()
			return m, tea.Quit
		}
		closed, cmd := m.inspector.HandleKey(msg, m.snap, m.height)
		if closed {
			m.inspector.Close()
			m.inspector = nil
		}
		return m, cmd
	}

	if m.breakdown != nil {
		if k == "q" {
			return m, tea.Quit
		}
		closed, cmd := m.breakdown.HandleKey(msg, m.snap)
		if closed {
			m.breakdown = nil
		}
		return m, cmd
	}

	// When the active page has an inline filter or modal picker open, route all
	// keystrokes directly to the page so typing never triggers global shortcuts.
	if page := m.activePage(); page != nil && page.IsEditing() {
		_, cmd := page.HandleKey(msg)
		return m, cmd
	}

	// API disconnect/reconnecting manual retry shortcut.
	if (k == "R" || k == "r") && m.apiState != health.APIHealthy && m.onReconnect != nil {
		m.onReconnect()
		return m, nil
	}

	switch k {
	case "q":
		return m, tea.Quit
	case "?", "f1":
		m.helpOpen = true
		return m, nil
	case "N":
		m.nsPicker = NewNamespacePicker(m.snap, m.namespace)
		return m, nil
	case "T":
		m.cycleTheme()
		return m, nil
	case "A":
		m.animations = !m.animations
		if !m.animations {
			m.snapAllAnimations()
			m.animating = false
		}
		return m, nil
	case "M":
		m.mouseEnabled = !m.mouseEnabled
		return m, nil
	case ">":
		if len(m.pages) > 1 {
			m.activeIdx = (m.activeIdx + 1) % len(m.pages)
		}
		return m, nil
	case "<":
		if len(m.pages) > 1 {
			m.activeIdx = (m.activeIdx - 1 + len(m.pages)) % len(m.pages)
		}
		return m, nil
	case "esc":
		if page := m.activePage(); page != nil && page.HandleEscape() {
			return m, nil
		}
		if m.activeIdx != 0 {
			m.activeIdx = 0
			return m, nil
		}
		m.escQuitPending = true
		return m, m.showToast(bt.ToastOpts{
			Level:   bt.ToastInfo,
			Title:   "Quit ktop",
			Message: "Press Esc again to quit",
			Hint:    "Or press q to quit immediately",
		}, 2500*time.Millisecond)
	}

	// Numeric tab keys 1..9.
	if len(k) == 1 && k[0] >= '1' && k[0] <= '9' {
		idx := int(k[0] - '1')
		if idx < len(m.pages) {
			m.activeIdx = idx
			return m, nil
		}
	}

	if page := m.activePage(); page != nil {
		if handled, cmd := page.HandleKey(msg); handled || cmd != nil {
			return m, cmd
		}
	}

	return m, nil
}

func (m *RootModel) handleMouseClick(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	if msg.Button != tea.MouseLeft {
		return m, nil
	}
	w := max(m.width, 60)
	h := max(m.height, 18)

	if m.toastShown {
		if m.metricsRetrying {
			m.metricsRetrying = false
			m.applyMetricsUnavailable()
			m.toastShown = false
			if m.onSkipMetricsRetry != nil {
				m.onSkipMetricsRetry()
			}
			return m, nil
		}
		m.escQuitPending = false
		m.toastShown = false
		if m.snap == nil {
			m.startupDismissed = true
		}
		return m, nil
	}
	if m.showStartupToast() {
		if m.snap != nil && m.prefill > 0 && !m.prefillDone {
			m.prefillDone = true
			m.spinnerActive = false
		}
		return m, nil
	}
	if m.helpOpen {
		m.helpOpen = false
		return m, nil
	}
	if m.nsPicker != nil {
		m.nsPicker = nil
		return m, nil
	}

	if m.inspector != nil {
		closed, cmd := m.inspector.HandleMouseClick(msg.X, msg.Y, w, h, m.snap)
		if closed {
			m.inspector.Close()
			m.inspector = nil
		}
		return m, cmd
	}

	if m.breakdown != nil {
		closed, cmd := m.breakdown.HandleMouseClick(msg.X, msg.Y, w, h, m.snap)
		if closed {
			m.breakdown = nil
		}
		return m, cmd
	}

	tabH := m.tabBarHeight(h)
	topChromeH := 1 + tabH

	// Rows 1..topChromeH-1 hold the tab bar (row 0 is the static info header).
	if msg.Y >= 1 && msg.Y < topChromeH {
		for _, b := range bt.TabBarBounds(w, m.tabItems(), tabH == 3) {
			if msg.X >= b.StartX && msg.X < b.EndX && b.Index < len(m.pages) {
				m.activeIdx = b.Index
				return m, nil
			}
		}
		return m, nil
	}

	// Delegate workspace body clicks below info header + tab bar.
	bodyH := max(1, h-topChromeH-m.footerSepHeight(h)-1)
	if msg.Y >= topChromeH && msg.Y < topChromeH+bodyH {
		if page := m.activePage(); page != nil {
			return m, page.HandleMouseClick(msg.X, msg.Y-topChromeH, w, bodyH)
		}
	}
	return m, nil
}

func (m *RootModel) handleMouseWheel(msg tea.MouseWheelMsg) (tea.Model, tea.Cmd) {
	up := msg.Button == tea.MouseWheelUp
	w := max(m.width, 60)
	h := max(m.height, 18)

	if m.inspector != nil {
		m.inspector.HandleMouseWheel(up, h)
		return m, nil
	}
	if m.breakdown != nil {
		m.breakdown.HandleMouseWheel(up, m.snap)
		return m, nil
	}

	topChromeH := 1 + m.tabBarHeight(h)
	bodyH := max(1, h-topChromeH-m.footerSepHeight(h)-1)
	if msg.Y >= topChromeH && msg.Y < topChromeH+bodyH {
		if page := m.activePage(); page != nil {
			return m, page.HandleMouseWheel(msg.X, msg.Y-topChromeH, w, bodyH, up)
		}
	}
	return m, nil
}

func (m *RootModel) applyMetricsUnavailable() {
	m.metricsUnavailable = true
	m.metricsName = "none"
	m.metricsHealthy = false
	m.setMetricsDisabled(true)
	if m.snap != nil {
		m.applySnapshot(stripUsageMetrics(m.snap), false)
	}
}

func stripUsageMetrics(snap *snapshot.Snapshot) *snapshot.Snapshot {
	if snap == nil {
		return nil
	}
	cp := snap.Clone()
	cp.Cluster.MetricsSource = "none"
	cp.Summary.HasUsageCPU = false
	cp.Summary.HasUsageMemory = false
	cp.Summary.UsageCPUMillis = 0
	cp.Summary.UsageMemoryBytes = 0
	for i := range cp.Nodes {
		cp.Nodes[i].HasUsageCPU = false
		cp.Nodes[i].HasUsageMemory = false
		cp.Nodes[i].UsageCPUMillis = 0
		cp.Nodes[i].UsageMemoryBytes = 0
	}
	for i := range cp.Pods {
		cp.Pods[i].UsageCPUMillis = 0
		cp.Pods[i].UsageMemoryBytes = 0
	}
	return cp
}

func (m *RootModel) applySnapshot(snap *snapshot.Snapshot, animate bool) {
	if m.metricsUnavailable && snap != nil && !strings.EqualFold(snap.Cluster.MetricsSource, "none") {
		snap = stripUsageMetrics(snap)
	}
	m.snap = snap
	if m.demoMode {
		m.history.PushSnapshot(snap)
	}
	for _, p := range m.pages {
		p.ApplySnapshot(snap, m.history, animate)
	}
}

func (m *RootModel) anyAnimationsActive() bool {
	for _, p := range m.pages {
		if p.HasActiveAnimations() {
			return true
		}
	}
	return false
}

func (m *RootModel) stepAllAnimations() bool {
	active := false
	for _, p := range m.pages {
		if p.StepAnimations() {
			active = true
		}
	}
	return active
}

func (m *RootModel) snapAllAnimations() {
	for _, p := range m.pages {
		p.SnapAnimations()
	}
}

func (m *RootModel) cycleTheme() {
	m.themePreset = bt.NextTheme(m.theme.Name)
	mode := m.colorMode
	if m.themePreset == bt.ThemeMonochrome {
		mode = itheme.ColorModeNone
	} else if mode == itheme.ColorModeNone {
		mode = itheme.ColorModeAuto
	}
	m.theme = bt.ResolveThemeWithMode(m.themePreset, mode, m.isDark)
	if m.theme.Monochrome {
		m.snapAllAnimations()
		m.animating = false
	}
}

func (m *RootModel) showToast(opts bt.ToastOpts, ttl time.Duration) tea.Cmd {
	m.toastID++
	id := m.toastID
	m.toast = opts
	m.toastShown = true
	if opts.IsBlocking() {
		return nil
	}
	if ttl <= 0 {
		ttl = 1500 * time.Millisecond
	}
	return tea.Tick(ttl, func(time.Time) tea.Msg {
		return toastExpireMsg{id: id}
	})
}

func (m *RootModel) setNamespace(ns string) {
	if ns == "" {
		ns = "all"
	}
	m.namespace = ns
	for _, p := range m.pages {
		if na, ok := p.(NamespaceAware); ok {
			na.SetNamespace(ns)
		}
	}
}

func (m *RootModel) selectPageByID(id string) {
	target := strings.ToLower(strings.TrimSpace(id))
	for i, p := range m.pages {
		if strings.EqualFold(p.ID(), target) || strings.EqualFold(p.Title(), target) {
			m.activeIdx = i
			return
		}
	}
}

func (m *RootModel) activePage() PageModel {
	if m.activeIdx < 0 || m.activeIdx >= len(m.pages) {
		return nil
	}
	return m.pages[m.activeIdx]
}

func (m *RootModel) tabItems() []bt.TabItem {
	items := make([]bt.TabItem, len(m.pages))
	for i, p := range m.pages {
		items[i] = bt.TabItem{
			Key:        p.Key(),
			Label:      p.Title(),
			ShortLabel: p.ShortTitle(),
		}
	}
	return items
}

func scheduleAnimTick() tea.Cmd {
	return tea.Tick(time.Second/30, func(t time.Time) tea.Msg {
		return animTickMsg(t)
	})
}

func scheduleSpinnerTick() tea.Cmd {
	return tea.Tick(125*time.Millisecond, func(t time.Time) tea.Msg {
		return spinnerTickMsg(t)
	})
}

func (m *RootModel) setMetricsDisabled(disabled bool) {
	if len(m.pages) == 0 {
		return
	}
	if ov, ok := m.pages[0].(*OverviewPage); ok {
		ov.SetMetricsDisabled(disabled)
	}
}

func (m *RootModel) currentSpinner() string {
	if m.theme.Monochrome || !m.animations {
		return "●"
	}
	return splashSpinnerFrames[m.spinnerFrame]
}

func (m *RootModel) inSplash() bool {
	if m.snap == nil && m.apiState != health.APIHealthy {
		return false
	}
	return m.snap == nil || (m.prefill > 0 && !m.prefillDone)
}

func (m *RootModel) showStartupToast() bool {
	if m.toastShown || m.startupDismissed {
		return false
	}
	return m.inSplash()
}

func (m *RootModel) needsSpinner() bool {
	if !m.animations || m.theme.Monochrome {
		return false
	}
	if m.showStartupToast() {
		return true
	}
	if m.toastShown && (m.metricsRetrying || m.apiState == health.APIUnhealthy) {
		return true
	}
	return false
}

func (m *RootModel) activeToast() (bt.ToastOpts, bool) {
	if m.toastShown {
		opts := m.toast
		if m.metricsRetrying || m.apiState == health.APIUnhealthy {
			opts.Spinner = m.currentSpinner()
		}
		return opts, true
	}
	if !m.showStartupToast() {
		return bt.ToastOpts{}, false
	}

	spin := m.currentSpinner()
	if m.lastErr != nil {
		return bt.ToastOpts{
			Level:      bt.ToastError,
			Title:      "Startup Error",
			Message:    m.lastErr.Error(),
			Hint:       "Press Esc to dismiss · q to quit",
			Persistent: true,
		}, true
	}
	if m.snap != nil && m.prefill > 0 && !m.prefillDone {
		elapsed := time.Since(m.prefillStart)
		if elapsed < 0 {
			elapsed = 0
		}
		ratio := safeRatio(elapsed.Seconds(), m.prefill.Seconds())
		return bt.ToastOpts{
			Level:        bt.ToastInfo,
			Title:        "Pre-filling Telemetry",
			Message:      fmt.Sprintf("Collecting chart samples... %d (%ds / %ds)", m.prefillSamples, int(elapsed.Seconds()), int(m.prefill.Seconds())),
			Hint:         "Press Enter or Esc to open dashboard now · q to quit",
			Spinner:      spin,
			ShowProgress: true,
			Progress:     ratio,
			Persistent:   true,
		}, true
	}
	msg := m.statusText
	if msg == "" {
		if m.metricsName != "" && !strings.EqualFold(m.metricsName, "none") {
			msg = fmt.Sprintf("Syncing cluster & connecting %s...", m.metricsName)
		} else {
			msg = "Syncing Kubernetes informers..."
		}
	}
	return bt.ToastOpts{
		Level:      bt.ToastInfo,
		Title:      "Starting ktop",
		Message:    msg,
		Hint:       "Loading cluster data · press q to quit",
		Spinner:    spin,
		Persistent: true,
	}, true
}

// View renders the Bubble Tea v2 screen.
func (m *RootModel) View() tea.View {
	w := m.width
	h := m.height
	if w <= 0 {
		w = 120
	}
	if h <= 0 {
		h = 36
	}

	content := m.renderBase(w, h)
	if m.helpOpen {
		content = bt.CompositeModal(m.theme, content, RenderHelpModal(m.theme, w, h), w, h)
	} else if m.nsPicker != nil {
		content = bt.CompositeModal(m.theme, content, m.nsPicker.View(m.theme, w, h), w, h)
	} else if m.inspector != nil && m.snap != nil {
		modal := m.inspector.View(m.theme, w, h, m.snap, m.history)
		content = bt.CompositeModal(m.theme, content, modal, w, h)
	} else if m.breakdown != nil && m.snap != nil {
		modal := m.breakdown.View(m.theme, w, h, m.snap, m.history)
		content = bt.CompositeModal(m.theme, content, modal, w, h)
	} else if !m.showStartupToast() {
		if page := m.activePage(); page != nil {
			if ov := page.RenderOverlay(m.theme, w, h); ov != "" {
				content = bt.CompositeModal(m.theme, content, ov, w, h)
			}
		}
	}
	if opts, ok := m.activeToast(); ok {
		content = bt.CompositeToast(m.theme, content, opts, w, h)
	}

	v := tea.NewView(content)
	v.AltScreen = true
	if m.mouseEnabled {
		v.MouseMode = tea.MouseModeCellMotion
	} else {
		v.MouseMode = tea.MouseModeNone
	}
	return v
}

func (m *RootModel) tabBarHeight(h int) int {
	if h >= 30 {
		return 3
	}
	return 1
}

func (m *RootModel) footerSepHeight(h int) int {
	if h >= 12 {
		return 1
	}
	return 0
}

func (m *RootModel) renderFooterRule(w int) string {
	line := strings.Repeat("─", max(1, w))
	if m.theme.Monochrome {
		return line
	}
	return m.theme.StyleFG(m.theme.Border).Render(line)
}

func (m *RootModel) renderBase(w, h int) string {
	tabH := m.tabBarHeight(h)
	sepH := m.footerSepHeight(h)
	infoBar := bt.RenderInfoHeader(m.theme, w, m.infoHeaderOpts())
	tabBar := bt.RenderTabBar(m.theme, w, m.tabItems(), m.activeIdx, tabH == 3)
	keyBar := bt.RenderKeyBar(m.theme, w, m.keyHints(), m.renderRightNote())

	availH := max(1, h-1-tabH-sepH-1)

	var body string
	if page := m.activePage(); page != nil {
		snap := m.snap
		if snap == nil {
			snap = &snapshot.Snapshot{}
		}
		body = page.View(m.theme, w, availH, snap, m.history)
	}

	if sepH > 0 {
		return infoBar + "\n" + tabBar + "\n" + normalizeBlockHeight(body, w, availH) + "\n" + m.renderFooterRule(w) + "\n" + keyBar
	}
	return infoBar + "\n" + tabBar + "\n" + normalizeBlockHeight(body, w, availH) + "\n" + keyBar
}

func (m *RootModel) infoHeaderOpts() bt.InfoHeaderOpts {
	ctxName := m.clusterContext
	ver := ""
	metricsSrc := m.metricsName
	metricsOK := m.metricsHealthy

	if m.snap != nil {
		if ctxName == "" {
			ctxName = m.snap.Cluster.Context
		}
		ver = m.snap.Cluster.KubernetesVersion
		if m.snap.Cluster.MetricsSource != "" {
			metricsSrc = m.snap.Cluster.MetricsSource
		}
		if m.snap.Cluster.Ready && metricsSrc != "" && metricsSrc != "none" {
			metricsOK = true
		}
	}
	if m.metricsRetrying {
		metricsSrc = "metrics-server (retrying)"
		metricsOK = false
	} else if m.metricsUnavailable {
		metricsSrc = "unavailable (none)"
		metricsOK = false
	} else if metricsSrc == "" {
		metricsSrc = "not connected"
		metricsOK = false
	}

	badge := ""
	badgeLvl := bt.ToastInfo
	if m.demoMode {
		badge = "● DEMO"
		badgeLvl = bt.ToastSuccess
	} else if m.apiState == health.APIDisconnected {
		badge = "✕ API OFFLINE"
		badgeLvl = bt.ToastError
	} else if m.apiState == health.APIUnhealthy {
		badge = "▲ API RETRY"
		badgeLvl = bt.ToastWarning
	} else if m.snap != nil {
		badge = "● LIVE"
		badgeLvl = bt.ToastSuccess
	}

	return bt.InfoHeaderOpts{
		Context:    format.Truncate(ctxName, 24),
		K8sVersion: ver,
		User:       format.Truncate(m.clusterUser, 18),
		Namespace:  format.Truncate(m.namespace, 16),
		Metrics:    metricsSrc,
		MetricsOK:  metricsOK,
		Badge:      badge,
		BadgeLevel: badgeLvl,
		AppVersion: buildinfo.Version,
	}
}

func (m *RootModel) renderRightNote() string {
	anim := "on"
	if !m.animations || m.theme.Monochrome {
		anim = "off"
	}
	return fmt.Sprintf("%s · anim:%s", m.theme.Name, anim)
}

func (m *RootModel) keyHints() []bt.KeyHint {
	if m.toastShown {
		if m.escQuitPending {
			return []bt.KeyHint{
				{Key: "esc", Label: "quit"},
				{Key: "any key", Label: "cancel"},
			}
		}
		if m.metricsRetrying {
			return []bt.KeyHint{
				{Key: "esc/↵", Label: "use none"},
				{Key: "q", Label: "quit"},
			}
		}
		if m.apiState != health.APIHealthy {
			return []bt.KeyHint{
				{Key: "R", Label: "retry"},
				{Key: "esc", Label: "dismiss"},
				{Key: "q", Label: "quit"},
			}
		}
		if m.toast.IsBlocking() {
			return []bt.KeyHint{
				{Key: "esc/↵", Label: "dismiss"},
				{Key: "q", Label: "quit"},
			}
		}
		return []bt.KeyHint{
			{Key: "any key", Label: "dismiss"},
			{Key: "q", Label: "quit"},
		}
	}
	if m.showStartupToast() {
		if m.snap != nil && m.prefill > 0 && !m.prefillDone {
			return []bt.KeyHint{
				{Key: "↵/esc", Label: "open now"},
				{Key: "q", Label: "quit"},
			}
		}
		return []bt.KeyHint{
			{Key: "q", Label: "quit"},
		}
	}
	if m.helpOpen {
		return []bt.KeyHint{
			{Key: "?/esc", Label: "close"},
			{Key: "q", Label: "quit"},
		}
	}
	if m.nsPicker != nil {
		return []bt.KeyHint{
			{Key: "type", Label: "filter"},
			{Key: "↑/↓", Label: "select"},
			{Key: "↵", Label: "apply"},
			{Key: "esc", Label: "cancel"},
		}
	}
	if m.inspector != nil {
		hints := append([]bt.KeyHint(nil), m.inspector.KeyHints()...)
		if !m.inspector.IsEditing() {
			hints = append(hints, bt.KeyHint{Key: "q", Label: "quit"})
		}
		return hints
	}
	if m.breakdown != nil {
		hints := append([]bt.KeyHint(nil), m.breakdown.KeyHints()...)
		hints = append(hints, bt.KeyHint{Key: "q", Label: "quit"})
		return hints
	}
	var hints []bt.KeyHint
	if page := m.activePage(); page != nil {
		hints = append(hints, page.KeyHints()...)
	}
	hints = append(hints,
		bt.KeyHint{Key: "1-8", Label: "tab"},
		bt.KeyHint{Key: "N", Label: "ns"},
		bt.KeyHint{Key: "?", Label: "help"},
		bt.KeyHint{Key: "q", Label: "quit"},
	)
	return hints
}

func normalizeBlockHeight(block string, w, h int) string {
	lines := strings.Split(block, "\n")
	if block == "" {
		lines = nil
	}
	out := make([]string, h)
	for i := 0; i < h; i++ {
		if i < len(lines) {
			out[i] = bt.FitLine(lines[i], w)
		} else {
			out[i] = strings.Repeat(" ", w)
		}
	}
	return strings.Join(out, "\n")
}
