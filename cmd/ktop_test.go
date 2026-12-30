package cmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vladimirvivien/ktop/application/btui"
	"github.com/vladimirvivien/ktop/collector"
	"github.com/vladimirvivien/ktop/config"
	"github.com/vladimirvivien/ktop/internal/userdir"
	"github.com/vladimirvivien/ktop/prom"
)

func TestNewKtopCmd_Flags(t *testing.T) {
	cmd := NewKtopCmd()

	flags := []struct {
		name      string
		shorthand string
		defVal    string
	}{
		{"all-namespaces", "A", "false"},
		{"node-columns", "", ""},
		{"pod-columns", "", ""},
		{"show-all-columns", "", "false"},
		{"sort-nodes", "", ""},
		{"sort-pods", "", ""},
		{"theme", "", "auto"},
		{"color-mode", "", "auto"},
		{"page", "", "overview"},
		{"metrics-source", "", "prometheus"},
		{"prometheus-scrape-interval", "", "5s"},
		{"prometheus-retention", "", "1h"},
		{"prometheus-max-samples", "", "10000"},
		{"log-level", "", "info"},
		{"log-format", "", "text"},
		{"log", "", "file"},
		{"noui", "", "false"},
		{"duration", "d", "0s"},
		{"interval", "i", "5s"},
		{"output", "o", "json"},
		{"quiet", "", "false"},
	}

	for _, f := range flags {
		flag := cmd.Flags().Lookup(f.name)
		if flag == nil {
			t.Errorf("expected flag --%s to exist", f.name)
			continue
		}
		if f.shorthand != "" && flag.Shorthand != f.shorthand {
			t.Errorf("flag --%s expected shorthand -%s, got -%s", f.name, f.shorthand, flag.Shorthand)
		}
		if flag.DefValue != f.defVal {
			t.Errorf("flag --%s expected default '%s', got '%s'", f.name, f.defVal, flag.DefValue)
		}
	}
}

func TestNewKtopCmd_ThemeValidationFailsFast(t *testing.T) {
	t.Run("invalid theme flag", func(t *testing.T) {
		t.Setenv(userdir.EnvVar, t.TempDir())
		c := NewKtopCmd()
		c.SetArgs([]string{"--theme=solarized"})
		err := c.Execute()
		if err == nil || !strings.Contains(err.Error(), "invalid theme") {
			t.Fatalf("expected invalid theme error, got: %v", err)
		}
	})

	t.Run("invalid color-mode flag", func(t *testing.T) {
		t.Setenv(userdir.EnvVar, t.TempDir())
		c := NewKtopCmd()
		c.SetArgs([]string{"--color-mode=8bit"})
		err := c.Execute()
		if err == nil || !strings.Contains(err.Error(), "invalid color mode") {
			t.Fatalf("expected invalid color mode error, got: %v", err)
		}
	})

	t.Run("invalid ui.theme in config file", func(t *testing.T) {
		tmpDir := t.TempDir()
		t.Setenv(userdir.EnvVar, tmpDir)
		cfgPath := filepath.Join(tmpDir, config.ConfigFileName)
		if err := os.WriteFile(cfgPath, []byte("ui:\n  theme: neon\n"), 0o600); err != nil {
			t.Fatalf("write config file: %v", err)
		}

		c := NewKtopCmd()
		c.SetArgs([]string{})
		err := c.Execute()
		if err == nil || !strings.Contains(err.Error(), "invalid theme") {
			t.Fatalf("expected invalid theme error from config file, got: %v", err)
		}
	})

	t.Run("invalid ui.default_page in config file", func(t *testing.T) {
		tmpDir := t.TempDir()
		t.Setenv(userdir.EnvVar, tmpDir)
		cfgPath := filepath.Join(tmpDir, config.ConfigFileName)
		if err := os.WriteFile(cfgPath, []byte("ui:\n  default_page: unknown\n"), 0o600); err != nil {
			t.Fatalf("write config file: %v", err)
		}

		c := NewKtopCmd()
		c.SetArgs([]string{})
		err := c.Execute()
		if err == nil || !strings.Contains(err.Error(), "invalid page") {
			t.Fatalf("expected invalid page error from config file, got: %v", err)
		}
		if got := ExitCode(err); got != ExitInvalidFlags {
			t.Fatalf("ExitCode(%v) = %d, want %d", err, got, ExitInvalidFlags)
		}
	})
}

