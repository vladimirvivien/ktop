package cmd

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/vladimirvivien/ktop/application"
	"github.com/vladimirvivien/ktop/application/btui"
	"github.com/vladimirvivien/ktop/application/headless"
	"github.com/vladimirvivien/ktop/application/tui"
	"github.com/vladimirvivien/ktop/buildinfo"
	"github.com/vladimirvivien/ktop/config"
	"github.com/vladimirvivien/ktop/health"
	"github.com/vladimirvivien/ktop/internal/logging"
	"github.com/vladimirvivien/ktop/k8s"
	"github.com/vladimirvivien/ktop/metrics"
	k8sMetrics "github.com/vladimirvivien/ktop/metrics/k8s"
	"github.com/vladimirvivien/ktop/metrics/ksm"
	promMetrics "github.com/vladimirvivien/ktop/metrics/prom"
	"github.com/vladimirvivien/ktop/metrics/sli"
	"github.com/vladimirvivien/ktop/output"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/rest"
)

var (
	examples = `
# Start ktop using default configuration for the "default" namespace
%[1]s

# Start ktop with default configuration for all accessible namespaces
%[1]s -A

# Start ktop for a specific namespace in current context
%[1]s --namespace <namespace>

# Start ktop for a specific namespace and context
%[1]s --namespace <namespace> --context <context>

# Emit a single structured JSON snapshot in non-interactive mode
%[1]s --noui
`
)

type ktopCmdOptions struct {
	namespace      string
	allNamespaces  bool
	context        string
	kubeconfig     string
	kubeFlags      *genericclioptions.ConfigFlags
	page           string
	nodeColumns    string // comma-separated list of node columns to display
	podColumns     string // comma-separated list of pod columns to display
	showAllColumns bool   // show all columns
	sortNodes      string // initial sort column for nodes table (+NAME, -CPU)
	sortPods       string // initial sort column for pods table (+POD, -MEMORY)

	// Metrics configuration
	metricsSource            string
	prometheusScrapeInterval string
	prometheusRetention      string
	prometheusMaxSamples     int
	prometheusComponents     []string
	ksmMode                  string
	ksmEndpoint              string

	// UI appearance configuration
	theme        string
	colorMode    string
	uiEngine     string
	overviewMode string
	prefill      time.Duration
	demoMode     bool

	// Logging configuration
	logLevel  string
	logFormat string
	logDest   string

	// Non-interactive headless mode configuration
	noui         bool
	duration     time.Duration
	interval     time.Duration
	outputFormat string
	quiet        bool
}

