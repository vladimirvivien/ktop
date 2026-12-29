package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/vladimirvivien/ktop/internal/userdir"
	"github.com/vladimirvivien/ktop/prom"
)

func TestDefaultConfig(t *testing.T) {
	cfg := DefaultConfig()

	if cfg == nil {
		t.Fatal("Expected non-nil config")
	}

	// Verify source defaults
	if cfg.Source.Type != "prometheus" {
		t.Errorf("Expected default source 'prometheus', got '%s'", cfg.Source.Type)
	}

	// Verify Prometheus defaults
	if cfg.Prometheus.ScrapeInterval != 5*time.Second {
		t.Errorf("Expected default scrape interval 5s, got %v", cfg.Prometheus.ScrapeInterval)
	}

	if cfg.Prometheus.RetentionTime != 1*time.Hour {
		t.Errorf("Expected default retention time 1h, got %v", cfg.Prometheus.RetentionTime)
	}

	if cfg.Prometheus.MaxSamples != 10000 {
		t.Errorf("Expected default max samples 10000, got %d", cfg.Prometheus.MaxSamples)
	}

	// Verify default components
	expectedComponents := []prom.ComponentType{
		prom.ComponentKubelet,
		prom.ComponentCAdvisor,
	}

	if len(cfg.Prometheus.Components) != len(expectedComponents) {
		t.Errorf("Expected %d default components, got %d", len(expectedComponents), len(cfg.Prometheus.Components))
	}

	for i, expected := range expectedComponents {
		if cfg.Prometheus.Components[i] != expected {
			t.Errorf("Expected component %v at index %d, got %v", expected, i, cfg.Prometheus.Components[i])
		}
	}
}

func TestValidate_ValidMetricsServer(t *testing.T) {
	cfg := &Config{
		Source: SourceConfig{
			Type: "metrics-server",
		},
	}

	err := cfg.Validate()
	if err != nil {
		t.Errorf("Expected valid metrics-server config, got error: %v", err)
	}
}

func TestValidate_ValidPrometheus(t *testing.T) {
	cfg := &Config{
		Source: SourceConfig{
			Type: "prometheus",
		},
		Prometheus: PrometheusConfig{
			ScrapeInterval: 15 * time.Second,
			RetentionTime:  1 * time.Hour,
			MaxSamples:     10000,
			Components: []prom.ComponentType{
				prom.ComponentKubelet,
				prom.ComponentCAdvisor,
			},
		},
	}

	err := cfg.Validate()
	if err != nil {
		t.Errorf("Expected valid prometheus config, got error: %v", err)
	}
}

