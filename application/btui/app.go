package btui

import (
	"context"
	"fmt"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/vladimirvivien/ktop/application"
	apprt "github.com/vladimirvivien/ktop/application/runtime"
	"github.com/vladimirvivien/ktop/internal/history"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	itheme "github.com/vladimirvivien/ktop/internal/theme"
	"github.com/vladimirvivien/ktop/k8s"
	"github.com/vladimirvivien/ktop/metrics"
	"github.com/vladimirvivien/ktop/ui/bt"
)

// Options configures the Bubble Tea v2 interactive TUI runner.
type Options struct {
	Theme          string
	ColorMode      string
	InitialPage    string
	OverviewMode   string
	Namespace      string
	Prefill        time.Duration
	Animations     bool
	DemoMode       bool
	PollInterval   time.Duration
	WarmupTimeout  time.Duration
	ShowAllColumns bool
	NodeColumns    []string
	PodColumns     []string
	NodeSortCol    string
	NodeSortAsc    bool
	PodSortCol     string
	PodSortAsc     bool
}

// App implements application.Runner for the Bubble Tea v2 interactive TUI.
type App struct {
	k8sC          *k8s.Client
	metricsSource metrics.MetricsSource
	opts          Options

	mu     sync.Mutex
	cancel context.CancelFunc
	prog   *tea.Program
	live   *apprt.LiveRuntime
}

var _ application.Runner = (*App)(nil)

// NewRunner validates authorization and constructs a Bubble Tea v2 TUI runner.
func NewRunner(ctx context.Context, k8sC *k8s.Client, metricsSource metrics.MetricsSource, opts Options) (*App, error) {
	if !opts.DemoMode && k8sC == nil {
		return nil, fmt.Errorf("kubernetes client cannot be nil outside --demo mode")
	}
	if !opts.DemoMode {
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
	if opts.ColorMode == "" {
		opts.ColorMode = string(itheme.ColorModeAuto)
	}
	return &App{
		k8sC:          k8sC,
		metricsSource: metricsSource,
		opts:          opts,
	}, nil
}

// Run launches the Bubble Tea v2 program and streams live (or demo) snapshots into it.
func (a *App) Run(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		hist           *history.Store
		demoGen        *DemoGenerator
		initialSnap    *snapshot.Snapshot
		live           *apprt.LiveRuntime
		yamlFn         YAMLResolver
		logStarter     LogStreamStarter
		reconnectFn    func()
		clusterContext string
		clusterUser    string
		metricsHealthy bool
	)

	if a.opts.DemoMode {
		hist = history.NewStore(history.DefaultMaxSamples)
		demoGen, initialSnap = NewDemoGenerator(hist)
		clusterContext = "demo-cluster"
		clusterUser = "demo-admin"
		metricsHealthy = true
	} else {
		var err error
		live, err = apprt.NewLiveRuntime(a.k8sC, a.metricsSource, apprt.LiveOptions{
			PollInterval:      a.opts.PollInterval,
			WarmupTimeout:     a.opts.WarmupTimeout,
			SkipMetricsWarmup: a.opts.Prefill <= 0,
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
				a.send(MetricsHealthMsg{
					Healthy:    ev.Healthy,
					Transition: ev.Transition,
					Info:       ev.Info,
				})
			},
		})
		if err != nil {
			return err
		}
		hist = live.History()
		reconnectFn = live.TryReconnect
		yamlFn = a.resolveObjectYAML
		if a.k8sC != nil {
			ctrl := a.k8sC.Controller()
			logStarter = func(streamCtx context.Context, streamID int, namespace, podName, container string, send func(tea.Msg)) *k8s.LogStreamer {
				mergedCtx, cancel := context.WithCancel(streamCtx)
				go func() {
					select {
					case <-runCtx.Done():
						cancel()
					case <-mergedCtx.Done():
					}
				}()
				return StartBatchedLogStream(mergedCtx, ctrl.GetPodLogs, streamID, namespace, podName, container, send)
			}
			clusterContext = a.k8sC.ClusterName()
			clusterUser = a.k8sC.Username()
		}
		if a.metricsSource != nil {
			metricsHealthy = a.metricsSource.IsHealthy()
		}
	}

	model := NewRootModel(RootConfig{
		ThemePreset:    bt.ThemeName(a.opts.Theme),
		ColorMode:      itheme.ColorMode(a.opts.ColorMode),
		InitialPage:    a.opts.InitialPage,
		OverviewMode:   a.opts.OverviewMode,
		ClusterContext: clusterContext,
		ClusterUser:    clusterUser,
		Namespace:      a.opts.Namespace,
		MetricsHealthy: metricsHealthy,
		Prefill:        a.opts.Prefill,
		Animations:     a.opts.Animations,
		DemoMode:       a.opts.DemoMode,
		ShowAllColumns: a.opts.ShowAllColumns,
		NodeColumns:    a.opts.NodeColumns,
		PodColumns:     a.opts.PodColumns,
		NodeSortCol:    a.opts.NodeSortCol,
		NodeSortAsc:    a.opts.NodeSortAsc,
		PodSortCol:     a.opts.PodSortCol,
		PodSortAsc:     a.opts.PodSortAsc,
		History:        hist,
		InitialSnap:    initialSnap,
		YAML:           yamlFn,
		LogStarter:     logStarter,
		LogSend:        a.send,
		OnReconnect:    reconnectFn,
	})

	prog := tea.NewProgram(model, tea.WithContext(runCtx))

	a.mu.Lock()
	a.cancel = cancel
	a.prog = prog
	a.live = live
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.cancel = nil
		a.prog = nil
		a.live = nil
		a.mu.Unlock()
	}()

	if a.opts.DemoMode {
		go a.runDemoLoop(runCtx, prog, demoGen)
	} else {
		go func() {
			_ = live.Run(runCtx)
		}()
	}

	_, err := prog.Run()
	if live != nil {
		live.Stop()
	}
	return err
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
	if a.k8sC == nil {
		return "", fmt.Errorf("kubernetes client unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ctrl := a.k8sC.Controller()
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