// NewKtopCmd returns a command for ktop
func NewKtopCmd() *cobra.Command {
	o := &ktopCmdOptions{kubeFlags: genericclioptions.NewConfigFlags(false)}
	program := filepath.Base(os.Args[0])
	pluginMode := strings.HasPrefix(program, "kubectl-")
	usage := fmt.Sprintf("%s [flags]", program)
	shortDesc := fmt.Sprintf("Runs %s (standalone)", program)
	if pluginMode {
		shortDesc = fmt.Sprintf("Runs %s as kubectl plugin", program)
	}

	cmd := &cobra.Command{
		Use:           usage,
		Short:         shortDesc,
		Example:       fmt.Sprintf(examples, program),
		SilenceUsage:  true,
		SilenceErrors: true,
		Args: func(c *cobra.Command, args []string) error {
			if err := cobra.NoArgs(c, args); err != nil {
				return WrapExitError(ExitInvalidFlags, err)
			}
			return nil
		},
		RunE: func(c *cobra.Command, args []string) error {
			return o.runKtop(c, args)
		},
	}
	cmd.SetOut(os.Stdout)
	cmd.SetErr(os.Stderr)
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return WrapExitError(ExitInvalidFlags, err)
	})

	cmd.Flags().BoolVarP(&o.allNamespaces, "all-namespaces", "A", false, "If true, display metrics for all accessible namespaces")
	cmd.Flags().StringVar(&o.nodeColumns, "node-columns", "", "Comma-separated list of node columns to display (e.g. 'NAME,CPU,MEM')")
	cmd.Flags().StringVar(&o.podColumns, "pod-columns", "", "Comma-separated list of pod columns to display (e.g. 'NAMESPACE,POD,STATUS')")
	cmd.Flags().BoolVar(&o.showAllColumns, "show-all-columns", false, "If true, show all columns")
	cmd.Flags().StringVar(&o.sortNodes, "sort-nodes", "", "Initial sort column for nodes table, prefix with + for asc, - for desc (e.g. '+NAME', '-CPU')")
	cmd.Flags().StringVar(&o.sortPods, "sort-pods", "", "Initial sort column for pods table, prefix with + for asc, - for desc (e.g. '-MEMORY', '+POD')")
	cmd.Flags().StringVar(&o.theme, "theme", "auto", "UI color theme (auto, dark, light, ansi, monochrome)")
	cmd.Flags().StringVar(&o.colorMode, "color-mode", "auto", "Terminal color depth override (auto, truecolor, 256, 16, none)")
	cmd.Flags().StringVar(&o.page, "page", "overview", "Initial TUI page to display (overview, workloads, storage, network, events, devices; v2 also supports nodes, pods)")
	cmd.Flags().StringVar(&o.uiEngine, "ui", "v1", "TUI renderer engine: v1 (default) or v2")
	cmd.Flags().StringVar(&o.overviewMode, "overview-mode", "charts", "Initial [1] Overview layout for --ui=v2: charts (default) or tables")
	cmd.Flags().DurationVar(&o.prefill, "prefill", 0, "Collect telemetry history behind the startup splash before showing the TUI (e.g., 15s)")
	cmd.Flags().BoolVar(&o.demoMode, "demo", false, "Run --ui=v2 with synthetic live telemetry (no cluster required)")

	// Headless / non-interactive flags
	cmd.Flags().BoolVar(&o.noui, "noui", false, "Disable interactive terminal UI and write structured output to stdout")
	cmd.Flags().DurationVarP(&o.duration, "duration", "d", 0, "Collection window duration in --noui mode (e.g., 30s, 5m; 0 for single snapshot)")
	cmd.Flags().DurationVarP(&o.interval, "interval", "i", 5*time.Second, "Sampling interval between snapshots in --noui mode")
	cmd.Flags().StringVarP(&o.outputFormat, "output", "o", "json", "Output format in --noui mode: json or jsonl")
	cmd.Flags().BoolVar(&o.quiet, "quiet", false, "Suppress progress messages on stderr in --noui mode")

	// Metrics source flags
	cmd.Flags().StringVar(&o.metricsSource, "metrics-source", "prometheus",
		"Metrics source: 'prom'/'prometheus' (default), 'metrics-server', 'none'")
	cmd.Flags().StringVar(&o.prometheusScrapeInterval, "prometheus-scrape-interval", "5s",
		"Prometheus scrape interval (e.g., 10s, 30s, 1m)")
	cmd.Flags().StringVar(&o.prometheusRetention, "prometheus-retention", "1h",
		"Prometheus metrics retention time (e.g., 30m, 1h, 2h)")
	cmd.Flags().IntVar(&o.prometheusMaxSamples, "prometheus-max-samples", 10000,
		"Maximum samples per time series")
	cmd.Flags().StringSliceVar(&o.prometheusComponents, "prometheus-components",
		[]string{"kubelet", "cadvisor"},
		"Kubernetes components to scrape (comma-separated: kubelet,cadvisor,apiserver,etcd,scheduler,controller-manager,kube-proxy)")
	cmd.Flags().StringVar(&o.ksmMode, "ksm", "auto",
		"kube-state-metrics enrichment mode: auto (default) or off")
	cmd.Flags().StringVar(&o.ksmEndpoint, "ksm-endpoint", "",
		"Explicit kube-state-metrics endpoint (URL or namespace/service[:port])")

	// Logging flags
	cmd.Flags().StringVar(&o.logLevel, "log-level", "info",
		"Log verbosity: debug, info, warn, error")
	cmd.Flags().StringVar(&o.logFormat, "log-format", "text",
		"Log record format: text or json")
	cmd.Flags().StringVar(&o.logDest, "log", string(logging.DestFile),
		"Log destination: file (~/.ktop/ktop.log) or stderr")

	o.kubeFlags.AddFlags(cmd.Flags())
	return cmd
}

// tryPrometheus attempts to create, start, and verify a prometheus metrics source.
// It performs a connectivity test FIRST before starting the expensive collection.
func tryPrometheus(ctx context.Context, restConfig *rest.Config, cfg *promMetrics.PromConfig) (*promMetrics.PromMetricsSource, error) {
	source, err := promMetrics.NewPromMetricsSource(restConfig, cfg)
	if err != nil {
		return nil, err
	}
	// TEST FIRST - quick connectivity check before starting expensive collection
	// This prevents hanging on Start() if the cluster is unreachable
	if err := source.TestConnection(ctx); err != nil {
		return nil, err
	}
	// THEN start collection (now non-blocking)
	if err := source.Start(ctx); err != nil {
		source.Stop()
		return nil, err
	}
	return source, nil
}

