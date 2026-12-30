package btui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/vladimirvivien/ktop/application"
	apprt "github.com/vladimirvivien/ktop/application/runtime"
	"github.com/vladimirvivien/ktop/health"
	"github.com/vladimirvivien/ktop/internal/history"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	itheme "github.com/vladimirvivien/ktop/internal/theme"
	"github.com/vladimirvivien/ktop/k8s"
	"github.com/vladimirvivien/ktop/metrics"
	"github.com/vladimirvivien/ktop/ui/bt"
)

// ConnectResult holds the Kubernetes client and metrics backend produced by a
// deferred startup connection.
type ConnectResult struct {
	Client             *k8s.Client
	MetricsSource      metrics.MetricsSource
	MetricsSourceName  string
	MetricsFallbackMsg string
	Cleanup            func()
}

// ConnectHooks delivers live startup feedback into the centered startup/retry
// toast and allows the user to skip metrics-server startup retries early.
type ConnectHooks struct {
	OnStatus       func(text string)
	OnMetricsRetry func(source string, attempt, maxRetries int, delay time.Duration)
	SkipMetrics    <-chan struct{}
}

// ConnectFunc establishes the Kubernetes client and metrics source asynchronously
// so the interactive TUI can render immediately even when the API server is offline.
type ConnectFunc func(ctx context.Context, hooks ConnectHooks) (*ConnectResult, error)

// Options configures the Bubble Tea v2 interactive TUI runner.
type Options struct {
	Theme              string
	ColorMode          string
	InitialPage        string
	OverviewMode       string
	MetricsSource      string
	Namespace          string
	InitialContext     string
	InitialUser        string
	Prefill            time.Duration
	Animations         bool
	DemoMode           bool
	Connector          ConnectFunc
	MaxStartupRetries  int           // defaults to health.DefaultMaxRetries (5)
	StartupBaseBackoff time.Duration // defaults to health.DefaultBaseBackoff (2s: 2s, 4s, 8s, 16s, 32s)
	PollInterval       time.Duration
	WarmupTimeout      time.Duration
	ShowAllColumns     bool
	NodeColumns        []string
	PodColumns         []string
	NodeSortCol        string
	NodeSortAsc        bool
	PodSortCol         string
	PodSortAsc         bool
}

// App implements application.Runner for the Bubble Tea v2 interactive TUI.
type App struct {
	opts Options

	mu                  sync.Mutex
	runCtx              context.Context
	k8sC                *k8s.Client
	metricsSource       metrics.MetricsSource
	metricsReconnecting bool
	cleanup             func()
	cancel              context.CancelFunc
	prog                *tea.Program
	live                *apprt.LiveRuntime
	retryCh             chan struct{}
	skipMetricsCh       chan struct{}
}

var _ application.Runner = (*App)(nil)

// NewRunner validates authorization (when given a live client synchronously) and
// constructs a Bubble Tea v2 TUI runner.
func NewRunner(ctx context.Context, k8sC *k8s.Client, metricsSource metrics.MetricsSource, opts Options) (*App, error) {
	if !opts.DemoMode && opts.Connector == nil && k8sC == nil {
		return nil, fmt.Errorf("kubernetes client cannot be nil outside --demo mode")
	}
	if !opts.DemoMode && k8sC != nil {
		if err := k8sC.AssertCoreAuthz(ctx); err != nil {
			return nil, fmt.Errorf("ktop: %w", err)
		}
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = apprt.DefaultPollInterval
	}
	if opts.WarmupTimeout <= 0 {
		opts.WarmupTimeout = apprt.DefaultWarmupTimeout
	}
	if opts.MaxStartupRetries <= 0 {
		opts.MaxStartupRetries = health.DefaultMaxRetries
	}
	if opts.StartupBaseBackoff <= 0 {
		opts.StartupBaseBackoff = health.DefaultBaseBackoff
	}
	if opts.ColorMode == "" {
		opts.ColorMode = string(itheme.ColorModeAuto)
	}
	return &App{
		k8sC:          k8sC,
		metricsSource: metricsSource,
		opts:          opts,
		retryCh:       make(chan struct{}, 1),
		skipMetricsCh: make(chan struct{}, 1),
	}, nil
}