func TestParseSortFlag(t *testing.T) {
	tests := []struct {
		input       string
		expectedCol string
		expectedAsc bool
	}{
		{"", "", true},
		{"+NAME", "NAME", true},
		{"-CPU", "CPU", false},
		{"-Memory", "MEMORY", false},
		{"+Pod", "POD", true},
		{"Restarts", "RST", true},
		{"-Restarts", "RST", false},
	}

	for _, tt := range tests {
		col, asc := parseSortFlag(tt.input)
		if col != tt.expectedCol || asc != tt.expectedAsc {
			t.Errorf("parseSortFlag(%q) = (%q, %v), want (%q, %v)",
				tt.input, col, asc, tt.expectedCol, tt.expectedAsc)
		}
	}
}

func TestNewKtopCmd_InvalidFlagsExitCode2(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{name: "unknown flag", args: []string{"--does-not-exist"}},
		{name: "unexpected positional argument", args: []string{"extra-arg"}},
		{name: "invalid output format", args: []string{"--noui", "-o", "xml"}},
		{name: "negative duration", args: []string{"--noui", "-d", "-5s"}},
		{name: "zero interval", args: []string{"--noui", "-i", "0s"}},
		{name: "negative interval", args: []string{"--noui", "-i", "-1s"}},
		{name: "invalid log destination", args: []string{"--log=stdout"}},
		{name: "invalid log level", args: []string{"--log-level=trace"}},
		{name: "invalid log format", args: []string{"--log-format=yaml"}},
		{name: "invalid theme", args: []string{"--theme=solarized"}},
		{name: "invalid page", args: []string{"--page=unknown"}},
		{name: "invalid metrics source", args: []string{"--metrics-source=bogus"}},
		{name: "invalid request timeout", args: []string{"--noui", "--request-timeout=notaduration"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(userdir.EnvVar, t.TempDir())
			c := NewKtopCmd()
			c.SetArgs(tc.args)
			err := c.Execute()
			if err == nil {
				t.Fatalf("expected error for args %v", tc.args)
			}
			if got := ExitCode(err); got != ExitInvalidFlags {
				t.Errorf("ExitCode(%v) = %d, want %d (args=%v)", err, got, ExitInvalidFlags, tc.args)
			}
		})
	}
}

func TestExitCodeMapping(t *testing.T) {
	if got := ExitCode(nil); got != ExitOK {
		t.Errorf("ExitCode(nil) = %d, want %d", got, ExitOK)
	}
	if got := ExitCode(errors.New("boom")); got != ExitGeneralError {
		t.Errorf("ExitCode(generic) = %d, want %d", got, ExitGeneralError)
	}
	if got := ExitCode(collector.ErrTimeout); got != ExitCollectionTimeout {
		t.Errorf("ExitCode(ErrTimeout) = %d, want %d", got, ExitCollectionTimeout)
	}
	if got := ExitCode(context.DeadlineExceeded); got != ExitCollectionTimeout {
		t.Errorf("ExitCode(DeadlineExceeded) = %d, want %d", got, ExitCollectionTimeout)
	}
	wrapped := WrapExitError(ExitK8sConnectError, WrapExitError(ExitMetricsUnavailable, errors.New("prom down")))
	if got := ExitCode(wrapped); got != ExitMetricsUnavailable {
		t.Errorf("ExitCode(nested WrapExitError) = %d, want %d", got, ExitMetricsUnavailable)
	}
}