// waitForMetricsServer checks whether Kubernetes metrics-server is active,
// retrying up to maxRetries times with exponential backoff (e.g. 2s, 4s, 8s).
// Returns (true, false) if metrics-server became available, (false, true) if
// the user skipped waiting via hooks.SkipMetrics, or (false, false) on timeout/exhaustion.
func waitForMetricsServer(
	ctx context.Context,
	checkFn func() error,
	maxRetries int,
	baseBackoff time.Duration,
	hooks btui.ConnectHooks,
) (available bool, skipped bool) {
	if checkFn == nil {
		return false, false
	}
	if err := checkFn(); err == nil {
		return true, false
	} else {
		slog.Warn("metrics-server unavailable on startup check", "error", err)
	}

	if maxRetries <= 0 {
		maxRetries = 3
	}
	if baseBackoff <= 0 {
		baseBackoff = health.DefaultBaseBackoff
	}

	for retry := 1; retry <= maxRetries; retry++ {
		if ctx.Err() != nil {
			return false, false
		}
		delay := health.BackoffForAttempt(baseBackoff, retry)
		if hooks.OnMetricsRetry != nil {
			hooks.OnMetricsRetry("metrics-server", retry, maxRetries, delay)
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false, false
		case <-hooks.SkipMetrics:
			timer.Stop()
			slog.Info("user skipped metrics-server startup retry; falling back to none")
			return false, true
		case <-timer.C:
		}
		if err := checkFn(); err == nil {
			slog.Info("metrics-server became available after retry", "attempt", retry)
			return true, false
		} else {
			slog.Warn("metrics-server retry failed", "attempt", retry, "max_retries", maxRetries, "error", err)
		}
	}
	return false, false
}

// selectMetricsSource selects and initializes the metrics source.
// When enableFallback is true and prometheus fails, it falls back to metrics-server.
func selectMetricsSource(
	ctx context.Context,
	sourceType string,
	k8sC *k8s.Client,
	promConfig *promMetrics.PromConfig,
	enableFallback bool,
	requireAvailable bool,
) (metrics.MetricsSource, *promMetrics.PromMetricsSource, error) {
	switch sourceType {
	case "prometheus":
		slog.Info("connecting to metrics source", "source", "prometheus")
		promSource, err := tryPrometheus(ctx, k8sC.RESTConfig(), promConfig)
		if err == nil {
			slog.Info("metrics source ready", "source", "prometheus")
			return promSource, promSource, nil
		}
		if !enableFallback {
			slog.Error("prometheus required but unreachable", "error", err)
			return nil, nil, fmt.Errorf("prometheus not available: %w", err)
		}
		slog.Warn("prometheus unavailable, falling back to metrics-server", "error", err)
		source := k8sMetrics.NewMetricsServerSource(k8sC.Controller())
		slog.Info("metrics source ready", "source", "metrics-server", "reason", "prometheus-fallback")
		return source, nil, nil

	case "metrics-server":
		slog.Info("connecting to metrics source", "source", "metrics-server")
		if requireAvailable {
			if err := k8sC.AssertMetricsAvailable(); err != nil {
				slog.Error("metrics-server required but unavailable", "error", err)
				return nil, nil, fmt.Errorf("metrics-server not available: %w", err)
			}
		}
		source := k8sMetrics.NewMetricsServerSource(k8sC.Controller())
		slog.Info("metrics source ready", "source", "metrics-server")
		return source, nil, nil

	case "none":
		slog.Info("metrics source disabled", "source", "none")
		return nil, nil, nil

	default:
		return nil, nil, fmt.Errorf("unknown metrics source: %s", sourceType)
	}
}

