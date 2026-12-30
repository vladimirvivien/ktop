package collector

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/vladimirvivien/ktop/internal/snapshot"
	"github.com/vladimirvivien/ktop/k8s"
	"github.com/vladimirvivien/ktop/metrics"
	"github.com/vladimirvivien/ktop/views/model"
)

// WarmupWaiter is optionally implemented by metrics sources (such as Prometheus)
// that need initial scrape cycles before rate metrics are available.
type WarmupWaiter interface {
	WaitForWarmup(ctx context.Context) error
}

// K8sSnapshotProvider implements SnapshotProvider on top of *k8s.Client and
// an optional metrics.MetricsSource.
type K8sSnapshotProvider struct {
	mu                sync.RWMutex
	k8sC              *k8s.Client
	metricsSource     metrics.MetricsSource
	warmupTimeout     time.Duration
	skipMetricsWarmup bool
	lifecycleCtx      context.Context
	builder           *snapshot.Builder
}

// NewK8sSnapshotProvider constructs a synchronous snapshot provider backed by k8sC.
func NewK8sSnapshotProvider(k8sC *k8s.Client, metricsSource metrics.MetricsSource, warmupTimeout time.Duration) *K8sSnapshotProvider {
	return &K8sSnapshotProvider{
		k8sC:          k8sC,
		metricsSource: metricsSource,
		warmupTimeout: warmupTimeout,
		builder:       snapshot.NewBuilder(),
	}
}

// SetSkipMetricsWarmup configures WaitReady to return right after informer cache
// sync without blocking for initial Prometheus scrape cycles (used by interactive
// TUI mode when --prefill=0 so the dashboard opens immediately).
func (p *K8sSnapshotProvider) SetSkipMetricsWarmup(skip bool) {
	p.skipMetricsWarmup = skip
}

// SetLifecycleContext sets the long-lived context governing Kubernetes informer
// watchers started by WaitReady so a shorter warmup deadline never terminates
// active watches.
func (p *K8sSnapshotProvider) SetLifecycleContext(ctx context.Context) {
	p.lifecycleCtx = ctx
}

// SetMetricsSource atomically updates the active metrics backend on both the
// snapshot provider and the underlying Kubernetes controller (e.g. when falling
// back to nil/none after metrics-server disconnects mid-session).
func (p *K8sSnapshotProvider) SetMetricsSource(src metrics.MetricsSource) {
	p.mu.Lock()
	p.metricsSource = src
	p.mu.Unlock()
	if p.k8sC != nil {
		p.k8sC.Controller().SetMetricsSource(src)
	}
}

func (p *K8sSnapshotProvider) getMetricsSource() metrics.MetricsSource {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.metricsSource
}

// WaitReady starts Kubernetes informers and waits for core caches to sync, then
// waits for metrics source warmup if supported.
func (p *K8sSnapshotProvider) WaitReady(ctx context.Context) error {
	ctrl := p.k8sC.Controller()
	src := p.getMetricsSource()
	ctrl.SetMetricsSource(src)

	syncTimeout := p.warmupTimeout
	if syncTimeout <= 0 {
		syncTimeout = 20 * time.Second
	}
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining > 0 && remaining < syncTimeout {
			syncTimeout = remaining
		}
	}

	informerCtx := p.lifecycleCtx
	if informerCtx == nil {
		informerCtx = ctx
	}

	if err := ctrl.StartInformers(informerCtx, 30*time.Second, syncTimeout); err != nil {
		return err
	}

	if !p.skipMetricsWarmup && src != nil {
		if waiter, ok := src.(WarmupWaiter); ok {
			warmupCtx, warmupCancel := context.WithTimeout(ctx, syncTimeout)
			err := waiter.WaitForWarmup(warmupCtx)
			warmupCancel()
			if err != nil {
				return fmt.Errorf("waiting for metrics warmup: %w", err)
			}
		}
	}

	if p.skipMetricsWarmup {
		// Fire initial KSM/SLI scrapes asynchronously so interactive startup is instant.
		go func() {
			enrichCtx, enrichCancel := context.WithTimeout(informerCtx, 2500*time.Millisecond)
			defer enrichCancel()
			var wg sync.WaitGroup
			if ksmCol := ctrl.KSMCollector(); ksmCol != nil && ksmCol.Enabled() {
				wg.Add(1)
				go func() {
					defer wg.Done()
					ksmCol.ScrapeOnce(enrichCtx)
				}()
			}
			if sliCol := ctrl.SLICollector(); sliCol != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					sliCol.ScrapeOnce(enrichCtx)
				}()
			}
			wg.Wait()
		}()
		return nil
	}

	// Best-effort initial KSM and SLI/Probe scrape (bounded, silent on error)
	var wg sync.WaitGroup
	enrichCtx, enrichCancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer enrichCancel()
	if ksmCol := ctrl.KSMCollector(); ksmCol != nil && ksmCol.Enabled() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ksmCol.ScrapeOnce(enrichCtx)
		}()
	}
	if sliCol := ctrl.SLICollector(); sliCol != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sliCol.ScrapeOnce(enrichCtx)
		}()
	}
	wg.Wait()

	return nil
}

