package btui

import (
	"math"
	"time"

	"github.com/vladimirvivien/ktop/internal/history"
	"github.com/vladimirvivien/ktop/internal/snapshot"
)

// DemoGenerator synthesizes realistic cluster snapshots and rolling history
// for clusterless visual verification (--ui=v2 --demo).
type DemoGenerator struct {
	step int
}

// NewDemoGenerator initializes a DemoGenerator and pre-populates 1 hour of
// smooth telemetry into hist so 5m, 15m, and 1h charts span full width immediately.
func NewDemoGenerator(hist *history.Store) (*DemoGenerator, *snapshot.Snapshot) {
	g := &DemoGenerator{}
	now := time.Now()
	const seedCount = 1799
	for i := seedCount; i >= 1; i-- {
		ts := now.Add(-time.Duration(i) * 2 * time.Second)
		hist.Push(g.sampleAt(seedCount-i, ts))
	}
	g.step = seedCount
	snap := g.NextSnapshot(now)
	hist.PushSnapshot(snap)
	return g, snap
}

func (g *DemoGenerator) sampleAt(idx int, ts time.Time) history.SamplePoint {
	t := float64(idx) * 0.045
	burst := 0.0
	if mod := idx % 140; mod >= 95 && mod <= 125 {
		phase := float64(mod-95) / 30.0
		burst = 28.0 * math.Sin(phase*math.Pi)
	}
	cpuPct := clampFloat(38.0+14.0*math.Sin(t*0.55)+7.0*math.Cos(t*1.35)+burst, 10, 94)
	memPct := clampFloat(54.0+9.0*math.Sin(t*0.23+0.8)+4.5*math.Sin(t*0.75)+burst*0.25, 24, 89)
	netRx := clampFloat(1_450_000+900_000*math.Sin(t*0.9)+600_000*math.Abs(math.Cos(t*1.7))+burst*65_000, 120_000, 6_500_000)
	netTx := clampFloat(520_000+340_000*math.Cos(t*0.75)+210_000*math.Abs(math.Sin(t*1.5))+burst*28_000, 60_000, 3_200_000)
	diskRd := clampFloat(280_000+220_000*math.Abs(math.Sin(t*0.6))+180_000*math.Abs(math.Cos(t*1.9)), 30_000, 3_800_000)
	diskWr := clampFloat(1_600_000+850_000*math.Abs(math.Cos(t*0.5))+burst*85_000, 90_000, 7_200_000)

	return history.SamplePoint{
		Timestamp: ts,
		CPUPct:    cpuPct,
		MemPct:    memPct,
		NetRxBps:  netRx,
		NetTxBps:  netTx,
		DiskRdBps: diskRd,
		DiskWrBps: diskWr,
		NodeCPUPct: map[string]float64{
			"control-plane-1": clampFloat(cpuPct*0.55+3.0*math.Sin(t), 6, 85),
			"worker-us-1a":    clampFloat(cpuPct*1.32+5.0*math.Cos(t*1.1), 14, 96),
			"worker-us-1b":    clampFloat(cpuPct*1.02+6.0*math.Sin(t*0.8+1.2), 10, 92),
			"worker-gpu-1c":   clampFloat(cpuPct*1.18+7.0*math.Cos(t*0.6+0.5), 12, 95),
			"worker-spot-1d":  clampFloat(cpuPct*0.35+2.0*math.Sin(t*0.4), 4, 55),
		},
		NodeMemPct: map[string]float64{
			"control-plane-1": clampFloat(memPct*0.72+2.0*math.Sin(t*0.4), 18, 86),
			"worker-us-1a":    clampFloat(memPct*1.22+3.0*math.Cos(t*0.5), 28, 94),
			"worker-us-1b":    clampFloat(memPct*0.98+2.5*math.Sin(t*0.3+1.0), 22, 90),
			"worker-gpu-1c":   clampFloat(memPct*1.14+3.5*math.Cos(t*0.4+2.1), 26, 92),
			"worker-spot-1d":  clampFloat(memPct*0.46+1.5*math.Sin(t*0.2), 14, 60),
		},
	}
}