func (o *ktopCmdOptions) runKtop(c *cobra.Command, _ []string) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Load configuration from ~/.ktop/config.yaml if present; create with defaults if absent
	appConfig, appConfigErr := config.LoadAppConfig()
	var saveConfigErr error
	if appConfig == nil && appConfigErr == nil {
		appConfig = config.DefaultAppConfig()
		saveConfigErr = config.SaveAppConfig(appConfig)
	}

	// Apply logging settings from config if not overridden by CLI flags
	if appConfig != nil {
		if !c.Flags().Changed("log-level") && appConfig.Logging.Level != "" {
			o.logLevel = appConfig.Logging.Level
		}
		if !c.Flags().Changed("log-format") && appConfig.Logging.Format != "" {
			o.logFormat = appConfig.Logging.Format
		}
	}

	logCfg := logging.Config{
		Level:  o.logLevel,
		Format: o.logFormat,
		Dest:   logging.Destination(strings.ToLower(strings.TrimSpace(o.logDest))),
	}
	if err := logging.Validate(logCfg); err != nil {
		return WrapExitError(ExitInvalidFlags, err)
	}

	// Initialize structured logging before any other work so subsequent
	// diagnostics land in ~/.ktop/ktop.log (or stderr with --log=stderr). A
	// sink creation failure is non-fatal: ktop continues with logging silenced
	// rather than letting slog fall back to stderr and corrupt TUI or JSON stdout.
	logCloser, err := logging.Init(logCfg)
	if err != nil {
		if !o.quiet {
			fmt.Fprintf(c.ErrOrStderr(), "ktop: logging disabled: %v\n", err)
		}
		slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	}
	defer func() { _ = logCloser.Close() }()

	if saveConfigErr != nil {
		slog.Warn("failed to initialize default config file", "error", saveConfigErr)
	}
	if appConfigErr != nil {
		slog.Warn("failed to load ktop config file", "error", appConfigErr)
	}

	slog.Info("ktop starting",
		"version", buildinfo.Version,
		"log_level", o.logLevel,
		"log_dest", logCfg.Dest,
		"noui", o.noui,
		"metrics_source", o.metricsSource,
	)

	if o.allNamespaces {
		o.namespace = k8s.AllNamespaces
	}

	// Validate headless flags before contacting the cluster
	if o.duration < 0 {
		return WrapExitError(ExitInvalidFlags, fmt.Errorf("invalid duration %v: must be >= 0", o.duration))
	}
	if o.interval <= 0 {
		return WrapExitError(ExitInvalidFlags, fmt.Errorf("invalid interval %v: must be > 0", o.interval))
	}
	if _, err := output.NewFormatter(o.outputFormat); err != nil {
		return WrapExitError(ExitInvalidFlags, err)
	}

	warmupTimeout, err := parseWarmupTimeout(o.kubeFlags)
	if err != nil {
		return WrapExitError(ExitInvalidFlags, err)
	}

	// Apply metrics and UI appearance settings from config if not overridden by CLI flags
	if appConfig != nil {
		if !c.Flags().Changed("theme") && appConfig.UI.Theme != "" {
			o.theme = appConfig.UI.Theme
		}
		if !c.Flags().Changed("color-mode") && appConfig.UI.ColorMode != "" {
			o.colorMode = appConfig.UI.ColorMode
		}
		if !c.Flags().Changed("page") && appConfig.UI.DefaultPage != "" {
			o.page = appConfig.UI.DefaultPage
		}
		if !c.Flags().Changed("overview-mode") && appConfig.UI.Overview.Mode != "" {
			o.overviewMode = appConfig.UI.Overview.Mode
		}
		if !c.Flags().Changed("metrics-source") && appConfig.Metrics.Source != "" {
			o.metricsSource = appConfig.Metrics.Source
		}
		if !c.Flags().Changed("prometheus-scrape-interval") && appConfig.Metrics.ScrapeInterval != "" {
			o.prometheusScrapeInterval = appConfig.Metrics.ScrapeInterval
		}
		if !c.Flags().Changed("prometheus-retention") && appConfig.Metrics.Retention != "" {
			o.prometheusRetention = appConfig.Metrics.Retention
		}
		if !c.Flags().Changed("prometheus-max-samples") && appConfig.Metrics.MaxSamples > 0 {
			o.prometheusMaxSamples = appConfig.Metrics.MaxSamples
		}
		if !c.Flags().Changed("prometheus-components") && len(appConfig.Metrics.Components) > 0 {
			o.prometheusComponents = appConfig.Metrics.Components
		}
		if !c.Flags().Changed("ksm") && appConfig.Metrics.KSMMode != "" {
			o.ksmMode = appConfig.Metrics.KSMMode
		}
		if !c.Flags().Changed("ksm-endpoint") && appConfig.Metrics.KSMEndpoint != "" {
			o.ksmEndpoint = appConfig.Metrics.KSMEndpoint
		}
	}

	// Load and resolve configuration (defaults < ~/.ktop/config.yaml < CLI flags)
	cfg, err := resolveConfig(c, o, appConfig)
	if err != nil {
		return WrapExitError(ExitInvalidFlags, err)
	}

	normalizedTheme, err := config.NormalizeTheme(o.theme)
	if err != nil {
		slog.Error("invalid theme", "value", o.theme, "error", err)
		return WrapExitError(ExitInvalidFlags, err)
	}
	o.theme = normalizedTheme

	normalizedColorMode, err := config.NormalizeColorMode(o.colorMode)
	if err != nil {
		slog.Error("invalid color-mode", "value", o.colorMode, "error", err)
		return WrapExitError(ExitInvalidFlags, err)
	}
	o.colorMode = normalizedColorMode

	if !c.Flags().Changed("ui") {
		if envUI := strings.TrimSpace(os.Getenv("KTOP_UI")); envUI != "" {
			o.uiEngine = envUI
		}
	}
	normalizedUI, err := config.NormalizeUIEngine(o.uiEngine)
	if err != nil {
		slog.Error("invalid ui engine", "value", o.uiEngine, "error", err)
		return WrapExitError(ExitInvalidFlags, err)
	}
	o.uiEngine = normalizedUI

	normalizedPage, err := config.NormalizePageForUI(o.page, o.uiEngine)
	if err != nil {
		slog.Error("invalid page", "value", o.page, "error", err)
		return WrapExitError(ExitInvalidFlags, err)
	}
	o.page = normalizedPage

	normalizedOverviewMode, err := config.NormalizeOverviewMode(o.overviewMode)
	if err != nil {
		slog.Error("invalid overview mode", "value", o.overviewMode, "error", err)
		return WrapExitError(ExitInvalidFlags, err)
	}
	o.overviewMode = normalizedOverviewMode

	if o.prefill < 0 {
		return WrapExitError(ExitInvalidFlags, fmt.Errorf("invalid --prefill %v: must be >= 0", o.prefill))
	}
	if !c.Flags().Changed("prefill") && appConfig != nil && appConfig.UI.Prefill != "" {
		parsedPrefill, err := config.ParsePrefill(appConfig.UI.Prefill)
		if err != nil {
			slog.Error("invalid ui.prefill", "value", appConfig.UI.Prefill, "error", err)
			return WrapExitError(ExitInvalidFlags, err)
		}
		o.prefill = parsedPrefill
	}

	if o.demoMode && o.uiEngine != "v2" {
		return WrapExitError(ExitInvalidFlags, fmt.Errorf("--demo requires --ui=v2"))
	}

	animationsEnabled := true
	if appConfig != nil {
		animationsEnabled = appConfig.UI.AnimationsEnabled()
	}

	if !o.noui && o.uiEngine == "v2" && o.demoMode {
		tblOpts := resolveTableOptions(c, o, appConfig, false)
		runner, err := btui.NewRunner(ctx, nil, nil, btui.Options{
			Theme:          o.theme,
			ColorMode:      o.colorMode,
			InitialPage:    o.page,
			OverviewMode:   o.overviewMode,
			Namespace:      "all",
			Prefill:        o.prefill,
			Animations:     animationsEnabled,
			DemoMode:       true,
			ShowAllColumns: o.showAllColumns,
			NodeColumns:    tblOpts.nodeColumns,
			PodColumns:     tblOpts.podColumns,
			NodeSortCol:    tblOpts.nodeSortCol,
			NodeSortAsc:    tblOpts.nodeSortAsc,
			PodSortCol:     tblOpts.podSortCol,
			PodSortAsc:     tblOpts.podSortAsc,
		})
		if err != nil {
			return WrapExitError(ExitGeneralError, err)
		}
		if err := runner.Run(ctx); err != nil {
			return WrapExitError(ExitGeneralError, err)
		}
		return nil
	}

	normalizedKSM, err := config.NormalizeKSMMode(o.ksmMode)
	if err != nil {
		slog.Error("invalid ksm mode", "value", o.ksmMode, "error", err)
		return WrapExitError(ExitInvalidFlags, err)
	}
	o.ksmMode = normalizedKSM

	// Interactive --ui=v2 launches the full TUI immediately and connects to the
	// Kubernetes API in the background, showing a centered reconnecting/offline
	// toast instead of fast-exiting if the API server is unavailable at startup.
	if !o.noui && o.uiEngine == "v2" {
		tblOpts := resolveTableOptions(c, o, appConfig, true)
		nsLabel := o.namespace
		if nsLabel == "" && o.kubeFlags.Namespace != nil && *o.kubeFlags.Namespace != "" {
			nsLabel = *o.kubeFlags.Namespace
		}
		if nsLabel == "" || nsLabel == k8s.AllNamespaces {
			nsLabel = "all"
		}

		initialCtx, initialUser := readKubeContextMeta(o.kubeFlags)
		enableFallback := !c.Flags().Changed("metrics-source")
		promConfig := &promMetrics.PromConfig{
			Enabled:        true,
			ScrapeInterval: cfg.Prometheus.ScrapeInterval,
			RetentionTime:  cfg.Prometheus.RetentionTime,
			MaxSamples:     cfg.Prometheus.MaxSamples,
			Components:     cfg.Prometheus.Components,
		}

		connector := func(connCtx context.Context, hooks btui.ConnectHooks) (*btui.ConnectResult, error) {
			if hooks.OnStatus != nil {
				hooks.OnStatus("Connecting to Kubernetes API...")
			}
			client, err := k8s.New(o.kubeFlags)
			if err != nil {
				slog.Warn("kubernetes API connection attempt failed", "error", err)
				return nil, fmt.Errorf("failed to connect to Kubernetes API: %w", err)
			}
			slog.Info("cluster connected", "host", client.RESTConfig().Host)

			ctrl := client.Controller()
			if o.ksmMode != ksm.ModeOff {
				ctrl.SetKSMCollector(ksm.NewCollector(nil, client.RESTConfig(), ksm.Config{
					Mode:          o.ksmMode,
					Endpoint:      o.ksmEndpoint,
					NamespaceHint: o.namespace,
				}))
			}
			ctrl.SetSLICollector(sli.NewCollector(nil, client.RESTConfig(), func(listCtx context.Context) ([]string, error) {
				nodes, err := ctrl.GetNodeList(listCtx)
				if err != nil {
					return nil, err
				}
				names := make([]string, 0, len(nodes))
				for _, n := range nodes {
					if n != nil {
						names = append(names, n.Name)
					}
				}
				return names, nil
			}, sli.Config{}))

			if hooks.OnStatus != nil {
				if cfg.Source.Type != "" && cfg.Source.Type != "none" {
					hooks.OnStatus(fmt.Sprintf("Syncing cluster & connecting %s...", cfg.Source.Type))
				} else {
					hooks.OnStatus("Syncing Kubernetes informers...")
				}
			}

			var (
				metricsSource      metrics.MetricsSource
				promSource         *promMetrics.PromMetricsSource
				metricsSourceName  string
				metricsFallbackMsg string
			)

			switch cfg.Source.Type {
			case "none":
				metricsSourceName = "none"
			case "metrics-server":
				ok, skipped := waitForMetricsServer(connCtx, func() error { return client.ProbeMetricsAvailable(connCtx) }, 3, health.DefaultBaseBackoff, hooks)
				if ok {
					metricsSource = k8sMetrics.NewMetricsServerSource(client.Controller())
					metricsSourceName = "metrics-server"
				} else {
					metricsSourceName = "none"
					if skipped {
						metricsFallbackMsg = "Skipped metrics-server wait — using metrics=none (showing requests)"
					} else {
						metricsFallbackMsg = "metrics-server unavailable — falling back to metrics=none (showing requests)"
					}
				}
			default: // prometheus (with optional fallback to metrics-server -> none)
				metricsSource, promSource, err = selectMetricsSource(connCtx, cfg.Source.Type, client, promConfig, enableFallback, false)
				if err != nil {
					slog.Warn("metrics source unavailable during startup", "error", err)
				}
				if promSource != nil {
					metricsSourceName = "prometheus"
				} else if metricsSource != nil {
					// Prometheus fell back to metrics-server; verify metrics-server availability.
					ok, skipped := waitForMetricsServer(connCtx, func() error { return client.ProbeMetricsAvailable(connCtx) }, 3, health.DefaultBaseBackoff, hooks)
					if ok {
						metricsSourceName = "metrics-server"
					} else {
						metricsSource = nil
						metricsSourceName = "none"
						if skipped {
							metricsFallbackMsg = "Skipped metrics-server wait — using metrics=none (showing requests)"
						} else {
							metricsFallbackMsg = "metrics-server unavailable — falling back to metrics=none (showing requests)"
						}
					}
				} else {
					metricsSourceName = "none"
				}
			}

			var cleanup func()
			if promSource != nil {
				cleanup = func() { _ = promSource.Stop() }
			}
			return &btui.ConnectResult{
				Client:             client,
				MetricsSource:      metricsSource,
				MetricsSourceName:  metricsSourceName,
				MetricsFallbackMsg: metricsFallbackMsg,
				Cleanup:            cleanup,
			}, nil
		}

		runner, err := btui.NewRunner(ctx, nil, nil, btui.Options{
			Theme:          o.theme,
			ColorMode:      o.colorMode,
			InitialPage:    o.page,
			OverviewMode:   o.overviewMode,
			MetricsSource:  cfg.Source.Type,
			Namespace:      nsLabel,
			InitialContext: initialCtx,
			InitialUser:    initialUser,
			Prefill:        o.prefill,
			Animations:     animationsEnabled,
			Connector:      connector,
			WarmupTimeout:  warmupTimeout,
			ShowAllColumns: o.showAllColumns,
			NodeColumns:    tblOpts.nodeColumns,
			PodColumns:     tblOpts.podColumns,
			NodeSortCol:    tblOpts.nodeSortCol,
			NodeSortAsc:    tblOpts.nodeSortAsc,
			PodSortCol:     tblOpts.podSortCol,
			PodSortAsc:     tblOpts.podSortAsc,
		})
		if err != nil {
			return WrapExitError(ExitGeneralError, err)
		}
		if err := runner.Run(ctx); err != nil {
			slog.Error("application exited with error", "error", err)
			if isTimeoutError(err) {
				return WrapExitError(ExitCollectionTimeout, err)
			}
			return WrapExitError(ExitGeneralError, err)
		}
		return nil
	}

	k8sC, err := k8s.New(o.kubeFlags)
	if err != nil {
		slog.Error("kubernetes client creation failed", "error", err)
		wrapped := fmt.Errorf("ktop: failed to create Kubernetes client: %w", err)
		if isTimeoutError(err) {
			return WrapExitError(ExitCollectionTimeout, wrapped)
		}
		return WrapExitError(ExitK8sConnectError, wrapped)
	}
	slog.Info("cluster connected", "host", k8sC.RESTConfig().Host)

	// Attach auto-discovered KSM and Component SLI/Probe collectors (degrade silently when absent/forbidden)
	ctrl := k8sC.Controller()
	if o.ksmMode != ksm.ModeOff {
		ctrl.SetKSMCollector(ksm.NewCollector(nil, k8sC.RESTConfig(), ksm.Config{
			Mode:          o.ksmMode,
			Endpoint:      o.ksmEndpoint,
			NamespaceHint: o.namespace,
		}))
	}
	ctrl.SetSLICollector(sli.NewCollector(nil, k8sC.RESTConfig(), func(listCtx context.Context) ([]string, error) {
		nodes, err := ctrl.GetNodeList(listCtx)
		if err != nil {
			return nil, err
		}
		names := make([]string, 0, len(nodes))
		for _, n := range nodes {
			if n != nil {
				names = append(names, n.Name)
			}
		}
		return names, nil
	}, sli.Config{}))

	// Initialize metrics source based on configuration
	// Fallback is enabled only when using default (not explicitly set)
	enableFallback := !c.Flags().Changed("metrics-source")

	promConfig := &promMetrics.PromConfig{
		Enabled:        true,
		ScrapeInterval: cfg.Prometheus.ScrapeInterval,
		RetentionTime:  cfg.Prometheus.RetentionTime,
		MaxSamples:     cfg.Prometheus.MaxSamples,
		Components:     cfg.Prometheus.Components,
	}
	if o.noui && !c.Flags().Changed("prometheus-scrape-interval") {
		if o.duration == 0 {
			if c.Flags().Changed("interval") && o.interval < promConfig.ScrapeInterval {
				promConfig.ScrapeInterval = o.interval
			} else if !c.Flags().Changed("interval") {
				// Keep single-shot headless warmup responsive while allowing two scrape cycles.
				promConfig.ScrapeInterval = 1500 * time.Millisecond
			}
		} else if o.interval < promConfig.ScrapeInterval {
			promConfig.ScrapeInterval = o.interval
		}
	}

	metricsSource, promSource, err := selectMetricsSource(ctx, cfg.Source.Type, k8sC, promConfig, enableFallback, o.noui && !enableFallback)
	if err != nil {
		if isTimeoutError(err) {
			return WrapExitError(ExitCollectionTimeout, err)
		}
		return WrapExitError(ExitMetricsUnavailable, err)
	}
	if promSource != nil {
		defer promSource.Stop()
	}

	var runner application.Runner
	runCtx := ctx
	if o.noui {
		var stopSignals context.CancelFunc
		runCtx, stopSignals = signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stopSignals()

		runner, err = headless.NewRunner(runCtx, k8sC, metricsSource, headless.Options{
			Duration:      o.duration,
			Interval:      o.interval,
			WarmupTimeout: warmupTimeout,
			OutputFormat:  o.outputFormat,
			Quiet:         o.quiet,
			Version:       buildinfo.Version,
			Out:           c.OutOrStdout(),
			ErrOut:        c.ErrOrStderr(),
		})
		if err != nil {
			if isTimeoutError(err) {
				return WrapExitError(ExitCollectionTimeout, err)
			}
			return WrapExitError(ExitK8sConnectError, err)
		}
	} else {
		tblOpts := resolveTableOptions(c, o, appConfig, true)

		runner, err = tui.NewRunner(runCtx, k8sC, metricsSource, tui.Options{
			Theme:          o.theme,
			ColorMode:      o.colorMode,
			InitialPage:    o.page,
			ShowAllColumns: o.showAllColumns,
			NodeColumns:    tblOpts.nodeColumns,
			PodColumns:     tblOpts.podColumns,
			NodeSortCol:    tblOpts.nodeSortCol,
			NodeSortAsc:    tblOpts.nodeSortAsc,
			PodSortCol:     tblOpts.podSortCol,
			PodSortAsc:     tblOpts.podSortAsc,
		})
		if err != nil {
			if isTimeoutError(err) {
				return WrapExitError(ExitCollectionTimeout, err)
			}
			if strings.Contains(err.Error(), "authorized") || strings.Contains(err.Error(), "failed to list") {
				return WrapExitError(ExitK8sConnectError, err)
			}
			return WrapExitError(ExitGeneralError, err)
		}
	}

	if err := runner.Run(runCtx); err != nil {
		slog.Error("application exited with error", "error", err)
		if isTimeoutError(err) {
			return WrapExitError(ExitCollectionTimeout, err)
		}
		return WrapExitError(ExitGeneralError, err)
	}

	return nil
}