// Run launches the Bubble Tea v2 program and streams live (or demo) snapshots into it.
func (a *App) Run(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	hist := history.NewStore(history.DefaultMaxSamples)

	var (
		demoGen        *DemoGenerator
		initialSnap    *snapshot.Snapshot
		live           *apprt.LiveRuntime
		yamlFn         YAMLResolver
		logStarter     LogStreamStarter
		reconnectFn    func()
		clusterContext = a.opts.InitialContext
		clusterUser    = a.opts.InitialUser
		metricsHealthy bool
	)

	if a.opts.DemoMode {
		demoGen, initialSnap = NewDemoGenerator(hist)
		clusterContext = "demo-cluster"
		clusterUser = "demo-admin"
		metricsHealthy = true
	} else {
		yamlFn = a.resolveObjectYAML
		logStarter = func(streamCtx context.Context, streamID int, namespace, podName, container string, send func(tea.Msg)) *k8s.LogStreamer {
			a.mu.Lock()
			client := a.k8sC
			a.mu.Unlock()
			if client == nil {
				send(LogBatchMsg{StreamID: streamID, Err: fmt.Errorf("kubernetes client unavailable")})
				return nil
			}
			ctrl := client.Controller()
			mergedCtx, mergedCancel := context.WithCancel(streamCtx)
			go func() {
				select {
				case <-runCtx.Done():
					mergedCancel()
				case <-mergedCtx.Done():
				}
			}()
			return StartBatchedLogStream(mergedCtx, ctrl.GetPodLogs, streamID, namespace, podName, container, send)
		}
		reconnectFn = a.triggerReconnect

		if a.k8sC != nil {
			var err error
			live, err = a.newLiveRuntime(a.k8sC, a.metricsSource, hist)
			if err != nil {
				return err
			}
			if a.k8sC.ClusterName() != "" {
				clusterContext = a.k8sC.ClusterName()
			}
			if a.k8sC.Username() != "" {
				clusterUser = a.k8sC.Username()
			}
			if a.metricsSource != nil {
				metricsHealthy = a.metricsSource.IsHealthy()
			}
		}
	}

	model := NewRootModel(RootConfig{
		ThemePreset:        bt.ThemeName(a.opts.Theme),
		ColorMode:          itheme.ColorMode(a.opts.ColorMode),
		InitialPage:        a.opts.InitialPage,
		OverviewMode:       a.opts.OverviewMode,
		MetricsSource:      a.opts.MetricsSource,
		ClusterContext:     clusterContext,
		ClusterUser:        clusterUser,
		Namespace:          a.opts.Namespace,
		MetricsHealthy:     metricsHealthy,
		Prefill:            a.opts.Prefill,
		Animations:         a.opts.Animations,
		DemoMode:           a.opts.DemoMode,
		ShowAllColumns:     a.opts.ShowAllColumns,
		NodeColumns:        a.opts.NodeColumns,
		PodColumns:         a.opts.PodColumns,
		NodeSortCol:        a.opts.NodeSortCol,
		NodeSortAsc:        a.opts.NodeSortAsc,
		PodSortCol:         a.opts.PodSortCol,
		PodSortAsc:         a.opts.PodSortAsc,
		History:            hist,
		InitialSnap:        initialSnap,
		YAML:               yamlFn,
		LogStarter:         logStarter,
		LogSend:            a.send,
		OnReconnect:        reconnectFn,
		OnSkipMetricsRetry: a.triggerSkipMetricsRetry,
	})

	prog := tea.NewProgram(model, tea.WithContext(runCtx))

	a.mu.Lock()
	a.runCtx = runCtx
	a.cancel = cancel
	a.prog = prog
	a.live = live
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		activeLive := a.live
		cleanup := a.cleanup
		a.runCtx = nil
		a.cancel = nil
		a.prog = nil
		a.live = nil
		a.cleanup = nil
		a.mu.Unlock()
		if activeLive != nil {
			activeLive.Stop()
		}
		if cleanup != nil {
			cleanup()
		}
	}()

	if a.opts.DemoMode {
		go a.runDemoLoop(runCtx, prog, demoGen)
	} else if live != nil {
		go func() {
			_ = live.Run(runCtx)
		}()
	} else if a.opts.Connector != nil {
		go a.runDeferredConnect(runCtx, hist)
	}

	_, err := prog.Run()
	return err
}

