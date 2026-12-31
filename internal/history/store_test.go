package history

import (
	"testing"
	"time"

	"github.com/vladimirvivien/ktop/internal/snapshot"
)

func TestStore_PushWindowAndExtract(t *testing.T) {
	store := NewStore(5)
	base := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)

	for i := 0; i < 7; i++ {
		store.PushSnapshot(&snapshot.Snapshot{
			Timestamp: base.Add(time.Duration(i) * time.Minute),
			Summary: snapshot.SummaryData{
				AllocatableCPUMillis:   4000,
				UsageCPUMillis:         int64((i + 1) * 400),
				AllocatableMemoryBytes: 8000,
				UsageMemoryBytes:       int64((i + 1) * 500),
				NetworkRxRateBytesPerS: float64(i * 100),
			},
			Nodes: []snapshot.NodeData{
				{Name: "worker-1", AllocatableCPUMillis: 2000, UsageCPUMillis: int64((i + 1) * 200)},
				{Name: "worker-2", AllocatableCPUMillis: 2000, UsageCPUMillis: int64((i + 1) * 100)},
			},
		})
	}

	if store.Len() != 5 {
		t.Fatalf("Len() = %d, want 5 (ring eviction)", store.Len())
	}

	series := store.Extract(2*time.Minute, 2)
	if len(series.CPU) != 3 {
		t.Fatalf("expected 3 samples in trailing 2m window, got %d", len(series.CPU))
	}
	if series.PeakCPU < 69.9 || series.PeakCPU > 70.1 {
		t.Fatalf("PeakCPU = %.2f, want 70.0", series.PeakCPU)
	}
	if len(series.TopNodes) != 2 || series.TopNodes[0] != "worker-1" {
		t.Fatalf("unexpected TopNodes: %v", series.TopNodes)
	}
}

func TestStore_PodSeriesAndPruning(t *testing.T) {
	store := NewStore(10)
	base := time.Date(2026, 12, 31, 4, 0, 0, 0, time.UTC)

	for i := 0; i < 4; i++ {
		pods := []snapshot.PodData{
			{Namespace: "kube-system", Name: "metrics-server", UsageCPUMillis: int64(10 + i*5), UsageMemoryBytes: int64((20 + i*2) * 1024 * 1024)},
		}
		if i < 2 {
			pods = append(pods, snapshot.PodData{Namespace: "default", Name: "ephemeral-pod", UsageCPUMillis: 50, UsageMemoryBytes: 64 * 1024 * 1024})
		}
		store.PushSnapshot(&snapshot.Snapshot{
			Timestamp: base.Add(time.Duration(i) * 30 * time.Second),
			Pods:      pods,
		})
	}

	ps := store.ExtractPod("kube-system/metrics-server", 5*time.Minute)
	if len(ps.CPU) != 4 || ps.PeakCPU != 25 {
		t.Fatalf("ExtractPod metrics-server = len:%d peakCPU:%.0f, want len:4 peakCPU:25", len(ps.CPU), ps.PeakCPU)
	}
	if gone := store.ExtractPod("default/ephemeral-pod", 5*time.Minute); len(gone.CPU) != 0 {
		t.Fatalf("expected deleted pod history to be pruned, got %d samples", len(gone.CPU))
	}
}
