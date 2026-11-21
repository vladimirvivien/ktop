package btui

import (
	"context"
	"fmt"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/vladimirvivien/ktop/application"
	"github.com/vladimirvivien/ktop/collector"
	"github.com/vladimirvivien/ktop/internal/snapshot"
	"github.com/vladimirvivien/ktop/k8s"
	"github.com/vladimirvivien/ktop/metrics"
	"github.com/vladimirvivien/ktop/ui/bt"
)

// Options configures the Bubble Tea v2 Overview POC runner.
type Options struct {
	Theme         string
	Namespace     string
	DemoMode      bool
	PollInterval  time.Duration
	WarmupTimeout time.Duration
}

// App implements application.Runner for the Bubble Tea v2 Overview POC.
type App struct {
	k8sC          *k8s.Client
	metricsSource metrics.MetricsSource
	opts          Options

	mu     sync.Mutex
	cancel context.CancelFunc
	prog   *tea.Program
}

var _ application.Runner = (*App)(nil)

// NewRunner constructs a Bubble Tea v2 Overview POC runner.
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
		opts.PollInterval = 2 * time.Second
	}
	if opts.WarmupTimeout <= 0 {
		opts.WarmupTimeout = 20 * time.Second
	}
	return &App{
		k8sC:          k8sC,
		metricsSource: metricsSource,
		opts:          opts,
	}, nil
}

// Run launches the Bubble Tea v2 program and streams cluster (or demo) snapshots into it.
func (a *App) Run(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	history := NewHistoryStore()
	var demoGen *DemoGenerator
	var initialSnap *snapshot.Snapshot
	if a.opts.DemoMode {
		demoGen, initialSnap = NewDemoGenerator(history)
	}

	model := NewOverviewModel(bt.ThemeName(a.opts.Theme), a.opts.Namespace, a.opts.DemoMode, history, initialSnap)
	prog := tea.NewProgram(model, tea.WithContext(runCtx))

	a.mu.Lock()
	a.cancel = cancel
	a.prog = prog
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.cancel = nil
		a.prog = nil
		a.mu.Unlock()
	}()

	if a.opts.DemoMode {
		go a.runDemoLoop(runCtx, prog, demoGen)
	} else {
		go a.runClusterLoop(runCtx, prog)
	}

	_, err := prog.Run()
	return err
}

// Stop cancels the running Bubble Tea program.
func (a *App) Stop() error {
	a.mu.Lock()
	cancel := a.cancel
	prog := a.prog
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if prog != nil {
		prog.Quit()
	}
	return nil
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

func (a *App) runClusterLoop(ctx context.Context, prog *tea.Program) {
	prog.Send(StatusMsg{Text: "Syncing Kubernetes informers & warming metrics..."})
	provider := collector.NewK8sSnapshotProvider(a.k8sC, a.metricsSource, a.opts.WarmupTimeout)

	readyCtx, readyCancel := context.WithTimeout(ctx, a.opts.WarmupTimeout)
	err := provider.WaitReady(readyCtx)
	readyCancel()
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		prog.Send(StatusMsg{Err: err})
		return
	}

	// Capture immediate initial snapshot and then poll cleanly.
	if snap, err := provider.Capture(ctx); err == nil && snap != nil {
		prog.Send(SnapshotMsg{Snapshot: snap})
	} else if err != nil && ctx.Err() == nil {
		prog.Send(StatusMsg{Err: err})
	}

	ticker := time.NewTicker(a.opts.PollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			snap, err := provider.Capture(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				prog.Send(StatusMsg{Err: err})
				continue
			}
			if snap != nil {
				prog.Send(SnapshotMsg{Snapshot: snap})
			}
		}
	}
}
