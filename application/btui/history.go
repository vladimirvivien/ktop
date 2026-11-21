package btui

import (
	"math"
	"sort"
	"time"

	"github.com/vladimirvivien/ktop/internal/snapshot"
)

const maxHistorySamples = 1800 // 1h at 2s intervals

// SamplePoint captures one timestamped cluster + per-node telemetry point.
type SamplePoint struct {
	Timestamp  time.Time
	CPUPct     float64
	MemPct     float64
	NetRxBps   float64
	NetTxBps   float64
	DiskRdBps  float64
	DiskWrBps  float64
	NodeCPUPct map[string]float64
	NodeMemPct map[string]float64
}

// HistoryStore holds a bounded rolling window of cluster telemetry samples.
type HistoryStore struct {
	points []SamplePoint
}

// NewHistoryStore constructs an empty rolling history buffer.
func NewHistoryStore() *HistoryStore {
	return &HistoryStore{
		points: make([]SamplePoint, 0, 256),
	}
}

// Push appends a sample point, evicting oldest entries beyond maxHistorySamples.
func (h *HistoryStore) Push(pt SamplePoint) {
	if len(h.points) >= maxHistorySamples {
		copy(h.points, h.points[1:])
		h.points[len(h.points)-1] = pt
		return
	}
	h.points = append(h.points, pt)
}

// PushSnapshot converts a live Snapshot into a SamplePoint and appends it.
func (h *HistoryStore) PushSnapshot(snap *snapshot.Snapshot) {
	if snap == nil {
		return
	}
	pt := SamplePoint{
		Timestamp:  snap.Timestamp,
		CPUPct:     ratioPct(float64(snap.Summary.UsageCPUMillis), float64(snap.Summary.AllocatableCPUMillis)),
		MemPct:     ratioPct(float64(snap.Summary.UsageMemoryBytes), float64(snap.Summary.AllocatableMemoryBytes)),
		NetRxBps:   snap.Summary.NetworkRxRateBytesPerS,
		NetTxBps:   snap.Summary.NetworkTxRateBytesPerS,
		DiskRdBps:  snap.Summary.DiskReadRateBytesPerS,
		DiskWrBps:  snap.Summary.DiskWriteRateBytesPerS,
		NodeCPUPct: make(map[string]float64, len(snap.Nodes)),
		NodeMemPct: make(map[string]float64, len(snap.Nodes)),
	}
	if pt.Timestamp.IsZero() {
		pt.Timestamp = time.Now()
	}
	for _, n := range snap.Nodes {
		pt.NodeCPUPct[n.Name] = ratioPct(float64(n.UsageCPUMillis), float64(n.AllocatableCPUMillis))
		pt.NodeMemPct[n.Name] = ratioPct(float64(n.UsageMemoryBytes), float64(n.AllocatableMemoryBytes))
	}
	h.Push(pt)
}

// WindowSlice returns all samples within the trailing duration window.
func (h *HistoryStore) WindowSlice(window time.Duration) []SamplePoint {
	if len(h.points) == 0 {
		return nil
	}
	latest := h.points[len(h.points)-1].Timestamp
	cutoff := latest.Add(-window)
	idx := sort.Search(len(h.points), func(i int) bool {
		return !h.points[i].Timestamp.Before(cutoff)
	})
	if idx >= len(h.points) {
		return h.points[len(h.points)-1:]
	}
	return h.points[idx:]
}

// SeriesSet holds extracted chart series for a selected time window.
type SeriesSet struct {
	CPU      []float64
	Mem      []float64
	NetRx    []float64
	NetTx    []float64
	DiskRd   []float64
	DiskWr   []float64
	PeakCPU  float64
	PeakMem  float64
	PeakRx   float64
	PeakTx   float64
	PeakRd   float64
	PeakWr   float64
	NodeCPU  map[string][]float64
	NodeMem  map[string][]float64
	TopNodes []string
}

// Extract builds ready-to-render slices and peaks for the given window.
func (h *HistoryStore) Extract(window time.Duration) SeriesSet {
	pts := h.WindowSlice(window)
	out := SeriesSet{
		CPU:     make([]float64, len(pts)),
		Mem:     make([]float64, len(pts)),
		NetRx:   make([]float64, len(pts)),
		NetTx:   make([]float64, len(pts)),
		DiskRd:  make([]float64, len(pts)),
		DiskWr:  make([]float64, len(pts)),
		NodeCPU: make(map[string][]float64),
		NodeMem: make(map[string][]float64),
	}
	if len(pts) == 0 {
		return out
	}

	// Pick up to 4 most-active nodes from the latest point.
	latest := pts[len(pts)-1]
	type nodeRank struct {
		name  string
		score float64
	}
	ranks := make([]nodeRank, 0, len(latest.NodeCPUPct))
	for name, cpu := range latest.NodeCPUPct {
		ranks = append(ranks, nodeRank{name: name, score: cpu + latest.NodeMemPct[name]*0.5})
	}
	sort.Slice(ranks, func(i, j int) bool {
		if ranks[i].score != ranks[j].score {
			return ranks[i].score > ranks[j].score
		}
		return ranks[i].name < ranks[j].name
	})
	limit := min(4, len(ranks))
	out.TopNodes = make([]string, 0, limit)
	for i := 0; i < limit; i++ {
		name := ranks[i].name
		out.TopNodes = append(out.TopNodes, name)
		out.NodeCPU[name] = make([]float64, len(pts))
		out.NodeMem[name] = make([]float64, len(pts))
	}

	for i, pt := range pts {
		out.CPU[i] = pt.CPUPct
		out.Mem[i] = pt.MemPct
		out.NetRx[i] = pt.NetRxBps
		out.NetTx[i] = pt.NetTxBps
		out.DiskRd[i] = pt.DiskRdBps
		out.DiskWr[i] = pt.DiskWrBps

		out.PeakCPU = math.Max(out.PeakCPU, pt.CPUPct)
		out.PeakMem = math.Max(out.PeakMem, pt.MemPct)
		out.PeakRx = math.Max(out.PeakRx, pt.NetRxBps)
		out.PeakTx = math.Max(out.PeakTx, pt.NetTxBps)
		out.PeakRd = math.Max(out.PeakRd, pt.DiskRdBps)
		out.PeakWr = math.Max(out.PeakWr, pt.DiskWrBps)

		for _, name := range out.TopNodes {
			out.NodeCPU[name][i] = pt.NodeCPUPct[name]
			out.NodeMem[name][i] = pt.NodeMemPct[name]
		}
	}
	return out
}

func ratioPct(used, total float64) float64 {
	if total <= 0 {
		return 0
	}
	return math.Max(0, math.Min(100, (used/total)*100))
}