func resolveConfig(c *cobra.Command, o *ktopCmdOptions, appConfig *config.AppConfig) (*config.Config, error) {
	cfg := config.DefaultConfig()
	cfg.Source.Type = o.metricsSource

	if c.Flags().Changed("prometheus-scrape-interval") || (appConfig != nil && appConfig.Metrics.ScrapeInterval != "") {
		interval, err := time.ParseDuration(o.prometheusScrapeInterval)
		if err != nil {
			slog.Error("invalid prometheus-scrape-interval", "value", o.prometheusScrapeInterval, "error", err)
			return nil, fmt.Errorf("invalid prometheus-scrape-interval: %w", err)
		}
		cfg.Prometheus.ScrapeInterval = interval
	}

	if c.Flags().Changed("prometheus-retention") || (appConfig != nil && appConfig.Metrics.Retention != "") {
		retention, err := time.ParseDuration(o.prometheusRetention)
		if err != nil {
			slog.Error("invalid prometheus-retention", "value", o.prometheusRetention, "error", err)
			return nil, fmt.Errorf("invalid prometheus-retention: %w", err)
		}
		cfg.Prometheus.RetentionTime = retention
	}

	if c.Flags().Changed("prometheus-max-samples") || (appConfig != nil && appConfig.Metrics.MaxSamples > 0) {
		cfg.Prometheus.MaxSamples = o.prometheusMaxSamples
	}

	if c.Flags().Changed("prometheus-components") || (appConfig != nil && len(appConfig.Metrics.Components) > 0) {
		components, err := config.ParseComponents(o.prometheusComponents)
		if err != nil {
			slog.Error("invalid prometheus-components", "value", o.prometheusComponents, "error", err)
			return nil, fmt.Errorf("invalid prometheus-components: %w", err)
		}
		cfg.Prometheus.Components = components
	}

	if err := cfg.Validate(); err != nil {
		slog.Error("invalid configuration", "error", err)
		return nil, fmt.Errorf("invalid configuration: %w", err)
	}

	return cfg, nil
}

