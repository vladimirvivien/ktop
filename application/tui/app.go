package tui

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/gdamore/tcell/v2"
	"github.com/vladimirvivien/ktop/application"
	"github.com/vladimirvivien/ktop/k8s"
	"github.com/vladimirvivien/ktop/metrics"
	"github.com/vladimirvivien/ktop/ui"
	"github.com/vladimirvivien/ktop/views/devices"
	"github.com/vladimirvivien/ktop/views/events"
	"github.com/vladimirvivien/ktop/views/network"
	"github.com/vladimirvivien/ktop/views/overview"
	"github.com/vladimirvivien/ktop/views/storage"
	"github.com/vladimirvivien/ktop/views/workloads"
)

// Options configures the interactive TUI application runner.
type Options struct {
	Theme          string
	ColorMode      string
	InitialPage    string
	ShowAllColumns bool
	NodeColumns    []string
	PodColumns     []string
	NodeSortCol    string
	NodeSortAsc    bool
	PodSortCol     string
	PodSortAsc     bool
}

// App wraps *application.Application to implement application.Runner for TUI mode.
type App struct {
	inner *application.Application
}

// Compile-time check that *App implements application.Runner.
var _ application.Runner = (*App)(nil)

// NewRunner wires the interactive TUI application, overview page, health
// tracker, and pre-flight checks.
func NewRunner(ctx context.Context, k8sC *k8s.Client, metricsSource metrics.MetricsSource, opts Options) (*App, error) {
	if _, err := ui.ResolveAndApplyTheme(opts.Theme, opts.ColorMode); err != nil {
		return nil, fmt.Errorf("resolve UI theme: %w", err)
	}

	app := application.New(k8sC, metricsSource)
	k8sC.Controller().SetHealthTracker(app.GetAPIHealthTracker())
	app.WelcomeBanner()

	overviewPage := overview.NewWithColumnOptions(app, "Overview", opts.ShowAllColumns, opts.NodeColumns, opts.PodColumns)
	if opts.NodeSortCol != "" || opts.PodSortCol != "" {
		overviewPage.SetInitialSort(opts.NodeSortCol, opts.NodeSortAsc, opts.PodSortCol, opts.PodSortAsc)
	}
	app.RegisterPage(application.PageDescriptor{
		ID:         "overview",
		Title:      "Overview",
		Key:        '1',
		RootType:   application.PageOverview,
		Panel:      overviewPage,
		ChildNames: []string{"nodes", "pods"},
	})
	workloadsPage := workloads.New(app, "Workloads")
	app.RegisterPage(application.PageDescriptor{
		ID:         "workloads",
		Title:      "Workloads",
		Key:        '2',
		RootType:   application.PageWorkloads,
		Panel:      workloadsPage,
		ChildNames: []string{"deployments", "statefulsets", "daemonsets", "jobs"},
	})
	storagePage := storage.New(app, "Storage")
	app.RegisterPage(application.PageDescriptor{
		ID:         "storage",
		Title:      "Storage",
		Key:        '3',
		RootType:   application.PageStorage,
		Panel:      storagePage,
		ChildNames: []string{"pvcs", "pvs"},
	})
	networkPage := network.New(app, "Network")
	app.RegisterPage(application.PageDescriptor{
		ID:         "network",
		Title:      "Network",
		Key:        '4',
		RootType:   application.PageNetwork,
		Panel:      networkPage,
		ChildNames: []string{"services", "ingresses"},
	})
	eventsPage := events.New(app, "Events")
	app.RegisterPage(application.PageDescriptor{
		ID:         "events",
		Title:      "Events",
		Key:        '5',
		RootType:   application.PageEvents,
		Panel:      eventsPage,
		ChildNames: []string{"events"},
	})
	devicesPage := devices.New(app, "Devices")
	app.RegisterPage(application.PageDescriptor{
		ID:         "devices",
		Title:      "Devices",
		Key:        '6',
		RootType:   application.PageDevices,
		Panel:      devicesPage,
		ChildNames: []string{"devices", "claims"},
	})
	if opts.InitialPage != "" {
		if err := app.SetInitialPage(opts.InitialPage); err != nil {
			return nil, fmt.Errorf("select initial page: %w", err)
		}
	}

	if err := k8sC.AssertCoreAuthz(ctx); err != nil {
		slog.Error("kubernetes authorization check failed", "error", err)
		return nil, fmt.Errorf("ktop: %w", err)
	}
	slog.Info("kubernetes authorization checks passed")

	screen, err := tcell.NewScreen()
	if err == nil {
		if err := screen.Init(); err == nil {
			_, height := screen.Size()
			screen.Fini()
			if height < ui.MinTerminalHeight {
				slog.Error("terminal too small", "height", height, "min", ui.MinTerminalHeight)
				return nil, fmt.Errorf("terminal height too small (%d rows). Minimum required: %d rows", height, ui.MinTerminalHeight)
			}
		}
	}

	return &App{inner: app}, nil
}

// Run starts the TUI event loop and blocks until ctx is cancelled or the user quits.
func (a *App) Run(ctx context.Context) error {
	return a.inner.Run(ctx)
}

// Stop stops the TUI event loop.
func (a *App) Stop() error {
	return a.inner.Stop()
}
