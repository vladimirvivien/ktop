package runtime

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/vladimirvivien/ktop/collector"
	"github.com/vladimirvivien/ktop/health"
	"github.com/vladimirvivien/ktop/internal/history"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	"github.com/vladimirvivien/ktop/k8s"
	"github.com/vladimirvivien/ktop/metrics"
)

const (
	DefaultPollInterval  = 2 * time.Second
	DefaultWarmupTimeout = 20 * time.Second
)

// StatusEvent carries startup progress or transient capture errors.
type StatusEvent struct {
	Text string
	Err  error
}

// APIHealthEvent reports a Kubernetes API connectivity transition.
type APIHealthEvent struct {
	State   health.APIState
	Message string
}

// MetricsHealthEvent reports a debounced metrics backend health update.
type MetricsHealthEvent struct {
	Healthy    bool
	Transition MetricsHealthTransition
	Info       metrics.SourceInfo
}

// LiveOptions configures a renderer-agnostic LiveRuntime session.
type LiveOptions struct {
	Provider          collector.SnapshotProvider
	PollInterval      time.Duration
	WarmupTimeout     time.Duration
	SkipMetricsWarmup bool
	History           *history.Store
	HistoryMaxSamples int

	OnSnapshot      func(*snapshot.Snapshot)
	OnStatus        func(StatusEvent)
	OnAPIHealth     func(APIHealthEvent)
	OnMetricsHealth func(MetricsHealthEvent)
}

// LiveRuntime bridges Kubernetes informers, snapshot capture, rolling history,
// API health tracking, and debounced metrics health monitoring into any UI runner.
type LiveRuntime struct {
	k8sC          *k8s.Client
	metricsSource metrics.MetricsSource
	provider      collector.SnapshotProvider
	opts          LiveOptions

	history   *history.Store
	apiHealth *health.APIHealthTracker
	debouncer *MetricsHealthDebouncer
	refreshCh chan struct{}

	mu     sync.Mutex
	cancel context.CancelFunc
}

// NewLiveRuntime creates a LiveRuntime wired to k8sC, metricsSource, and optional
// SnapshotProvider override (primarily for testing).
func NewLiveRuntime(k8sC *k8s.Client, metricsSource metrics.MetricsSource, opts LiveOptions) (*LiveRuntime, error) {
	if opts.Provider == nil && k8sC == nil {
		return nil, errors.New("kubernetes client or snapshot provider is required")
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = DefaultPollInterval
	}
	if opts.WarmupTimeout <= 0 {
		opts.WarmupTimeout = DefaultWarmupTimeout
	}

	provider := opts.Provider
	if provider == nil {
		k8sProv := collector.NewK8sSnapshotProvider(k8sC, metricsSource, opts.WarmupTimeout)
		k8sProv.SetSkipMetricsWarmup(opts.SkipMetricsWarmup)
		provider = k8sProv
	}

	initialMetricsHealthy := false
	if metricsSource != nil {
		initialMetricsHealthy = metricsSource.IsHealthy()
	}

	hist := opts.History
	if hist == nil {
		hist = history.NewStore(opts.HistoryMaxSamples)
	}

	r := &LiveRuntime{
		k8sC:          k8sC,
		metricsSource: metricsSource,
		provider:      provider,
		opts:          opts,
		history:       hist,
		debouncer:     NewMetricsHealthDebouncer(initialMetricsHealthy),
		refreshCh:     make(chan struct{}, 1),
	}

	r.apiHealth = health.NewAPIHealthTracker(func(state health.APIState, msg string) {
		if r.opts.OnAPIHealth != nil {
			r.opts.OnAPIHealth(APIHealthEvent{State: state, Message: msg})
		}
	})
	r.apiHealth.SetOnHealthy(func() {
		r.TriggerRefresh()
	})
	r.apiHealth.SetOnDisconnected(func() {
		r.TriggerRefresh()
	})

	if k8sC != nil {
		k8sC.Controller().SetHealthTracker(r.apiHealth)
	}

	return r, nil
}

// History returns the thread-safe rolling telemetry history store fed by snapshots.
func (r *LiveRuntime) History() *history.Store {
	return r.history
}

// APIHealthTracker returns the underlying Kubernetes API health tracker.
func (r *LiveRuntime) APIHealthTracker() *health.APIHealthTracker {
	return r.apiHealth
}

// APIState returns the current Kubernetes API connectivity state.
func (r *LiveRuntime) APIState() health.APIState {
	if r.apiHealth == nil {
		return health.APIHealthy
	}
	return r.apiHealth.GetState()
}

// IsAPIHealthy reports whether the Kubernetes API connection is healthy.
func (r *LiveRuntime) IsAPIHealthy() bool {
	return r == nil || r.apiHealth == nil || r.apiHealth.IsHealthy()
}

