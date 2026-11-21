package btui

import (
	"math"
	"time"

	"github.com/vladimirvivien/ktop/internal/snapshot"
)

// DemoGenerator synthesizes realistic cluster snapshots and rolling history
// for clusterless visual prototyping and showcases (--ui=v2 --demo).
type DemoGenerator struct {
	step int
}

// NewDemoGenerator initializes a DemoGenerator and pre-populates 1 hour of
// smooth, realistic cluster telemetry into history.
func NewDemoGenerator(history *HistoryStore) (*DemoGenerator, *snapshot.Snapshot) {
	g := &DemoGenerator{}
	now := time.Now()
	// Pre-seed 1h at 2s cadence (1800 samples) so 5m, 15m, and 1h charts all span full width.
	const seedCount = 1799
	for i := seedCount; i >= 1; i-- {
		ts := now.Add(-time.Duration(i) * 2 * time.Second)
		pt := g.sampleAt(seedCount-i, ts)
		history.Push(pt)
	}
	g.step = seedCount
	snap := g.NextSnapshot(now)
	history.PushSnapshot(snap)
	return g, snap
}

func (g *DemoGenerator) sampleAt(idx int, ts time.Time) SamplePoint {
	t := float64(idx) * 0.045
	burst := 0.0
	if mod := idx % 140; mod >= 95 && mod <= 125 {
		phase := float64(mod-95) / 30.0
		burst = 28.0 * math.Sin(phase*math.Pi)
	}
	cpuBase := 38.0 + 14.0*math.Sin(t*0.55) + 7.0*math.Cos(t*1.35) + burst
	cpuPct := clampFloat(cpuBase, 10, 94)

	memBase := 54.0 + 9.0*math.Sin(t*0.23+0.8) + 4.5*math.Sin(t*0.75) + burst*0.25
	memPct := clampFloat(memBase, 24, 89)

	netRx := clampFloat(1_450_000+900_000*math.Sin(t*0.9)+600_000*math.Abs(math.Cos(t*1.7))+burst*65_000, 120_000, 6_500_000)
	netTx := clampFloat(520_000+340_000*math.Cos(t*0.75)+210_000*math.Abs(math.Sin(t*1.5))+burst*28_000, 60_000, 3_200_000)
	diskRd := clampFloat(280_000+220_000*math.Abs(math.Sin(t*0.6))+180_000*math.Abs(math.Cos(t*1.9)), 30_000, 3_800_000)
	diskWr := clampFloat(1_600_000+850_000*math.Abs(math.Cos(t*0.5))+burst*85_000, 90_000, 7_200_000)

	nCP := clampFloat(cpuPct*0.55+3.0*math.Sin(t), 6, 85)
	n1a := clampFloat(cpuPct*1.32+5.0*math.Cos(t*1.1), 14, 96)
	n1b := clampFloat(cpuPct*1.02+6.0*math.Sin(t*0.8+1.2), 10, 92)
	n1c := clampFloat(cpuPct*1.18+7.0*math.Cos(t*0.6+0.5), 12, 95)
	n1d := clampFloat(cpuPct*0.35+2.0*math.Sin(t*0.4), 4, 55)

	mCP := clampFloat(memPct*0.72+2.0*math.Sin(t*0.4), 18, 86)
	m1a := clampFloat(memPct*1.22+3.0*math.Cos(t*0.5), 28, 94)
	m1b := clampFloat(memPct*0.98+2.5*math.Sin(t*0.3+1.0), 22, 90)
	m1c := clampFloat(memPct*1.14+3.5*math.Cos(t*0.4+2.1), 26, 92)
	m1d := clampFloat(memPct*0.46+1.5*math.Sin(t*0.2), 14, 60)

	return SamplePoint{
		Timestamp: ts,
		CPUPct:    cpuPct,
		MemPct:    memPct,
		NetRxBps:  netRx,
		NetTxBps:  netTx,
		DiskRdBps: diskRd,
		DiskWrBps: diskWr,
		NodeCPUPct: map[string]float64{
			"control-plane-1": nCP,
			"worker-us-1a":    n1a,
			"worker-us-1b":    n1b,
			"worker-gpu-1c":   n1c,
			"worker-spot-1d":  n1d,
		},
		NodeMemPct: map[string]float64{
			"control-plane-1": mCP,
			"worker-us-1a":    m1a,
			"worker-us-1b":    m1b,
			"worker-gpu-1c":   m1c,
			"worker-spot-1d":  m1d,
		},
	}
}