func (a *App) newLiveRuntime(client *k8s.Client, metricsSource metrics.MetricsSource, hist *history.Store) (*apprt.LiveRuntime, error) {
	return apprt.NewLiveRuntime(client, metricsSource, apprt.LiveOptions{
		PollInterval:      a.opts.PollInterval,
		WarmupTimeout:     a.opts.WarmupTimeout,
		SkipMetricsWarmup: a.opts.Prefill <= 0,
		History:           hist,
		OnSnapshot: func(snap *snapshot.Snapshot) {
			a.send(SnapshotMsg{Snapshot: snap})
		},
		OnStatus: func(ev apprt.StatusEvent) {
			a.send(StatusMsg{Text: ev.Text, Err: ev.Err})
		},
		OnAPIHealth: func(ev apprt.APIHealthEvent) {
			a.send(APIHealthMsg{State: ev.State, Message: ev.Message})
		},
		OnMetricsHealth: func(ev apprt.MetricsHealthEvent) {
			if ev.Transition == apprt.MetricsTransitionDisconnected && strings.EqualFold(ev.Info.Type, "metrics-server") {
				a.startMetricsServerReconnect()
				return
			}
			a.send(MetricsHealthMsg{
				Healthy:    ev.Healthy,
				Transition: ev.Transition,
				Info:       ev.Info,
			})
		},
	})
}

func (a *App) startMetricsServerReconnect() {
	a.mu.Lock()
	if a.metricsReconnecting || a.runCtx == nil || a.k8sC == nil {
		a.mu.Unlock()
		return
	}
	a.metricsReconnecting = true
	ctx := a.runCtx
	client := a.k8sC
	live := a.live
	a.mu.Unlock()

	// Drain any stale skip token from startup.
	select {
	case <-a.skipMetricsCh:
	default:
	}

	go a.runMetricsServerReconnect(ctx, client, live, 3, health.DefaultBaseBackoff)
}

func (a *App) runMetricsServerReconnect(
	ctx context.Context,
	client *k8s.Client,
	live *apprt.LiveRuntime,
	maxRetries int,
	baseBackoff time.Duration,
) {
	defer func() {
		a.mu.Lock()
		a.metricsReconnecting = false
		a.mu.Unlock()
	}()

	if maxRetries <= 0 {
		maxRetries = 3
	}
	if baseBackoff <= 0 {
		baseBackoff = health.DefaultBaseBackoff
	}

	skipped := false
	for retry := 1; retry <= maxRetries; retry++ {
		if ctx.Err() != nil {
			return
		}
		delay := health.BackoffForAttempt(baseBackoff, retry)
		a.send(MetricsRetryMsg{
			Source:     "metrics-server",
			Attempt:    retry,
			MaxRetries: maxRetries,
			Delay:      delay,
		})
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-a.skipMetricsCh:
			timer.Stop()
			skipped = true
		case <-timer.C:
		}
		if skipped {
			break
		}
		if client != nil && client.ProbeMetricsAvailable(ctx) == nil {
			a.send(MetricsHealthMsg{
				Healthy:    true,
				Transition: apprt.MetricsTransitionConnected,
				Info:       metrics.SourceInfo{Type: "metrics-server"},
			})
			if live != nil {
				live.TriggerRefresh()
			}
			return
		}
	}

	// Retries exhausted or user dismissed modal -> switch live runtime to metrics=none.
	a.mu.Lock()
	a.metricsSource = nil
	a.mu.Unlock()
	if live != nil {
		live.SetMetricsSource(nil)
	}
	a.send(MetricsFallbackMsg{
		Source:  "metrics-server",
		Message: "metrics-server unavailable — switched to metrics=none (showing requests)",
		Silent:  skipped,
	})
}

func (a *App) triggerReconnect() {
	a.mu.Lock()
	live := a.live
	a.mu.Unlock()
	if live != nil {
		live.TryReconnect()
		return
	}
	select {
	case a.retryCh <- struct{}{}:
	default:
	}
}