func TestValidate_InvalidSource(t *testing.T) {
	cfg := &Config{
		Source: SourceConfig{
			Type: "invalid-source",
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Error("Expected error for invalid source type")
	}

	expectedMsg := "invalid metrics source: invalid-source (valid: prom, prometheus, metrics-server, none)"
	if err != nil && err.Error() != expectedMsg {
		t.Errorf("Expected error message '%s', got '%s'", expectedMsg, err.Error())
	}
}

func TestValidate_InvalidScrapeInterval(t *testing.T) {
	cfg := &Config{
		Source: SourceConfig{
			Type: "prometheus",
		},
		Prometheus: PrometheusConfig{
			ScrapeInterval: 2 * time.Second, // Too short
			RetentionTime:  1 * time.Hour,
			MaxSamples:     10000,
			Components: []prom.ComponentType{
				prom.ComponentKubelet,
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Error("Expected error for scrape interval < 5s")
	}

	if err != nil && err.Error() != "prometheus-scrape-interval must be >= 5s, got 2s" {
		t.Errorf("Unexpected error message: %v", err)
	}
}

func TestValidate_InvalidRetention(t *testing.T) {
	cfg := &Config{
		Source: SourceConfig{
			Type: "prometheus",
		},
		Prometheus: PrometheusConfig{
			ScrapeInterval: 15 * time.Second,
			RetentionTime:  2 * time.Minute, // Too short
			MaxSamples:     10000,
			Components: []prom.ComponentType{
				prom.ComponentKubelet,
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Error("Expected error for retention < 5m")
	}

	if err != nil && err.Error() != "prometheus-retention must be >= 5m, got 2m0s" {
		t.Errorf("Unexpected error message: %v", err)
	}
}

func TestValidate_InvalidMaxSamples(t *testing.T) {
	cfg := &Config{
		Source: SourceConfig{
			Type: "prometheus",
		},
		Prometheus: PrometheusConfig{
			ScrapeInterval: 15 * time.Second,
			RetentionTime:  1 * time.Hour,
			MaxSamples:     50, // Too few
			Components: []prom.ComponentType{
				prom.ComponentKubelet,
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Error("Expected error for max samples < 100")
	}

	if err != nil && err.Error() != "prometheus-max-samples must be >= 100, got 50" {
		t.Errorf("Unexpected error message: %v", err)
	}
}

func TestValidate_EmptyComponents(t *testing.T) {
	cfg := &Config{
		Source: SourceConfig{
			Type: "prometheus",
		},
		Prometheus: PrometheusConfig{
			ScrapeInterval: 15 * time.Second,
			RetentionTime:  1 * time.Hour,
			MaxSamples:     10000,
			Components:     []prom.ComponentType{}, // Empty
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Error("Expected error for empty components")
	}

	if err != nil && err.Error() != "prometheus-components must not be empty" {
		t.Errorf("Unexpected error message: %v", err)
	}
}

func TestValidate_PrometheusFieldsIgnoredForMetricsServer(t *testing.T) {
	// When using metrics-server, prometheus config validation is skipped
	cfg := &Config{
		Source: SourceConfig{
			Type: "metrics-server",
		},
		Prometheus: PrometheusConfig{
			ScrapeInterval: 1 * time.Second, // Invalid, but should be ignored
			RetentionTime:  1 * time.Minute, // Invalid, but should be ignored
			MaxSamples:     10,              // Invalid, but should be ignored
			Components:     []prom.ComponentType{},
		},
	}

	err := cfg.Validate()
	if err != nil {
		t.Errorf("Expected validation to pass for metrics-server (prometheus config ignored), got error: %v", err)
	}
}

func TestParseComponents_Valid(t *testing.T) {
	testCases := []struct {
		name     string
		input    []string
		expected []prom.ComponentType
	}{
		{
			name:  "Single kubelet",
			input: []string{"kubelet"},
			expected: []prom.ComponentType{
				prom.ComponentKubelet,
			},
		},
		{
			name:  "All components",
			input: []string{"kubelet", "cadvisor", "apiserver", "etcd", "scheduler", "controller-manager", "kube-proxy"},
			expected: []prom.ComponentType{
				prom.ComponentKubelet,
				prom.ComponentCAdvisor,
				prom.ComponentAPIServer,
				prom.ComponentEtcd,
				prom.ComponentScheduler,
				prom.ComponentControllerManager,
				prom.ComponentKubeProxy,
			},
		},
		{
			name:  "Common subset",
			input: []string{"kubelet", "cadvisor", "apiserver"},
			expected: []prom.ComponentType{
				prom.ComponentKubelet,
				prom.ComponentCAdvisor,
				prom.ComponentAPIServer,
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := ParseComponents(tc.input)

			if err != nil {
				t.Fatalf("Expected no error, got: %v", err)
			}

			if len(result) != len(tc.expected) {
				t.Fatalf("Expected %d components, got %d", len(tc.expected), len(result))
			}

			for i, expected := range tc.expected {
				if result[i] != expected {
					t.Errorf("Expected component %v at index %d, got %v", expected, i, result[i])
				}
			}
		})
	}
}

func TestParseComponents_Invalid(t *testing.T) {
	testCases := []struct {
		name        string
		input       []string
		expectedErr string
	}{
		{
			name:        "Unknown component",
			input:       []string{"unknown"},
			expectedErr: "unknown component: unknown (valid: kubelet, cadvisor, apiserver, etcd, scheduler, controller-manager, kube-proxy)",
		},
		{
			name:        "Mixed valid and invalid",
			input:       []string{"kubelet", "invalid", "cadvisor"},
			expectedErr: "unknown component: invalid (valid: kubelet, cadvisor, apiserver, etcd, scheduler, controller-manager, kube-proxy)",
		},
		{
			name:        "Empty list",
			input:       []string{},
			expectedErr: "components list cannot be empty",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := ParseComponents(tc.input)

			if err == nil {
				t.Fatalf("Expected error, got nil (result: %v)", result)
			}

			if err.Error() != tc.expectedErr {
				t.Errorf("Expected error '%s', got '%s'", tc.expectedErr, err.Error())
			}
		})
	}
}

func TestComponentsToStrings(t *testing.T) {
	testCases := []struct {
		name     string
		input    []prom.ComponentType
		expected []string
	}{
		{
			name: "All components",
			input: []prom.ComponentType{
				prom.ComponentKubelet,
				prom.ComponentCAdvisor,
				prom.ComponentAPIServer,
				prom.ComponentEtcd,
				prom.ComponentScheduler,
				prom.ComponentControllerManager,
				prom.ComponentKubeProxy,
			},
			expected: []string{"kubelet", "cadvisor", "apiserver", "etcd", "scheduler", "controller-manager", "kube-proxy"},
		},
		{
			name: "Subset",
			input: []prom.ComponentType{
				prom.ComponentKubelet,
				prom.ComponentCAdvisor,
			},
			expected: []string{"kubelet", "cadvisor"},
		},
		{
			name:     "Empty",
			input:    []prom.ComponentType{},
			expected: []string{},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result := ComponentsToStrings(tc.input)

			if len(result) != len(tc.expected) {
				t.Fatalf("Expected %d strings, got %d", len(tc.expected), len(result))
			}

			for i, expected := range tc.expected {
				if result[i] != expected {
					t.Errorf("Expected string '%s' at index %d, got '%s'", expected, i, result[i])
				}
			}
		})
	}
}

func TestNormalizeMetricsSource(t *testing.T) {
	testCases := []struct {
		name     string
		input    string
		expected string
		wantErr  bool
	}{
		{name: "prometheus", input: "prometheus", expected: "prometheus", wantErr: false},
		{name: "prom alias", input: "prom", expected: "prometheus", wantErr: false},
		{name: "PROM uppercase", input: "PROM", expected: "prometheus", wantErr: false},
		{name: "Prometheus mixed case", input: "Prometheus", expected: "prometheus", wantErr: false},
		{name: "metrics-server", input: "metrics-server", expected: "metrics-server", wantErr: false},
		{name: "METRICS-SERVER uppercase", input: "METRICS-SERVER", expected: "metrics-server", wantErr: false},
		{name: "none", input: "none", expected: "none", wantErr: false},
		{name: "NONE uppercase", input: "NONE", expected: "none", wantErr: false},
		{name: "invalid", input: "invalid", expected: "", wantErr: true},
		{name: "empty", input: "", expected: "", wantErr: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := NormalizeMetricsSource(tc.input)

			if tc.wantErr {
				if err == nil {
					t.Errorf("Expected error for input '%s', got nil", tc.input)
				}
				return
			}

			if err != nil {
				t.Errorf("Unexpected error for input '%s': %v", tc.input, err)
				return
			}

			if result != tc.expected {
				t.Errorf("Expected '%s' for input '%s', got '%s'", tc.expected, tc.input, result)
			}
		})
	}
}

func TestValidate_NormalizesSource(t *testing.T) {
	// Test that Validate normalizes the source type
	cfg := &Config{
		Source: SourceConfig{
			Type: "prom", // alias
		},
		Prometheus: PrometheusConfig{
			ScrapeInterval: 15 * time.Second,
			RetentionTime:  1 * time.Hour,
			MaxSamples:     10000,
			Components: []prom.ComponentType{
				prom.ComponentKubelet,
			},
		},
	}

	err := cfg.Validate()
	if err != nil {
		t.Errorf("Expected valid config, got error: %v", err)
	}

	if cfg.Source.Type != "prometheus" {
		t.Errorf("Expected Source.Type to be normalized to 'prometheus', got '%s'", cfg.Source.Type)
	}
}

func TestParseComponents_RoundTrip(t *testing.T) {
	// Test that parsing and converting back yields the same result
	input := []string{"kubelet", "cadvisor", "apiserver"}

	components, err := ParseComponents(input)
	if err != nil {
		t.Fatalf("ParseComponents failed: %v", err)
	}

	output := ComponentsToStrings(components)

	if len(output) != len(input) {
		t.Fatalf("Expected %d strings after round trip, got %d", len(input), len(output))
	}

	for i, expected := range input {
		if output[i] != expected {
			t.Errorf("Round trip failed: expected '%s' at index %d, got '%s'", expected, i, output[i])
		}
	}
}

func TestDefaultAppConfig(t *testing.T) {
	cfg := DefaultAppConfig()
	if cfg == nil {
		t.Fatal("expected non-nil AppConfig")
	}

	if cfg.Metrics.Source != "prometheus" {
		t.Errorf("expected source prometheus, got %s", cfg.Metrics.Source)
	}
	if cfg.Metrics.ScrapeInterval != "5s" {
		t.Errorf("expected scrape_interval 5s, got %s", cfg.Metrics.ScrapeInterval)
	}
	if cfg.Metrics.Retention != "1h" {
		t.Errorf("expected retention 1h, got %s", cfg.Metrics.Retention)
	}
	if cfg.Metrics.MaxSamples != 10000 {
		t.Errorf("expected max_samples 10000, got %d", cfg.Metrics.MaxSamples)
	}
	if !slices.Equal(cfg.Metrics.Components, []string{"kubelet", "cadvisor"}) {
		t.Errorf("unexpected components: %v", cfg.Metrics.Components)
	}
	if cfg.Logging.Level != "info" || cfg.Logging.Format != "text" {
		t.Errorf("unexpected logging config: %+v", cfg.Logging)
	}
	if !slices.Equal(cfg.UI.Overview.NodeCols, DefaultNodeColumns) {
		t.Errorf("unexpected default node columns: %v", cfg.UI.Overview.NodeCols)
	}
	if !slices.Equal(cfg.UI.Overview.PodCols, DefaultPodColumns) {
		t.Errorf("unexpected default pod columns: %v", cfg.UI.Overview.PodCols)
	}
}

func TestNormalizeColumns(t *testing.T) {
	input := []string{" name ", "cpu", "  MEM  ", ""}
	expected := []string{"NAME", "CPU", "MEM"}
	got := NormalizeColumns(input)
	if !slices.Equal(got, expected) {
		t.Errorf("expected %v, got %v", expected, got)
	}
}

func TestAppConfig_LoadNonExistent(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv(userdir.EnvVar, tmpDir)

	cfg, err := LoadAppConfig()
	if err != nil {
		t.Fatalf("unexpected error on non-existent config: %v", err)
	}
	if cfg != nil {
		t.Fatalf("expected nil config when file does not exist, got %+v", cfg)
	}
}

func TestAppConfig_SaveAndLoadRoundTrip(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv(userdir.EnvVar, tmpDir)

	customCfg := &AppConfig{
		UI: UIConfig{
			Overview: OverviewUIConfig{
				NodeCols: []string{"NAME", "CPU", "MEM"},
				PodCols:  []string{"POD", "STATUS", "CPU"},
			},
		},
		Metrics: MetricsConfig{
			Source:         "metrics-server",
			ScrapeInterval: "10s",
			Retention:      "30m",
			MaxSamples:     5000,
			Components:     []string{"kubelet"},
		},
		Logging: LoggingConfig{
			Level:  "debug",
			Format: "json",
		},
	}

	if err := SaveAppConfig(customCfg); err != nil {
		t.Fatalf("SaveAppConfig failed: %v", err)
	}

	loaded, err := LoadAppConfig()
	if err != nil {
		t.Fatalf("LoadAppConfig failed: %v", err)
	}
	if loaded == nil {
		t.Fatal("expected non-nil loaded config")
	}

	if !slices.Equal(loaded.UI.Overview.NodeCols, []string{"NAME", "CPU", "MEM"}) {
		t.Errorf("node cols mismatch: %v", loaded.UI.Overview.NodeCols)
	}
	if !slices.Equal(loaded.UI.Overview.PodCols, []string{"POD", "STATUS", "CPU"}) {
		t.Errorf("pod cols mismatch: %v", loaded.UI.Overview.PodCols)
	}
	if loaded.Metrics.Source != "metrics-server" {
		t.Errorf("metrics source mismatch: %s", loaded.Metrics.Source)
	}
	if loaded.Logging.Level != "debug" || loaded.Logging.Format != "json" {
		t.Errorf("logging mismatch: %+v", loaded.Logging)
	}
}

func TestSaveOverviewColumns(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv(userdir.EnvVar, tmpDir)

	// Case 1: file does not exist initially -> creates with defaults + overridden columns
	if err := SaveOverviewColumns([]string{"NAME", "STATUS"}, nil); err != nil {
		t.Fatalf("SaveOverviewColumns failed: %v", err)
	}

	cfg, err := LoadAppConfig()
	if err != nil || cfg == nil {
		t.Fatalf("failed to load created config: %v", err)
	}

	if !slices.Equal(cfg.UI.Overview.NodeCols, []string{"NAME", "STATUS"}) {
		t.Errorf("expected node cols [NAME, STATUS], got %v", cfg.UI.Overview.NodeCols)
	}
	if !slices.Equal(cfg.UI.Overview.PodCols, DefaultPodColumns) {
		t.Errorf("expected default pod cols, got %v", cfg.UI.Overview.PodCols)
	}
	if cfg.Metrics.Source != "prometheus" {
		t.Errorf("expected default metrics source prometheus, got %s", cfg.Metrics.Source)
	}

	// Case 2: update pod columns only -> node columns & metrics preserved
	if err := SaveOverviewColumns(nil, []string{"NAMESPACE", "POD"}); err != nil {
		t.Fatalf("SaveOverviewColumns update failed: %v", err)
	}

	updated, err := LoadAppConfig()
	if err != nil || updated == nil {
		t.Fatalf("failed to load updated config: %v", err)
	}
	if !slices.Equal(updated.UI.Overview.NodeCols, []string{"NAME", "STATUS"}) {
		t.Errorf("node cols should be preserved: %v", updated.UI.Overview.NodeCols)
	}
	if !slices.Equal(updated.UI.Overview.PodCols, []string{"NAMESPACE", "POD"}) {
		t.Errorf("pod cols should be updated: %v", updated.UI.Overview.PodCols)
	}
}

func TestAppConfig_EmptyColumnsYAML(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv(userdir.EnvVar, tmpDir)

	yamlContent := []byte(`
ui:
  overview:
    node_cols: []
    pod_cols: []
metrics:
  source: prometheus
`)
	configFile := filepath.Join(tmpDir, ConfigFileName)
	if err := os.WriteFile(configFile, yamlContent, 0o600); err != nil {
		t.Fatalf("write temp config failed: %v", err)
	}

	cfg, err := LoadAppConfig()
	if err != nil {
		t.Fatalf("LoadAppConfig failed: %v", err)
	}
	if cfg == nil {
		t.Fatal("expected non-nil config")
	}
	if len(cfg.UI.Overview.NodeCols) != 0 || len(cfg.UI.Overview.PodCols) != 0 {
		t.Errorf("expected empty slices for node and pod cols, got %v and %v",
			cfg.UI.Overview.NodeCols, cfg.UI.Overview.PodCols)
	}
	if cfg.UI.Theme != "auto" || cfg.UI.ColorMode != "auto" {
		t.Errorf("expected empty UI theme/color_mode to default to auto, got theme=%q color_mode=%q",
			cfg.UI.Theme, cfg.UI.ColorMode)
	}
}

func TestAppConfig_ThemeDefaultsAndPreservation(t *testing.T) {
	def := DefaultAppConfig()
	if def.UI.Theme != "auto" || def.UI.ColorMode != "auto" {
		t.Fatalf("expected DefaultAppConfig theme/color_mode 'auto', got theme=%q color_mode=%q",
			def.UI.Theme, def.UI.ColorMode)
	}

	tmpDir := t.TempDir()
	t.Setenv(userdir.EnvVar, tmpDir)

	cfgPath := filepath.Join(tmpDir, ConfigFileName)
	yamlContent := []byte("ui:\n  theme: light\n  color_mode: \"256\"\n")
	if err := os.WriteFile(cfgPath, yamlContent, 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	loaded, err := LoadAppConfig()
	if err != nil {
		t.Fatalf("LoadAppConfig failed: %v", err)
	}
	if loaded.UI.Theme != "light" || loaded.UI.ColorMode != "256" {
		t.Fatalf("expected theme=light color_mode=256, got theme=%q color_mode=%q",
			loaded.UI.Theme, loaded.UI.ColorMode)
	}

	if err := SaveOverviewColumns([]string{"NAME", "CPU"}, nil); err != nil {
		t.Fatalf("SaveOverviewColumns failed: %v", err)
	}

	afterSave, err := LoadAppConfig()
	if err != nil {
		t.Fatalf("LoadAppConfig after SaveOverviewColumns failed: %v", err)
	}
	if afterSave.UI.Theme != "light" || afterSave.UI.ColorMode != "256" {
		t.Fatalf("expected SaveOverviewColumns to preserve theme/color_mode, got theme=%q color_mode=%q",
			afterSave.UI.Theme, afterSave.UI.ColorMode)
	}
}

func TestNormalizeThemeAndColorMode(t *testing.T) {
	themeCases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "auto", false},
		{"  AUTO ", "auto", false},
		{"dark", "dark", false},
		{"LIGHT", "light", false},
		{"ansi", "ansi", false},
		{"Monochrome", "monochrome", false},
		{"solarized", "", true},
	}
	for _, tc := range themeCases {
		got, err := NormalizeTheme(tc.in)
		if (err != nil) != tc.wantErr {
			t.Errorf("NormalizeTheme(%q) err=%v, wantErr=%v", tc.in, err, tc.wantErr)
			continue
		}
		if got != tc.want {
			t.Errorf("NormalizeTheme(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	modeCases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "auto", false},
		{"auto", "auto", false},
		{"TrueColor", "truecolor", false},
		{"256", "256", false},
		{"16", "16", false},
		{"none", "none", false},
		{"8bit", "", true},
	}
	for _, tc := range modeCases {
		got, err := NormalizeColorMode(tc.in)
		if (err != nil) != tc.wantErr {
			t.Errorf("NormalizeColorMode(%q) err=%v, wantErr=%v", tc.in, err, tc.wantErr)
			continue
		}
		if got != tc.want {
			t.Errorf("NormalizeColorMode(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestAppConfig_DefaultPageAndNormalizePage(t *testing.T) {
	def := DefaultAppConfig()
	if def.UI.DefaultPage != "overview" {
		t.Fatalf("expected DefaultAppConfig().UI.DefaultPage = 'overview', got %q", def.UI.DefaultPage)
	}

	tmpDir := t.TempDir()
	t.Setenv(userdir.EnvVar, tmpDir)
	cfgPath := filepath.Join(tmpDir, ConfigFileName)
	if err := os.WriteFile(cfgPath, []byte("ui:\n  default_page: overview\n"), 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	loaded, err := LoadAppConfig()
	if err != nil {
		t.Fatalf("LoadAppConfig failed: %v", err)
	}
	if loaded.UI.DefaultPage != "overview" {
		t.Fatalf("expected loaded UI.DefaultPage = 'overview', got %q", loaded.UI.DefaultPage)
	}

	if err := SaveOverviewColumns([]string{"NAME", "CPU"}, nil); err != nil {
		t.Fatalf("SaveOverviewColumns failed: %v", err)
	}
	afterSave, err := LoadAppConfig()
	if err != nil {
		t.Fatalf("LoadAppConfig after save failed: %v", err)
	}
	if afterSave.UI.DefaultPage != "overview" {
		t.Fatalf("expected SaveOverviewColumns to preserve UI.DefaultPage, got %q", afterSave.UI.DefaultPage)
	}

	pageCases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "overview", false},
		{" Overview ", "overview", false},
		{"workloads", "workloads", false},
		{" WORKLOADS ", "workloads", false},
		{"events", "events", false},
		{" EVENTS ", "events", false},
		{"storage", "storage", false},
		{" STORAGE ", "storage", false},
		{"network", "network", false},
		{" NETWORK ", "network", false},
		{"devices", "devices", false},
		{" DEVICES ", "devices", false},
		{"unknown", "", true},
	}
	for _, tc := range pageCases {
		got, err := NormalizePage(tc.in)
		if (err != nil) != tc.wantErr {
			t.Errorf("NormalizePage(%q) err=%v, wantErr=%v", tc.in, err, tc.wantErr)
			continue
		}
		if got != tc.want {
			t.Errorf("NormalizePage(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	ksmCases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "auto", false},
		{" AUTO ", "auto", false},
		{"off", "off", false},
		{"none", "off", false},
		{"disabled", "off", false},
		{"invalid", "", true},
	}
	for _, tc := range ksmCases {
		got, err := NormalizeKSMMode(tc.in)
		if (err != nil) != tc.wantErr {
			t.Errorf("NormalizeKSMMode(%q) err=%v, wantErr=%v", tc.in, err, tc.wantErr)
			continue
		}
		if got != tc.want {
			t.Errorf("NormalizeKSMMode(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}


func TestUIEngineAndAnimationsConfig(t *testing.T) {
	var uiCfg UIConfig
	if !uiCfg.AnimationsEnabled() {
		t.Fatalf("AnimationsEnabled() default = false, want true")
	}
	off := false
	uiCfg.Animations = &off
	if uiCfg.AnimationsEnabled() {
		t.Fatalf("AnimationsEnabled() with false = true, want false")
	}

	if got, err := NormalizeUIEngine(""); err != nil || got != "v1" {
		t.Fatalf("NormalizeUIEngine('') = (%q, %v), want (v1, nil)", got, err)
	}
	if got, err := NormalizeUIEngine("V2"); err != nil || got != "v2" {
		t.Fatalf("NormalizeUIEngine('V2') = (%q, %v), want (v2, nil)", got, err)
	}
	if _, err := NormalizeUIEngine("v3"); err == nil {
		t.Fatalf("expected error for invalid ui engine")
	}

	if _, err := NormalizePageForUI("nodes", "v1"); err == nil {
		t.Fatalf("expected nodes page to be rejected for v1")
	}
	if got, err := NormalizePageForUI("nodes", "v2"); err != nil || got != "nodes" {
		t.Fatalf("NormalizePageForUI(nodes, v2) = (%q, %v), want (nodes, nil)", got, err)
	}
	if got, err := NormalizePageForUI("pods", "v2"); err != nil || got != "pods" {
		t.Fatalf("NormalizePageForUI(pods, v2) = (%q, %v), want (pods, nil)", got, err)
	}
}

func TestParsePrefill(t *testing.T) {
	if d, err := ParsePrefill(""); err != nil || d != 0 {
		t.Fatalf("ParsePrefill('') = (%v, %v), want (0, nil)", d, err)
	}
	if d, err := ParsePrefill("15s"); err != nil || d != 15*time.Second {
		t.Fatalf("ParsePrefill('15s') = (%v, %v), want (15s, nil)", d, err)
	}
	if _, err := ParsePrefill("-5s"); err == nil {
		t.Fatal("expected error for negative prefill")
	}
	if _, err := ParsePrefill("bogus"); err == nil {
		t.Fatal("expected error for invalid prefill duration")
	}
}

func TestNormalizeOverviewMode(t *testing.T) {
	cases := map[string]string{
		"":          "charts",
		"charts":    "charts",
		"telemetry": "charts",
		"tables":    "tables",
		"classic":   "tables",
		"text":      "tables",
	}
	for in, want := range cases {
		got, err := NormalizeOverviewMode(in)
		if err != nil || got != want {
			t.Fatalf("NormalizeOverviewMode(%q) = (%q, %v), want (%q, nil)", in, got, err, want)
		}
	}
	if _, err := NormalizeOverviewMode("invalid"); err == nil {
		t.Fatal("expected error for invalid overview mode")
	}
}