// NextSnapshot advances the synthetic cluster by one tick and returns a Snapshot.
func (g *DemoGenerator) NextSnapshot(now time.Time) *snapshot.Snapshot {
	g.step++
	pt := g.sampleAt(g.step, now)

	const nodeAllocCPU int64 = 4000
	const nodeAllocMem int64 = 8 * 1024 * 1024 * 1024

	type nodeSpec struct {
		name      string
		roles     []string
		ctrl      bool
		ip        string
		age       string
		pods      int
		vols      int
		reqCPU    int64
		reqMemGi  int64
		cordon    bool
		pressures []string
		psiMul    float64
	}
	specs := []nodeSpec{
		{"control-plane-1", []string{"control-plane"}, true, "10.0.0.10", "14d", 9, 2, 1650, 3, false, nil, 0.45},
		{"worker-us-1a", []string{"worker"}, false, "10.0.0.11", "14d", 16, 6, 3100, 6, false, []string{"MemoryPressure"}, 1.55},
		{"worker-us-1b", []string{"worker"}, false, "10.0.0.12", "14d", 12, 4, 2350, 4, false, nil, 0.95},
		{"worker-gpu-1c", []string{"worker", "gpu"}, false, "10.0.0.13", "9d", 7, 3, 2800, 5, false, nil, 1.25},
		{"worker-spot-1d", []string{"worker", "spot"}, false, "10.0.0.14", "2d", 2, 0, 650, 1, true, nil, 0.20},
	}

	cpuStall := clampFloat(2.1+(pt.CPUPct-30.0)*0.16, 0.3, 28.0)
	memStall := clampFloat(0.4+(pt.MemPct-48.0)*0.09, 0.1, 14.0)
	ioStall := clampFloat(1.1+(pt.DiskWrBps/3_000_000.0)*2.4, 0.2, 18.0)
	apiThrot := clampFloat(1.8+(pt.CPUPct-28.0)*0.22, 0.4, 34.0)

	nodes := make([]snapshot.NodeData, 0, len(specs))
	var totalAllocCPU, totalAllocMem, totalReqCPU, totalReqMem, totalUsageCPU, totalUsageMem int64
	for _, sp := range specs {
		uCPU := int64(pt.NodeCPUPct[sp.name] / 100.0 * float64(nodeAllocCPU))
		uMem := int64(pt.NodeMemPct[sp.name] / 100.0 * float64(nodeAllocMem))
		rMem := sp.reqMemGi * 1024 * 1024 * 1024
		totalAllocCPU += nodeAllocCPU
		totalAllocMem += nodeAllocMem
		totalReqCPU += sp.reqCPU
		totalReqMem += rMem
		totalUsageCPU += uCPU
		totalUsageMem += uMem

		nodes = append(nodes, snapshot.NodeData{
			Name:                    sp.name,
			Roles:                   sp.roles,
			Controller:              sp.ctrl,
			Status:                  "Ready",
			Pressures:               sp.pressures,
			TimeSinceStart:          sp.age,
			InternalIP:              sp.ip,
			PodsCount:               sp.pods,
			ContainerImagesCount:    18,
			VolumesInUse:            sp.vols,
			Unschedulable:           sp.cordon,
			KubeletVersion:          "v1.35.0",
			OSImage:                 "Ubuntu 24.04.2 LTS",
			Architecture:            "arm64",
			ContainerRuntimeVersion: "containerd://2.0.4",
			AllocatableCPUMillis:    nodeAllocCPU,
			AllocatableMemoryBytes:  nodeAllocMem,
			RequestedCPUMillis:      sp.reqCPU,
			RequestedMemoryBytes:    rMem,
			UsageCPUMillis:          uCPU,
			UsageMemoryBytes:        uMem,
			HasUsageCPU:             true,
			HasUsageMemory:          true,
			PSIKernelSupported:      true,
			PSI: snapshot.PSIData{
				CPUStallPct: cpuStall * sp.psiMul,
				MemStallPct: memStall * sp.psiMul,
				IOStallPct:  ioStall * sp.psiMul,
			},
		})
	}

	healthScore := 92
	if pt.CPUPct > 72 {
		healthScore = 81
	} else if pt.CPUPct > 58 {
		healthScore = 87
	}

	apiCPU := int64(420 + pt.CPUPct*8.5)
	webCPU := int64(260 + pt.CPUPct*5.2)
	ingCPU := int64(180 + pt.CPUPct*3.8)
	gpuCPU := int64(540 + pt.CPUPct*6.4)
	cacheMem := int64(680*1024*1024 + int64(pt.MemPct*4.5)*1024*1024)

	pods := []snapshot.PodData{
		{
			Namespace:              "payments",
			Name:                   "crash-worker-7c8f9b-x9k2m",
			Status:                 "CrashLoopBackOff",
			Node:                   "worker-us-1a",
			IP:                     "10.244.1.41",
			TimeSince:              "38m",
			RequestedCPUMillis:     250,
			RequestedMemoryBytes:   256 * 1024 * 1024,
			UsageCPUMillis:         18,
			UsageMemoryBytes:       64 * 1024 * 1024,
			ReadyContainers:        0,
			TotalContainers:        1,
			Restarts:               14,
			NodePSIKernelSupported: true,
			Containers: []snapshot.ContainerData{
				{Name: "worker", UsageCPUMillis: 18, UsageMemBytes: 64 * 1024 * 1024, RestartCount: 14},
			},
		},
		{
			Namespace:              "prod",
			Name:                   "api-server-6d8f9c-7x2kp",
			Status:                 "Running",
			Node:                   "worker-us-1a",
			IP:                     "10.244.1.18",
			TimeSince:              "2d",
			RequestedCPUMillis:     500,
			RequestedMemoryBytes:   512 * 1024 * 1024,
			UsageCPUMillis:         apiCPU,
			UsageMemoryBytes:       412 * 1024 * 1024,
			ReadyContainers:        2,
			TotalContainers:        2,
			CPUThrottledPct:        apiThrot,
			NodePSIKernelSupported: true,
			PSI:                    snapshot.PSIData{CPUStallPct: cpuStall * 1.1},
			Containers: []snapshot.ContainerData{
				{Name: "api", UsageCPUMillis: apiCPU - 40, UsageMemBytes: 340 * 1024 * 1024, CPUThrottledPct: apiThrot},
				{Name: "envoy", UsageCPUMillis: 40, UsageMemBytes: 72 * 1024 * 1024, CPUThrottledPct: 0.4},
			},
		},
		{
			Namespace:              "data",
			Name:                   "redis-primary-0",
			Status:                 "Running",
			Node:                   "worker-us-1a",
			IP:                     "10.244.1.24",
			TimeSince:              "14d",
			RequestedCPUMillis:     300,
			RequestedMemoryBytes:   1024 * 1024 * 1024,
			UsageCPUMillis:         ingCPU,
			UsageMemoryBytes:       cacheMem,
			ReadyContainers:        1,
			TotalContainers:        1,
			CPUThrottledPct:        1.2,
			NodePSIKernelSupported: true,
			Containers: []snapshot.ContainerData{
				{Name: "redis", UsageCPUMillis: ingCPU, UsageMemBytes: cacheMem, CPUThrottledPct: 1.2},
			},
		},
		{
			Namespace:              "prod",
			Name:                   "web-frontend-5b9d4-q4m8p",
			Status:                 "Running",
			Node:                   "worker-us-1b",
			IP:                     "10.244.2.15",
			TimeSince:              "5d",
			RequestedCPUMillis:     400,
			RequestedMemoryBytes:   256 * 1024 * 1024,
			UsageCPUMillis:         webCPU,
			UsageMemoryBytes:       248 * 1024 * 1024,
			ReadyContainers:        1,
			TotalContainers:        1,
			CPUThrottledPct:        apiThrot * 0.45,
			NodePSIKernelSupported: true,
			Containers: []snapshot.ContainerData{
				{Name: "frontend", UsageCPUMillis: webCPU, UsageMemBytes: 248 * 1024 * 1024, CPUThrottledPct: apiThrot * 0.45},
			},
		},
		{
			Namespace:              "analytics",
			Name:                   "batch-indexer-28910-j8k1p",
			Status:                 "Running",
			Node:                   "worker-us-1b",
			IP:                     "10.244.2.33",
			TimeSince:              "11m",
			RequestedCPUMillis:     500,
			RequestedMemoryBytes:   512 * 1024 * 1024,
			UsageCPUMillis:         int64(290 + pt.CPUPct*4.1),
			UsageMemoryBytes:       384 * 1024 * 1024,
			ReadyContainers:        1,
			TotalContainers:        1,
			CPUThrottledPct:        2.4,
			NodePSIKernelSupported: true,
			Containers: []snapshot.ContainerData{
				{Name: "indexer", UsageCPUMillis: int64(290 + pt.CPUPct*4.1), UsageMemBytes: 384 * 1024 * 1024, CPUThrottledPct: 2.4},
			},
		},
		{
			Namespace:              "ml",
			Name:                   "embed-worker-8f4d2-m3r9x",
			Status:                 "Running",
			Node:                   "worker-gpu-1c",
			IP:                     "10.244.3.12",
			TimeSince:              "3d",
			RequestedCPUMillis:     1000,
			RequestedMemoryBytes:   2048 * 1024 * 1024,
			UsageCPUMillis:         gpuCPU,
			UsageMemoryBytes:       1620 * 1024 * 1024,
			ReadyContainers:        1,
			TotalContainers:        1,
			CPUThrottledPct:        apiThrot * 0.65,
			NodePSIKernelSupported: true,
			Containers: []snapshot.ContainerData{
				{Name: "inference", UsageCPUMillis: gpuCPU, UsageMemBytes: 1620 * 1024 * 1024, CPUThrottledPct: apiThrot * 0.65},
			},
		},
		{
			Namespace:              "kube-system",
			Name:                   "kube-apiserver-control-plane-1",
			Status:                 "Running",
			Node:                   "control-plane-1",
			IP:                     "10.0.0.10",
			TimeSince:              "14d",
			RequestedCPUMillis:     250,
			RequestedMemoryBytes:   512 * 1024 * 1024,
			UsageCPUMillis:         145,
			UsageMemoryBytes:       410 * 1024 * 1024,
			ReadyContainers:        1,
			TotalContainers:        1,
			NodePSIKernelSupported: true,
			Containers: []snapshot.ContainerData{
				{Name: "kube-apiserver", UsageCPUMillis: 145, UsageMemBytes: 410 * 1024 * 1024},
			},
		},
		{
			Namespace:              "kube-system",
			Name:                   "coredns-7c65d6cfc9-p8x2k",
			Status:                 "Running",
			Node:                   "control-plane-1",
			IP:                     "10.244.0.4",
			TimeSince:              "14d",
			RequestedCPUMillis:     100,
			RequestedMemoryBytes:   70 * 1024 * 1024,
			UsageCPUMillis:         12,
			UsageMemoryBytes:       28 * 1024 * 1024,
			ReadyContainers:        1,
			TotalContainers:        1,
			NodePSIKernelSupported: true,
			Containers: []snapshot.ContainerData{
				{Name: "coredns", UsageCPUMillis: 12, UsageMemBytes: 28 * 1024 * 1024},
			},
		},
		{
			Namespace:              "kube-system",
			Name:                   "kube-proxy-spot-1d",
			Status:                 "Running",
			Node:                   "worker-spot-1d",
			IP:                     "10.0.0.14",
			TimeSince:              "2d",
			RequestedCPUMillis:     50,
			RequestedMemoryBytes:   64 * 1024 * 1024,
			UsageCPUMillis:         14,
			UsageMemoryBytes:       42 * 1024 * 1024,
			ReadyContainers:        1,
			TotalContainers:        1,
			NodePSIKernelSupported: true,
			Containers: []snapshot.ContainerData{
				{Name: "kube-proxy", UsageCPUMillis: 14, UsageMemBytes: 42 * 1024 * 1024},
			},
		},
	}

	return &snapshot.Snapshot{
		Timestamp: now,
		Cluster: snapshot.ClusterInfo{
			Context:           "prod-us-east-demo",
			KubernetesVersion: "v1.35.0",
			MetricsSource:     "prometheus",
			Ready:             true,
		},
		Summary: snapshot.SummaryData{
			HealthScore:            healthScore,
			Uptime:                 now.Add(-(14*24 + 6) * time.Hour),
			NodesReady:             5,
			NodesCount:             5,
			NodePressureCount:      1,
			Namespaces:             8,
			PodsRunning:            44,
			PodsAvailable:          46,
			ImagesCount:            72,
			DeploymentsTotal:       8,
			DeploymentsReady:       7,
			DaemonSetsDesired:      5,
			DaemonSetsReady:        5,
			StatefulSetsReady:      2,
			JobsCount:              2,
			PVCount:                6,
			PVCCount:               6,
			VolumesInUse:           15,
			AllocatableCPUMillis:   totalAllocCPU,
			AllocatableMemoryBytes: totalAllocMem,
			RequestedCPUMillis:     totalReqCPU,
			RequestedMemoryBytes:   totalReqMem,
			UsageCPUMillis:         totalUsageCPU,
			UsageMemoryBytes:       totalUsageMem,
			HasUsageCPU:            true,
			HasUsageMemory:         true,
			ContainerCount:         74,
			ContainerRestarts:      16,
			CrashLoopPods:          1,
			OOMKillCount:           0,
			NetworkRxRateBytesPerS: pt.NetRxBps,
			NetworkTxRateBytesPerS: pt.NetTxBps,
			DiskReadRateBytesPerS:  pt.DiskRdBps,
			DiskWriteRateBytesPerS: pt.DiskWrBps,
			AvgNodeCPUStallPct:     cpuStall,
			AvgNodeMemStallPct:     memStall,
			AvgNodeIOStallPct:      ioStall,
		},
		Nodes: nodes,
		Pods:  pods,
	}
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
