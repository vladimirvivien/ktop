<p align="center">
    <img src="./docs/images/ktop-logo.svg" alt="ktop" height="96">
</p>

<p align="left">
    <img src="./docs/images/ktop.png" alt="ktop">
</p>

A `top`-like tool for your Kubernetes cluster.

Following the tradition of Unix/Linux `top` tools, `ktop` is a tool that displays useful metrics information about nodes, pods, and other workload resources running in a Kubernetes cluster.

## Features

* **Six-Tab Cluster Workspace** - Switch directly across `[1] Overview`, `[2] Workloads`, `[3] Storage`, `[4] Network`, `[5] Events`, and `[6] Devices` with `1–6`, `<` / `>`, or `--page` and shared telemetry
* **Accelerators & DRA (`[6] Devices`)** - Monitor node extended-resource accelerators (`nvidia.com/gpu`, `amd.com/gpu`, `google.com/tpu`), Kubernetes Dynamic Resource Allocation (`resource.k8s.io/v1` `ResourceSlices`, `ResourceClaims`, `DeviceClasses`), and `kube-state-metrics` fallback claims
* **Interactive Table Controls** - Sort columns, filter live rows (`/`), customize visible columns (`=`), expand any panel full-screen (`x`), and keep selection memory across focus shifts
* **Expandable 3-Column Detail Cards & Modal Overlays** - Inspect Pod details and syntax-highlighted YAML in floating overlays with dimmed background scrims, and navigate uniform 3-column System, Pod, and Container cards with `←/→ (h/l)` and `[x]`
* **Pressure Stall Information (PSI) & CFS Throttling** - Cluster summary and node/pod stall percentages for CPU, memory, and I/O contention alongside container throttling rates
* **Direct Prometheus, KSM & SLI Scraping** - Collects kubelet, cAdvisor, `/metrics/slis`, `/metrics/probes`, and auto-discovered `kube-state-metrics` with consistent cluster RX/TX rates across Overview and Network tabs
* **Metrics Server & Graceful Degradation** - Automatically falls back to Metrics Server (`metrics.k8s.io/v1` with `v1beta1` fallback) or requests/limits without disrupting structural views
* **Zero Cluster Installation** - Runs locally using your kubeconfig; no cluster agents or server components needed
* **Streaming Container Logs** - View, follow, filter, wrap, and expand live container logs
* **Scriptable Non-Interactive Mode (`--noui`)** - Emit structured JSON or streaming JSONL snapshots and `0–100` `health_score` telemetry to `stdout` for CI gates and automation
* **Adaptive Terminal Themes** - Automatic dark/light detection, TrueColor/256/16-color/monochrome degradation, and `$NO_COLOR` compliance
* **Single Binary & Session State** - Rotating logs in `~/.ktop/ktop.log` and declarative defaults in `~/.ktop/config.yaml`

## Installation

### kubectl plugin

```bash
kubectl krew install ktop
kubectl ktop
```

Requires [krew](https://krew.sigs.k8s.io/docs/user-guide/setup/install/) plugin manager.

### Homebrew (macOS/Linux)

```bash
brew tap vladimirvivien/oss-tools
brew install ktop
```

### Go install

```bash
go install github.com/vladimirvivien/ktop@latest
```

### Binary download

Download prebuilt binary archives for Linux, macOS, and Windows (`.zip` and `.tar.gz`) from [GitHub Releases](https://github.com/vladimirvivien/ktop/releases/latest).

## Quick Start

With a valid kubeconfig file (`$KUBECONFIG` or `~/.kube/config`):

```bash
# Start ktop with default settings
ktop

# Use a specific context
ktop --context my-cluster

# Filter to a namespace or launch directly into a specific tab
ktop --namespace production
ktop --page workloads
ktop --page network
ktop --page devices

# Start with custom initial table sort orders and theme
ktop --sort-pods=-Memory --sort-nodes=+Name --theme dark

# Use Prometheus or Metrics Server explicitly
ktop --metrics-source=prometheus
ktop --metrics-source=metrics-server

# Run headless and emit a single JSON snapshot
ktop --noui | jq .

# Gate a CI pipeline on the cluster health score
ktop --noui --quiet | jq -e '.summary.health_score >= 80'

# Stream JSONL snapshots every 5s over a 30s window
ktop --noui -d 30s -i 5s -o jsonl --quiet
```

Press `?` inside ktop at any time to open the keyboard shortcuts reference.

## Configuration & Session Logs

`ktop` stores state and diagnostic data under `~/.ktop/`:

- `~/.ktop/config.yaml` — Declarative user preferences for default metrics sources, customized table column subsets, and UI theme (`ui.theme`, `ui.color_mode`).
- `~/.ktop/ktop.log` — Automatic rotating diagnostic session log (retained up to 5 backups, 10MB each).

## Documentation

> See [ktop's documentation site](https://vladimirvivien.github.io/ktop/) for complete guides, CLI references, and architecture details.