// IsAPIDisconnected reports whether the Kubernetes API connection has exhausted retries.
func (r *LiveRuntime) IsAPIDisconnected() bool {
	return r != nil && r.apiHealth != nil && r.apiHealth.IsDisconnected()
}

// TryReconnect triggers an asynchronous API reconnect check off the caller's goroutine.
func (r *LiveRuntime) TryReconnect() {
	if r == nil || r.apiHealth == nil {
		return
	}
	go r.apiHealth.TryReconnect()
}

// TriggerRefresh requests an immediate snapshot capture on the live loop.
func (r *LiveRuntime) TriggerRefresh() {
	select {
	case r.refreshCh <- struct{}{}:
	default:
	}
}

// SetMetricsSource atomically replaces (or disables when nil) the live
// metrics backend and triggers an immediate snapshot refresh.
func (r *LiveRuntime) SetMetricsSource(src metrics.MetricsSource) {
	r.mu.Lock()
	old := r.metricsSource
	r.metricsSource = src
	r.mu.Unlock()

	if old != nil {
		old.SetHealthCallback(nil)
	}
	if src != nil {
		src.SetHealthCallback(r.metricsHealthCallback)
	}
	if setter, ok := r.provider.(interface{ SetMetricsSource(metrics.MetricsSource) }); ok {
		setter.SetMetricsSource(src)
	}
	r.TriggerRefresh()
}

func (r *LiveRuntime) metricsHealthCallback(healthy bool, info metrics.SourceInfo) {
	transition := r.debouncer.Update(healthy, r.IsAPIHealthy())
	if r.opts.OnMetricsHealth != nil {
		r.opts.OnMetricsHealth(MetricsHealthEvent{
			Healthy:    healthy,
			Transition: transition,
			Info:       info,
		})
	}
}

// Stop cancels an active Run loop.
func (r *LiveRuntime) Stop() {
	r.mu.Lock()
	cancel := r.cancel
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Run starts informers/warmup and streams snapshots until ctx is cancelled or Stop is called.
func (r *LiveRuntime) Run(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	runCtx, cancel := context.WithCancel(ctx)
	r.mu.Lock()
	r.cancel = cancel
	r.mu.Unlock()
	defer func() {
		cancel()
		r.mu.Lock()
		r.cancel = nil
		r.mu.Unlock()
	}()

	r.mu.Lock()
	src := r.metricsSource
	r.mu.Unlock()
	if src != nil {
		src.SetHealthCallback(r.metricsHealthCallback)
		defer func() {
			r.mu.Lock()
			cur := r.metricsSource
			r.mu.Unlock()
			if cur != nil {
				cur.SetHealthCallback(nil)
			}
		}()
	}

	if src != nil {
		if info := src.GetSourceInfo(); info.Type != "" {
			r.emitStatus(fmt.Sprintf("Syncing cluster & connecting %s...", info.Type), nil)
		} else {
			r.emitStatus("Syncing cluster & connecting metrics...", nil)
		}
	} else {
		r.emitStatus("Syncing Kubernetes informers...", nil)
	}

	// Bind informer watchers to the long-lived runCtx so they keep watching live
	// cluster changes for the entire session, while still bounding initial readiness
	// to WarmupTimeout.
	if lp, ok := r.provider.(interface{ SetLifecycleContext(context.Context) }); ok {
		lp.SetLifecycleContext(runCtx)
	}
	readyCtx, readyCancel := context.WithTimeout(runCtx, r.opts.WarmupTimeout)
	err := r.provider.WaitReady(readyCtx)
	readyCancel()
	if err != nil {
		if runCtx.Err() != nil {
			return nil
		}
		r.emitStatus("", fmt.Errorf("runtime warmup failed: %w", err))
		return err
	}

	if r.k8sC != nil {
		r.k8sC.Controller().StartBackgroundMonitors(runCtx)
	}

	r.captureOnce(runCtx)

	ticker := time.NewTicker(r.opts.PollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-runCtx.Done():
			return nil
		case <-ticker.C:
			r.captureOnce(runCtx)
		case <-r.refreshCh:
			r.captureOnce(runCtx)
		}
	}
}

func (r *LiveRuntime) captureOnce(ctx context.Context) {
	snap, err := r.provider.Capture(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		r.emitStatus("", err)
		return
	}
	if snap == nil {
		return
	}
	r.history.PushSnapshot(snap)
	if r.opts.OnSnapshot != nil {
		r.opts.OnSnapshot(snap)
	}
}

func (r *LiveRuntime) emitStatus(text string, err error) {
	if r.opts.OnStatus != nil {
		r.opts.OnStatus(StatusEvent{Text: text, Err: err})
	}
}