// NextSnapshot advances the synthetic cluster by one tick and returns an immutable Snapshot.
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
			KubeletVersion:          "v1.37.2",
			OSImage:                 "Ubuntu 24.04.2 LTS",
			Architecture:            "amd64",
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
			Namespace:              "ai",
			Name:                   "vllm-inference-0",
			Status:                 "Running",
			Node:                   "worker-gpu-1c",
			IP:                     "10.244.3.12",
			TimeSince:              "4d",
			RequestedCPUMillis:     1000,
			RequestedMemoryBytes:   2 * 1024 * 1024 * 1024,
			UsageCPUMillis:         gpuCPU,
			UsageMemoryBytes:       cacheMem,
			ReadyContainers:        1,
			TotalContainers:        1,
			CPUThrottledPct:        1.8,
			ResourceClaims:         []string{"gpu-l4-claim"},
			NodePSIKernelSupported: true,
			Containers: []snapshot.ContainerData{
				{Name: "vllm", UsageCPUMillis: gpuCPU, UsageMemBytes: cacheMem, CPUThrottledPct: 1.8},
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
	}

	events := &snapshot.EventsData{
		Summary: snapshot.EventsSummaryData{
			Total:          3,
			WarningCount:   2,
			NormalCount:    1,
			TopReason:      "BackOff",
			TopReasonCount: 14,
		},
		Items: []snapshot.EventData{
			{
				Namespace:         "payments",
				Name:              "crash-worker.1",
				Type:              "Warning",
				Reason:            "BackOff",
				Message:           "Back-off restarting failed container worker in pod crash-worker-7c8f9b-x9k2m_payments",
				InvolvedKind:      "Pod",
				InvolvedNamespace: "payments",
				InvolvedName:      "crash-worker-7c8f9b-x9k2m",
				Count:             14,
				LastSeen:          now.Add(-90 * time.Second),
			},
			{
				Namespace:    "default",
				Name:         "worker-us-1a.1",
				Type:         "Warning",
				Reason:       "NodeHasMemoryPressure",
				Message:      "Node worker-us-1a status is now: NodeHasMemoryPressure",
				InvolvedKind: "Node",
				InvolvedName: "worker-us-1a",
				Count:        2,
				LastSeen:     now.Add(-3 * time.Minute),
			},
			{
				Namespace:         "prod",
				Name:              "api-server.1",
				Type:              "Normal",
				Reason:            "Scheduled",
				Message:           "Successfully assigned prod/api-server-6d8f9c-7x2kp to worker-us-1a",
				InvolvedKind:      "Pod",
				InvolvedNamespace: "prod",
				InvolvedName:      "api-server-6d8f9c-7x2kp",
				Count:             1,
				LastSeen:          now.Add(-48 * time.Hour),
			},
		},
	}

	return &snapshot.Snapshot{
		Timestamp: now,
		Cluster: snapshot.ClusterInfo{
			Context:           "demo-cluster",
			KubernetesVersion: "v1.37.2",
			MetricsSource:     "prometheus",
			Ready:             true,
		},
		Summary: snapshot.SummaryData{
			HealthScore:            healthScore,
			Uptime:                 now.Add(-14*24*time.Hour - 6*time.Hour),
			NodesReady:             len(nodes),
			NodesCount:             len(nodes),
			Namespaces:             6,
			PodsRunning:            45,
			PodsAvailable:          46,
			NodePressureCount:      1,
			ImagesCount:            18,
			VolumesInUse:           15,
			DeploymentsTotal:       11,
			DeploymentsReady:       10,
			DaemonSetsDesired:      5,
			DaemonSetsReady:        5,
			StatefulSetsReady:      3,
			JobsCount:              2,
			CronJobsCount:          3,
			PVCount:                6,
			PVCCount:               6,
			AllocatableCPUMillis:   totalAllocCPU,
			AllocatableMemoryBytes: totalAllocMem,
			RequestedCPUMillis:     totalReqCPU,
			RequestedMemoryBytes:   totalReqMem,
			UsageCPUMillis:         totalUsageCPU,
			UsageMemoryBytes:       totalUsageMem,
			HasUsageCPU:            true,
			HasUsageMemory:         true,
			ContainerCount:         58,
			ContainerRestarts:      16,
			CrashLoopPods:          1,
			NetworkRxRateBytesPerS: pt.NetRxBps,
			NetworkTxRateBytesPerS: pt.NetTxBps,
			DiskReadRateBytesPerS:  pt.DiskRdBps,
			DiskWriteRateBytesPerS: pt.DiskWrBps,
			AvgNodeCPUStallPct:     cpuStall,
			AvgNodeMemStallPct:     memStall,
			AvgNodeIOStallPct:      ioStall,
			SLIAvailable:           true,
			KSMAvailable:           true,
		},
		Nodes:  nodes,
		Pods:   pods,
		Events: events,
		Workloads: &snapshot.WorkloadsData{
			HasMetrics: true,
			Deployments: []snapshot.DeploymentData{
				{Namespace: "prod", Name: "api-server", Desired: 3, Ready: 3, Updated: 3, Available: 3, Age: "14d", Status: "Ready", Strategy: "RollingUpdate", UsageCPUMillis: apiCPU, UsageMemBytes: 412 * 1024 * 1024, HasUsageCPU: true, HasUsageMem: true},
				{Namespace: "prod", Name: "web-frontend", Desired: 2, Ready: 2, Updated: 2, Available: 2, Age: "5d", Status: "Ready", Strategy: "RollingUpdate", UsageCPUMillis: webCPU, UsageMemBytes: 248 * 1024 * 1024, HasUsageCPU: true, HasUsageMem: true},
				{Namespace: "payments", Name: "crash-worker", Desired: 1, Ready: 0, Updated: 1, Unavailable: 1, Age: "38m", Status: "Degraded", Strategy: "RollingUpdate", UsageCPUMillis: 18, UsageMemBytes: 64 * 1024 * 1024, HasUsageCPU: true, HasUsageMem: true},
			},
			StatefulSets: []snapshot.StatefulSetData{
				{Namespace: "ai", Name: "vllm-inference", Desired: 1, Ready: 1, Current: 1, Updated: 1, Age: "4d", Status: "Ready", ServiceName: "vllm-headless", UsageCPUMillis: gpuCPU, UsageMemBytes: cacheMem, HasUsageCPU: true, HasUsageMem: true},
				{Namespace: "data", Name: "redis-primary", Desired: 3, Ready: 3, Current: 3, Updated: 3, Age: "14d", Status: "Ready", ServiceName: "redis", UsageCPUMillis: 240, UsageMemBytes: 640 * 1024 * 1024, HasUsageCPU: true, HasUsageMem: true},
			},
			DaemonSets: []snapshot.DaemonSetData{
				{Namespace: "kube-system", Name: "kube-proxy", Desired: 5, Current: 5, Ready: 5, UpToDate: 5, Available: 5, Age: "14d", Status: "Ready", UsageCPUMillis: 110, UsageMemBytes: 180 * 1024 * 1024, HasUsageCPU: true, HasUsageMem: true},
				{Namespace: "monitoring", Name: "node-exporter", Desired: 5, Current: 5, Ready: 5, UpToDate: 5, Available: 5, Age: "14d", Status: "Ready", UsageCPUMillis: 85, UsageMemBytes: 140 * 1024 * 1024, HasUsageCPU: true, HasUsageMem: true},
			},
			Jobs: []snapshot.JobData{
				{Namespace: "batch", Name: "nightly-rollup-2891", CompletionsDesired: 1, HasCompletions: true, Succeeded: 1, Age: "3h", Status: "Complete", Owner: "CronJob/nightly-rollup"},
				{Namespace: "batch", Name: "index-rebuild-94", CompletionsDesired: 1, HasCompletions: true, Active: 1, Age: "12m", Status: "Running"},
			},
		},
		Governance: &snapshot.GovernanceData{
			Available: true,
			HPAs: []snapshot.HPAData{
				{Namespace: "prod", Name: "api-server-hpa", TargetKind: "Deployment", TargetName: "api-server", MinReplicas: 2, MaxReplicas: 10, CurrentReplicas: 3, DesiredReplicas: 3},
			},
			PDBs: []snapshot.PDBData{
				{Namespace: "prod", Name: "api-server-pdb", CurrentHealthy: 3, DesiredHealthy: 2, ExpectedPods: 3, DisruptionsAllowed: 1},
			},
		},
		Storage: &snapshot.StorageData{
			Summary: snapshot.StorageSummaryData{
				PVCsBound:              3,
				PVCsPending:            0,
				PVCsTotal:              3,
				PVsBound:               3,
				PVsAvailable:           1,
				PVsTotal:               4,
				StorageClasses:         2,
				HighFillCount:          1,
				TotalCapacityBytes:     160 * 1024 * 1024 * 1024,
				TotalUsedBytes:         98 * 1024 * 1024 * 1024,
				DiskReadRateBytesPerS:  pt.DiskRdBps,
				DiskWriteRateBytesPerS: pt.DiskWrBps,
			},
			PVCs: []snapshot.PVCData{
				{Namespace: "data", Name: "redis-wal-0", Status: "Bound", StorageClass: "fast-ssd", VolumeName: "pv-fast-01", AccessModes: []string{"RWO"}, CapacityBytes: 50 * 1024 * 1024 * 1024, UsedBytes: 44 * 1024 * 1024 * 1024, AvailableBytes: 6 * 1024 * 1024 * 1024, FillPct: 88.4, InodesTotal: 3276800, InodesUsed: 842100, InodesUsedPct: 25.7, HasUsage: true, HasInodes: true, CreationTime: now.Add(-14 * 24 * time.Hour), Age: "14d"},
				{Namespace: "ai", Name: "vllm-weights", Status: "Bound", StorageClass: "nvme-local", VolumeName: "pv-nvme-02", AccessModes: []string{"ROX"}, CapacityBytes: 100 * 1024 * 1024 * 1024, UsedBytes: 52 * 1024 * 1024 * 1024, AvailableBytes: 48 * 1024 * 1024 * 1024, FillPct: 52.0, InodesTotal: 6553600, InodesUsed: 18400, InodesUsedPct: 0.3, HasUsage: true, HasInodes: true, CreationTime: now.Add(-4 * 24 * time.Hour), Age: "4d"},
				{Namespace: "prod", Name: "audit-logs", Status: "Bound", StorageClass: "standard", VolumeName: "pv-std-03", AccessModes: []string{"RWO"}, CapacityBytes: 10 * 1024 * 1024 * 1024, UsedBytes: 2 * 1024 * 1024 * 1024, AvailableBytes: 8 * 1024 * 1024 * 1024, FillPct: 20.0, HasUsage: true, CreationTime: now.Add(-7 * 24 * time.Hour), Age: "7d"},
			},
			PVs: []snapshot.PVData{
				{Name: "pv-fast-01", Status: "Bound", CapacityBytes: 50 * 1024 * 1024 * 1024, AccessModes: []string{"RWO"}, ReclaimPolicy: "Retain", StorageClass: "fast-ssd", ClaimRef: "data/redis-wal-0", CreationTime: now.Add(-14 * 24 * time.Hour), Age: "14d"},
				{Name: "pv-nvme-02", Status: "Bound", CapacityBytes: 100 * 1024 * 1024 * 1024, AccessModes: []string{"ROX"}, ReclaimPolicy: "Retain", StorageClass: "nvme-local", ClaimRef: "ai/vllm-weights", CreationTime: now.Add(-4 * 24 * time.Hour), Age: "4d"},
				{Name: "pv-std-03", Status: "Bound", CapacityBytes: 10 * 1024 * 1024 * 1024, AccessModes: []string{"RWO"}, ReclaimPolicy: "Delete", StorageClass: "standard", ClaimRef: "prod/audit-logs", CreationTime: now.Add(-7 * 24 * time.Hour), Age: "7d"},
				{Name: "pv-spare-04", Status: "Available", CapacityBytes: 20 * 1024 * 1024 * 1024, AccessModes: []string{"RWO"}, ReclaimPolicy: "Retain", StorageClass: "standard", CreationTime: now.Add(-20 * 24 * time.Hour), Age: "20d"},
			},
		},
		Network: &snapshot.NetworkData{
			Summary: snapshot.NetworkSummaryData{
				ServicesTotal:          4,
				ZeroEndpointServices:   1,
				IngressesTotal:         2,
				ClusterRxRateBytesPerS: pt.NetRxBps,
				ClusterTxRateBytesPerS: pt.NetTxBps,
				HasMetrics:             true,
			},
			Services: []snapshot.ServiceData{
				{Namespace: "prod", Name: "api-server-svc", Type: "ClusterIP", ClusterIP: "10.96.10.14", Ports: "80/TCP,443/TCP", ReadyEndpoints: 3, TotalEndpoints: 3, HasEndpoints: true, CreationTime: now.Add(-14 * 24 * time.Hour), Age: "14d"},
				{Namespace: "prod", Name: "web-frontend-svc", Type: "LoadBalancer", ClusterIP: "10.96.10.22", ExternalIP: "192.0.2.40", Ports: "443/TCP", ReadyEndpoints: 2, TotalEndpoints: 2, HasEndpoints: true, CreationTime: now.Add(-5 * 24 * time.Hour), Age: "5d"},
				{Namespace: "payments", Name: "orphan-webhook-svc", Type: "ClusterIP", ClusterIP: "10.96.44.9", Ports: "8080/TCP", ReadyEndpoints: 0, TotalEndpoints: 0, HasEndpoints: true, HasEndpointAlert: true, CreationTime: now.Add(-38 * time.Minute), Age: "38m"},
				{Namespace: "ai", Name: "vllm-headless", Type: "ClusterIP", ClusterIP: "None", Ports: "8000/TCP", ReadyEndpoints: 1, TotalEndpoints: 1, HasEndpoints: true, CreationTime: now.Add(-4 * 24 * time.Hour), Age: "4d"},
			},
			Ingresses: []snapshot.IngressData{
				{Namespace: "prod", Name: "api-ingress", ClassName: "nginx", Hosts: []string{"api.example.internal"}, Address: "192.0.2.40", Ports: "80,443", CreationTime: now.Add(-14 * 24 * time.Hour), Age: "14d"},
				{Namespace: "prod", Name: "web-ingress", ClassName: "nginx", Hosts: []string{"app.example.internal", "status.example.internal"}, Address: "192.0.2.40", Ports: "80,443", CreationTime: now.Add(-5 * 24 * time.Hour), Age: "5d"},
			},
		},
		Devices: &snapshot.DevicesData{
			Summary: snapshot.DevicesSummaryData{
				AcceleratorsAllocated: 1,
				AcceleratorsTotal:     4,
				ExtendedAllocated:     1,
				ExtendedTotal:         2,
				DRASlices:             1,
				DRADevicesTotal:       2,
				DRADevicesAllocated:   1,
				ClaimsBound:           1,
				ClaimsTotal:           1,
				AcceleratorPods:       1,
				DeviceClasses:         1,
				DRAAvailable:          true,
			},
			Pools: []snapshot.DevicePoolData{
				{Name: "worker-gpu-1c-l4-slice", Source: "DRA", NodeName: "worker-gpu-1c", Resource: "gpu.nvidia.com", Pool: "worker-gpu-1c/l4", Generation: 1, Allocated: 1, Total: 2, Status: "Ready", Devices: []string{"gpu-0", "gpu-1"}, Age: "9d"},
				{Name: "worker-gpu-1c", Source: "Extended", NodeName: "worker-gpu-1c", Resource: "nvidia.com/gpu", Pool: "extended", Allocated: 1, Total: 2, Status: "Ready", Age: "9d"},
			},
			Consumers: []snapshot.DeviceConsumerData{
				{Namespace: "ai", Name: "gpu-l4-claim", Type: "ResourceClaim", Source: "DRA", ResourceClass: "nvidia-l4", Driver: "gpu.nvidia.com", PodName: "vllm-inference-0", Consumers: []string{"vllm-inference-0"}, NodeName: "worker-gpu-1c", Devices: "gpu-0", RequestedCount: 1, AllocatedCount: 1, Status: "Allocated", Age: "4d"},
			},
			DeviceClasses: []snapshot.DeviceClassData{
				{Name: "nvidia-l4", ExtendedResourceName: "nvidia.com/gpu", SelectorCount: 1, Age: "14d"},
			},
		},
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