func parseWarmupTimeout(flags *genericclioptions.ConfigFlags) (time.Duration, error) {
	const defaultTimeout = 20 * time.Second
	if flags == nil || flags.Timeout == nil {
		return defaultTimeout, nil
	}
	raw := strings.TrimSpace(*flags.Timeout)
	if raw == "" || raw == "0" {
		return defaultTimeout, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid request-timeout %q: %w", raw, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("invalid request-timeout %q: must be > 0", raw)
	}
	return d, nil
}

type resolvedTableOptions struct {
	nodeColumns []string
	podColumns  []string
	nodeSortCol string
	nodeSortAsc bool
	podSortCol  string
	podSortAsc  bool
}

func resolveTableOptions(c *cobra.Command, o *ktopCmdOptions, appConfig *config.AppConfig, persistFlags bool) resolvedTableOptions {
	var res resolvedTableOptions

	if o.showAllColumns {
		res.nodeColumns = slices.Clone(config.AllNodeColumns)
		res.podColumns = slices.Clone(config.AllPodColumns)
	} else {
		if o.nodeColumns != "" {
			res.nodeColumns = config.NormalizeColumns(strings.Split(o.nodeColumns, ","))
		} else if appConfig != nil && len(appConfig.UI.Overview.NodeCols) > 0 {
			res.nodeColumns = config.NormalizeColumns(appConfig.UI.Overview.NodeCols)
		} else {
			res.nodeColumns = slices.Clone(config.DefaultNodeColumns)
		}

		if o.podColumns != "" {
			res.podColumns = config.NormalizeColumns(strings.Split(o.podColumns, ","))
		} else if appConfig != nil && len(appConfig.UI.Overview.PodCols) > 0 {
			res.podColumns = config.NormalizeColumns(appConfig.UI.Overview.PodCols)
		} else {
			res.podColumns = slices.Clone(config.DefaultPodColumns)
		}
	}

	if persistFlags && (c.Flags().Changed("node-columns") || c.Flags().Changed("pod-columns")) {
		if err := config.SaveOverviewColumns(res.nodeColumns, res.podColumns); err != nil {
			slog.Warn("failed to persist column configuration from flags", "error", err)
		}
	}

	res.nodeSortCol, res.nodeSortAsc = parseSortFlag(o.sortNodes)
	if res.nodeSortCol == "MEMORY" {
		res.nodeSortCol = "MEM"
	}
	res.podSortCol, res.podSortAsc = parseSortFlag(o.sortPods)
	if res.podSortCol == "NAME" {
		res.podSortCol = "POD"
	}
	if res.podSortCol == "MEM" {
		res.podSortCol = "MEMORY"
	}
	return res
}

// readKubeContextMeta reads current context and user from local kubeconfig
// without making any network calls so offline startup can populate the header.
func readKubeContextMeta(flags *genericclioptions.ConfigFlags) (ctxName, userName string) {
	if flags == nil {
		return "", ""
	}
	rawCfg, err := flags.ToRawKubeConfigLoader().RawConfig()
	if err != nil {
		return "", ""
	}
	ctxName = rawCfg.CurrentContext
	if flags.Context != nil && strings.TrimSpace(*flags.Context) != "" {
		ctxName = strings.TrimSpace(*flags.Context)
	}
	if ctxObj, ok := rawCfg.Contexts[ctxName]; ok && ctxObj != nil {
		userName = ctxObj.AuthInfo
	}
	return ctxName, userName
}

func parseSortFlag(val string) (string, bool) {
	if val == "" {
		return "", true
	}
	val = strings.TrimSpace(val)
	asc := true
	if strings.HasPrefix(val, "+") {
		val = strings.TrimPrefix(val, "+")
		asc = true
	} else if strings.HasPrefix(val, "-") {
		val = strings.TrimPrefix(val, "-")
		asc = false
	}
	col := strings.ToUpper(val)
	if col == "RESTARTS" {
		col = "RST"
	}
	return col, asc
}