func TestResolveConfig_AppliesAppConfigAndCLIOverrides(t *testing.T) {
	t.Run("applies prometheus settings from config file", func(t *testing.T) {
		c := NewKtopCmd()
		if err := c.ParseFlags([]string{}); err != nil {
			t.Fatalf("ParseFlags: %v", err)
		}
		appCfg := &config.AppConfig{
			Metrics: config.MetricsConfig{
				Source:         "prometheus",
				ScrapeInterval: "15s",
				Retention:      "10m",
				MaxSamples:     300,
				Components:     []string{"kubelet"},
			},
		}
		opts := &ktopCmdOptions{
			metricsSource:            appCfg.Metrics.Source,
			prometheusScrapeInterval: appCfg.Metrics.ScrapeInterval,
			prometheusRetention:      appCfg.Metrics.Retention,
			prometheusMaxSamples:     appCfg.Metrics.MaxSamples,
			prometheusComponents:     appCfg.Metrics.Components,
		}

		cfg, err := resolveConfig(c, opts, appCfg)
		if err != nil {
			t.Fatalf("resolveConfig failed: %v", err)
		}
		if cfg.Prometheus.ScrapeInterval != 15*time.Second {
			t.Errorf("ScrapeInterval = %v, want 15s", cfg.Prometheus.ScrapeInterval)
		}
		if cfg.Prometheus.RetentionTime != 10*time.Minute {
			t.Errorf("RetentionTime = %v, want 10m", cfg.Prometheus.RetentionTime)
		}
		if cfg.Prometheus.MaxSamples != 300 {
			t.Errorf("MaxSamples = %d, want 300", cfg.Prometheus.MaxSamples)
		}
		if len(cfg.Prometheus.Components) != 1 || cfg.Prometheus.Components[0] != prom.ComponentKubelet {
			t.Errorf("Components = %v, want [kubelet]", cfg.Prometheus.Components)
		}
	})

	t.Run("cli flags override config file settings", func(t *testing.T) {
		c := NewKtopCmd()
		if err := c.ParseFlags([]string{
			"--prometheus-scrape-interval=30s",
			"--prometheus-retention=20m",
			"--prometheus-max-samples=500",
		}); err != nil {
			t.Fatalf("ParseFlags: %v", err)
		}
		appCfg := &config.AppConfig{
			Metrics: config.MetricsConfig{
				Source:         "prometheus",
				ScrapeInterval: "15s",
				Retention:      "10m",
				MaxSamples:     300,
				Components:     []string{"kubelet", "cadvisor"},
			},
		}
		opts := &ktopCmdOptions{
			metricsSource:            "prometheus",
			prometheusScrapeInterval: "30s",
			prometheusRetention:      "20m",
			prometheusMaxSamples:     500,
			prometheusComponents:     appCfg.Metrics.Components,
		}

		cfg, err := resolveConfig(c, opts, appCfg)
		if err != nil {
			t.Fatalf("resolveConfig failed: %v", err)
		}
		if cfg.Prometheus.ScrapeInterval != 30*time.Second {
			t.Errorf("ScrapeInterval = %v, want 30s", cfg.Prometheus.ScrapeInterval)
		}
		if cfg.Prometheus.RetentionTime != 20*time.Minute {
			t.Errorf("RetentionTime = %v, want 20m", cfg.Prometheus.RetentionTime)
		}
		if cfg.Prometheus.MaxSamples != 500 {
			t.Errorf("MaxSamples = %d, want 500", cfg.Prometheus.MaxSamples)
		}
	})

	t.Run("invalid prometheus settings in config file fail fast", func(t *testing.T) {
		tmpDir := t.TempDir()
		t.Setenv(userdir.EnvVar, tmpDir)
		cfgPath := filepath.Join(tmpDir, config.ConfigFileName)
		content := "metrics:\n  source: prometheus\n  max_samples: 50\n"
		if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
			t.Fatalf("write config file: %v", err)
		}

		c := NewKtopCmd()
		c.SetArgs([]string{})
		err := c.Execute()
		if err == nil || !strings.Contains(err.Error(), "prometheus-max-samples must be >= 100") {
			t.Fatalf("expected invalid max_samples error from config file, got: %v", err)
		}
		if got := ExitCode(err); got != ExitInvalidFlags {
			t.Fatalf("ExitCode(%v) = %d, want %d", err, got, ExitInvalidFlags)
		}
	})
}


func TestNewKtopCmd_UIEngineFlagAndPageValidation(t *testing.T) {
	t.Run("invalid ui engine fails fast", func(t *testing.T) {
		t.Setenv(userdir.EnvVar, t.TempDir())
		c := NewKtopCmd()
		c.SetArgs([]string{"--ui=v3"})
		err := c.Execute()
		if err == nil || !strings.Contains(err.Error(), "invalid ui engine") {
			t.Fatalf("expected invalid ui engine error, got: %v", err)
		}
		if got := ExitCode(err); got != ExitInvalidFlags {
			t.Fatalf("ExitCode(%v) = %d, want %d", err, got, ExitInvalidFlags)
		}
	})

	t.Run("v1 rejects nodes page", func(t *testing.T) {
		t.Setenv(userdir.EnvVar, t.TempDir())
		c := NewKtopCmd()
		c.SetArgs([]string{"--ui=v1", "--page=nodes"})
		err := c.Execute()
		if err == nil || !strings.Contains(err.Error(), "invalid page") {
			t.Fatalf("expected invalid page error for v1, got: %v", err)
		}
	})

	t.Run("demo without v2 fails fast", func(t *testing.T) {
		t.Setenv(userdir.EnvVar, t.TempDir())
		c := NewKtopCmd()
		c.SetArgs([]string{"--demo"})
		err := c.Execute()
		if err == nil || !strings.Contains(err.Error(), "--demo requires --ui=v2") {
			t.Fatalf("expected --demo requires --ui=v2 error, got: %v", err)
		}
		if got := ExitCode(err); got != ExitInvalidFlags {
			t.Fatalf("ExitCode(%v) = %d, want %d", err, got, ExitInvalidFlags)
		}
	})

	t.Run("KTOP_UI env var selects engine when flag omitted", func(t *testing.T) {
		t.Setenv(userdir.EnvVar, t.TempDir())
		t.Setenv("KTOP_UI", "v3")
		c := NewKtopCmd()
		c.SetArgs([]string{})
		err := c.Execute()
		if err == nil || !strings.Contains(err.Error(), "invalid ui engine") {
			t.Fatalf("expected KTOP_UI=v3 to fail validation, got: %v", err)
		}
	})
}