func (a *App) triggerSkipMetricsRetry() {
	select {
	case a.skipMetricsCh <- struct{}{}:
	default:
	}
}

func (a *App) runDeferredConnect(ctx context.Context, hist *history.Store) {
	maxRetries := a.opts.MaxStartupRetries
	if maxRetries <= 0 {
		maxRetries = health.DefaultMaxRetries
	}
	baseBackoff := a.opts.StartupBaseBackoff
	if baseBackoff <= 0 {
		baseBackoff = health.DefaultBaseBackoff
	}
	hadFailure := false

	hooks := ConnectHooks{
		OnStatus: func(text string) {
			a.send(StatusMsg{Text: text})
		},
		OnMetricsRetry: func(source string, attempt, maxRetries int, delay time.Duration) {
			a.send(MetricsRetryMsg{
				Source:     source,
				Attempt:    attempt,
				MaxRetries: maxRetries,
				Delay:      delay,
			})
		},
		SkipMetrics: a.skipMetricsCh,
	}

	for {
		// Initial attempt (0) plus maxRetries automatic retries with exponential
		// backoff (2s, 4s, 8s, 16s, 32s), matching health.APIHealthTracker.
		for attempt := 0; attempt <= maxRetries; attempt++ {
			if ctx.Err() != nil {
				return
			}

			res, err := a.opts.Connector(ctx, hooks)
			if err == nil && res != nil && res.Client != nil {
				if authErr := res.Client.AssertCoreAuthz(ctx); authErr != nil {
					if res.Cleanup != nil {
						res.Cleanup()
					}
					hadFailure = true
					a.send(APIHealthMsg{
						State:   health.APIDisconnected,
						Message: trimConnectError(authErr),
					})
					break
				}

				live, liveErr := a.newLiveRuntime(res.Client, res.MetricsSource, hist)
				if liveErr != nil {
					if res.Cleanup != nil {
						res.Cleanup()
					}
					hadFailure = true
					a.send(APIHealthMsg{
						State:   health.APIDisconnected,
						Message: trimConnectError(liveErr),
					})
					break
				}

				metricsOK := res.MetricsSource != nil && res.MetricsSource.IsHealthy()
				srcName := res.MetricsSourceName
				if srcName == "" {
					if res.MetricsSource != nil {
						srcName = res.MetricsSource.GetSourceInfo().Type
					} else {
						srcName = "none"
					}
				}
				a.mu.Lock()
				a.k8sC = res.Client
				a.metricsSource = res.MetricsSource
				a.live = live
				a.cleanup = res.Cleanup
				a.mu.Unlock()

				a.send(ClusterConnectedMsg{
					Context:        res.Client.ClusterName(),
					User:           res.Client.Username(),
					MetricsSource:  srcName,
					MetricsHealthy: metricsOK,
				})
				if res.MetricsFallbackMsg != "" {
					a.send(MetricsFallbackMsg{
						Source:  "metrics-server",
						Message: res.MetricsFallbackMsg,
					})
				} else if hadFailure {
					a.send(APIHealthMsg{
						State:   health.APIHealthy,
						Message: "Connected to Kubernetes API",
					})
				}
				_ = live.Run(ctx)
				return
			}

			if ctx.Err() != nil {
				return
			}
			hadFailure = true

			if attempt < maxRetries {
				retryNum := attempt + 1
				delay := health.BackoffForAttempt(baseBackoff, retryNum)
				a.send(APIHealthMsg{
					State:   health.APIUnhealthy,
					Message: fmt.Sprintf("Waiting for Kubernetes API · retry %d/%d in %s", retryNum, maxRetries, delay),
				})
				timer := time.NewTimer(delay)
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-a.retryCh:
					timer.Stop()
				case <-timer.C:
				}
				continue
			}

			errMsg := "Kubernetes API server unreachable"
			if err != nil {
				errMsg = trimConnectError(err)
			}
			a.send(APIHealthMsg{
				State:   health.APIDisconnected,
				Message: errMsg,
			})
		}

		// Exhausted automatic retries (or failed authz): wait for manual 'R' retry or exit.
		select {
		case <-ctx.Done():
			return
		case <-a.retryCh:
			a.send(APIHealthMsg{
				State:   health.APIUnhealthy,
				Message: "Retrying Kubernetes API connection...",
			})
		}
	}
}