// Capture builds a point-in-time Snapshot from synced informers and metrics.
func (p *K8sSnapshotProvider) Capture(ctx context.Context) (*snapshot.Snapshot, error) {
	ctrl := p.k8sC.Controller()

	summary, err := ctrl.BuildClusterSummary(ctx)
	if err != nil {
		return nil, err
	}
	nodes, err := ctrl.GetNodeModels(ctx)
	if err != nil {
		return nil, err
	}
	pods, err := ctrl.GetPodModels(ctx)
	if err != nil {
		return nil, err
	}
	workloadsSnap, err := ctrl.GetWorkloadsSnapshot(ctx)
	var workloadsPtr *model.WorkloadsSnapshot
	if err == nil {
		workloadsPtr = &workloadsSnap
	}
	eventsSnap, err := ctrl.GetEventsSnapshot(ctx, k8s.AllNamespaces, k8s.DefaultSnapshotEventsLimit)
	var eventsPtr *model.EventsSnapshot
	if err == nil {
		eventsPtr = &eventsSnap
	}
	storageSnap, err := ctrl.GetStorageSnapshot(ctx)
	var storagePtr *model.StorageSnapshot
	if err == nil {
		storagePtr = &storageSnap
	}
	networkSnap, err := ctrl.GetNetworkSnapshot(ctx)
	var networkPtr *model.NetworkSnapshot
	if err == nil {
		networkPtr = &networkSnap
	}

	devicesSnap, err := ctrl.GetDevicesSnapshot(ctx)
	var devicesPtr *model.DevicesSnapshot
	if err == nil {
		devicesPtr = &devicesSnap
	}

	src := p.getMetricsSource()

	var podMetrics []*metrics.PodMetrics
	if src != nil {
		pm, err := src.GetAllPodMetrics(ctx)
		if err == nil {
			podMetrics = pm
		}
	}

	var podVolUsages map[string][]snapshot.PodVolumeUsageData
	if vsp, ok := src.(metrics.VolumeStatsProvider); ok {
		if volStats, err := vsp.GetAllVolumeStats(ctx); err == nil && len(volStats) > 0 {
			if rawPods, err := ctrl.GetPodList(ctx); err == nil {
				podVolUsages = make(map[string][]snapshot.PodVolumeUsageData)
				for _, rp := range rawPods {
					if rp == nil || len(rp.Spec.Volumes) == 0 {
						continue
					}
					seen := make(map[string]struct{})
					var usages []snapshot.PodVolumeUsageData
					for _, vol := range rp.Spec.Volumes {
						if vol.PersistentVolumeClaim == nil {
							continue
						}
						claim := vol.PersistentVolumeClaim.ClaimName
						if claim == "" {
							continue
						}
						if _, dup := seen[claim]; dup {
							continue
						}
						seen[claim] = struct{}{}
						st, found := volStats[rp.Namespace+"/"+claim]
						usages = append(usages, snapshot.PodVolumeUsageData{
							PVCName:       claim,
							UsedBytes:     st.UsedBytes,
							CapacityBytes: st.CapacityBytes,
							FillPct:       st.UsedPct,
							HasUsage:      found && st.HasBytes,
						})
					}
					if len(usages) > 0 {
						podVolUsages[rp.Namespace+"/"+rp.Name] = usages
					}
				}
			}
		}
	}

	var podNetErrs map[string]metrics.NetworkErrorRates
	if nep, ok := src.(metrics.NetworkErrorsProvider); ok {
		podNetErrs = make(map[string]metrics.NetworkErrorRates)
		for _, pm := range pods {
			rates, err := nep.GetPodNetworkErrorRates(ctx, pm.Namespace, pm.Name)
			if err != nil {
				continue
			}
			if rates.RxDroppedPerSec > 0 || rates.TxDroppedPerSec > 0 || rates.RxErrorsPerSec > 0 || rates.TxErrorsPerSec > 0 {
				podNetErrs[pm.Namespace+"/"+pm.Name] = rates
			}
		}
	}

	metricsSourceName := "none"
	if src != nil {
		if info := src.GetSourceInfo(); info.Type != "" {
			metricsSourceName = info.Type
		}
	}

	return p.builder.Build(ctx, snapshot.BuildInput{
		Cluster: snapshot.ClusterInfo{
			Context:           p.k8sC.ClusterContext(),
			KubernetesVersion: p.k8sC.GetServerVersion(),
			MetricsSource:     metricsSourceName,
			Ready:             true,
			PSIBeta:           !p.k8sC.PSIVersionOK(),
		},
		Summary:          summary,
		Nodes:            nodes,
		Pods:             pods,
		PodMetrics:       podMetrics,
		Workloads:        workloadsPtr,
		Events:           eventsPtr,
		Storage:          storagePtr,
		Network:          networkPtr,
		Devices:          devicesPtr,
		PodVolumeUsages:  podVolUsages,
		PodNetworkErrors: podNetErrs,
		KSM:              ctrl.GetKSMSnapshot(),
		SLI:              ctrl.GetSLISnapshot(),
	})
}