func TestNewKtopCmd_PrefillValidation(t *testing.T) {
	t.Run("negative prefill flag fails fast", func(t *testing.T) {
		t.Setenv(userdir.EnvVar, t.TempDir())
		c := NewKtopCmd()
		c.SetArgs([]string{"--ui=v2", "--prefill=-5s"})
		err := c.Execute()
		if err == nil || !strings.Contains(err.Error(), "invalid --prefill") {
			t.Fatalf("expected invalid --prefill error, got: %v", err)
		}
		if got := ExitCode(err); got != ExitInvalidFlags {
			t.Fatalf("ExitCode(%v) = %d, want %d", err, got, ExitInvalidFlags)
		}
	})

	t.Run("invalid ui.prefill in config fails fast", func(t *testing.T) {
		tmpDir := t.TempDir()
		t.Setenv(userdir.EnvVar, tmpDir)
		cfgPath := filepath.Join(tmpDir, config.ConfigFileName)
		if err := os.WriteFile(cfgPath, []byte("ui:\n  prefill: notaduration\n"), 0o600); err != nil {
			t.Fatalf("write config file: %v", err)
		}
		c := NewKtopCmd()
		c.SetArgs([]string{"--ui=v2"})
		err := c.Execute()
		if err == nil || !strings.Contains(err.Error(), "invalid prefill") {
			t.Fatalf("expected invalid prefill config error, got: %v", err)
		}
	})
}

func TestWaitForMetricsServer(t *testing.T) {
	t.Run("succeeds after retry with exponential backoff", func(t *testing.T) {
		calls := 0
		var attempts []int
		var delays []time.Duration
		ok, skipped := waitForMetricsServer(
			context.Background(),
			func() error {
				calls++
				if calls < 3 {
					return errors.New("metrics-server unavailable")
				}
				return nil
			},
			3,
			5*time.Millisecond,
			btui.ConnectHooks{
				OnMetricsRetry: func(source string, attempt, maxRetries int, delay time.Duration) {
					attempts = append(attempts, attempt)
					delays = append(delays, delay)
				},
			},
		)
		if !ok || skipped {
			t.Fatalf("got ok=%v skipped=%v, want ok=true skipped=false", ok, skipped)
		}
		if len(attempts) != 2 || attempts[0] != 1 || attempts[1] != 2 {
			t.Fatalf("got attempts=%v, want [1 2]", attempts)
		}
		if delays[0] != 5*time.Millisecond || delays[1] != 10*time.Millisecond {
			t.Fatalf("got delays=%v, want [5ms 10ms]", delays)
		}
	})

	t.Run("exhausts retries and falls back", func(t *testing.T) {
		retries := 0
		ok, skipped := waitForMetricsServer(
			context.Background(),
			func() error { return errors.New("not found") },
			3,
			2*time.Millisecond,
			btui.ConnectHooks{
				OnMetricsRetry: func(string, int, int, time.Duration) { retries++ },
			},
		)
		if ok || skipped {
			t.Fatalf("got ok=%v skipped=%v, want false, false", ok, skipped)
		}
		if retries != 3 {
			t.Fatalf("got %d retries, want 3", retries)
		}
	})

	t.Run("early skip falls back immediately", func(t *testing.T) {
		skipCh := make(chan struct{}, 1)
		ok, skipped := waitForMetricsServer(
			context.Background(),
			func() error { return errors.New("not found") },
			3,
			2*time.Second,
			btui.ConnectHooks{
				OnMetricsRetry: func(string, int, int, time.Duration) {
					skipCh <- struct{}{}
				},
				SkipMetrics: skipCh,
			},
		)
		if ok || !skipped {
			t.Fatalf("got ok=%v skipped=%v, want false, true", ok, skipped)
		}
	})
}