func trimConnectError(err error) string {
	if err == nil {
		return "Kubernetes API unreachable"
	}
	msg := strings.TrimSpace(err.Error())
	msg = strings.TrimPrefix(msg, "ktop: ")
	if len(msg) > 96 {
		msg = msg[:95] + "…"
	}
	return msg
}

// Stop cancels the running Bubble Tea program and live runtime.
func (a *App) Stop() error {
	a.mu.Lock()
	cancel := a.cancel
	prog := a.prog
	live := a.live
	a.mu.Unlock()
	if live != nil {
		live.Stop()
	}
	if cancel != nil {
		cancel()
	}
	if prog != nil {
		prog.Quit()
	}
	return nil
}

func (a *App) send(msg tea.Msg) {
	a.mu.Lock()
	prog := a.prog
	a.mu.Unlock()
	if prog != nil {
		prog.Send(msg)
	}
}

func (a *App) runDemoLoop(ctx context.Context, prog *tea.Program, gen *DemoGenerator) {
	ticker := time.NewTicker(1500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			prog.Send(SnapshotMsg{Snapshot: gen.NextSnapshot(now)})
		}
	}
}

func (a *App) resolveObjectYAML(kind, namespace, name string) (string, error) {
	a.mu.Lock()
	client := a.k8sC
	a.mu.Unlock()
	if client == nil {
		return "", fmt.Errorf("kubernetes client unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ctrl := client.Controller()
	switch kind {
	case "Node":
		node, err := ctrl.GetNode(ctx, name)
		if err != nil {
			return "", err
		}
		return k8s.FormatObjectYAML(node)
	case "Pod":
		pod, err := ctrl.GetPod(ctx, namespace, name)
		if err != nil {
			return "", err
		}
		return k8s.FormatObjectYAML(pod)
	case "Deployment":
		dep, err := ctrl.GetDeployment(ctx, namespace, name)
		if err != nil {
			return "", err
		}
		return k8s.FormatObjectYAML(dep)
	case "StatefulSet":
		sts, err := ctrl.GetStatefulSet(ctx, namespace, name)
		if err != nil {
			return "", err
		}
		return k8s.FormatObjectYAML(sts)
	case "DaemonSet":
		ds, err := ctrl.GetDaemonSet(ctx, namespace, name)
		if err != nil {
			return "", err
		}
		return k8s.FormatObjectYAML(ds)
	case "Job":
		job, err := ctrl.GetJob(ctx, namespace, name)
		if err != nil {
			return "", err
		}
		return k8s.FormatObjectYAML(job)
	case "PersistentVolumeClaim":
		pvc, err := ctrl.GetPVC(ctx, namespace, name)
		if err != nil {
			return "", err
		}
		return k8s.FormatObjectYAML(pvc)
	case "PersistentVolume":
		pv, err := ctrl.GetPV(ctx, name)
		if err != nil {
			return "", err
		}
		return k8s.FormatObjectYAML(pv)
	case "Service":
		svc, err := ctrl.GetService(ctx, namespace, name)
		if err != nil {
			return "", err
		}
		return k8s.FormatObjectYAML(svc)
	case "Ingress":
		ing, err := ctrl.GetIngress(ctx, namespace, name)
		if err != nil {
			return "", err
		}
		return k8s.FormatObjectYAML(ing)
	case "Event":
		ev, err := ctrl.GetEvent(ctx, namespace, name)
		if err != nil {
			return "", err
		}
		return k8s.FormatObjectYAML(ev)
	case "ResourceSlice":
		rs, err := ctrl.GetResourceSlice(ctx, name)
		if err != nil {
			return "", err
		}
		return k8s.FormatObjectYAML(rs)
	case "ResourceClaim":
		rc, err := ctrl.GetResourceClaim(ctx, namespace, name)
		if err != nil {
			return "", err
		}
		return k8s.FormatObjectYAML(rc)
	default:
		return "", fmt.Errorf("YAML lookup not wired for %s", kind)
	}
}
