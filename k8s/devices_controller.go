package k8s

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/vladimirvivien/ktop/views/model"
	corev1 "k8s.io/api/core/v1"
	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/tools/cache"
)

func (c *Controller) notifyDevicesChanged() {
	if c.devicesNotifyCh == nil {
		return
	}
	select {
	case c.devicesNotifyCh <- struct{}{}:
	default:
	}
}

func (c *Controller) setupDevicesHandler(ctx context.Context, handlerFunc RefreshDevicesFunc) {
	if handlerFunc == nil {
		return
	}

	handlers := cache.ResourceEventHandlerFuncs{
		AddFunc:    func(any) { c.notifyDevicesChanged() },
		UpdateFunc: func(any, any) { c.notifyDevicesChanged() },
		DeleteFunc: func(any) { c.notifyDevicesChanged() },
	}
	if c.nodeInformer != nil {
		_, _ = c.nodeInformer.Informer().AddEventHandler(handlers)
	}
	if c.podInformer != nil {
		_, _ = c.podInformer.Informer().AddEventHandler(handlers)
	}
	if c.resourceSliceInformer != nil {
		_, _ = c.resourceSliceInformer.Informer().AddEventHandler(handlers)
	}
	if c.resourceClaimInformer != nil {
		_, _ = c.resourceClaimInformer.Informer().AddEventHandler(handlers)
	}
	if c.deviceClassInformer != nil {
		_, _ = c.deviceClassInformer.Informer().AddEventHandler(handlers)
	}

	refresh := func() {
		if c.healthTracker != nil && c.healthTracker.IsDisconnected() {
			return
		}
		snap, err := c.GetDevicesSnapshot(ctx)
		if err != nil {
			if ctx.Err() == nil {
				slog.Debug("devices refresh skipped", "error", err)
			}
			return
		}
		if err := handlerFunc(ctx, snap); err != nil && ctx.Err() == nil {
			slog.Debug("devices refresh handler failed", "error", err)
		}
	}

	go func() {
		refresh()
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				refresh()
			case <-c.devicesNotifyCh:
				refresh()
			}
		}
	}()
}

// GetDevicesSnapshot gathers node extended-resource accelerators, DRA ResourceSlices,
// ResourceClaims, DeviceClasses, and KSM claim associations into a normalized DevicesSnapshot.
func (c *Controller) GetDevicesSnapshot(ctx context.Context) (model.DevicesSnapshot, error) {
	if ctx != nil && ctx.Err() != nil {
		return model.DevicesSnapshot{}, ctx.Err()
	}

	extAllocByNodeRes := make(map[string]map[string]int64)
	podNodeByKey := make(map[string]string)
	podClaimRefs := make(map[string][]string)
	var consumers []model.DeviceConsumerModel

	if c.podInformer != nil {
		pods, err := c.podInformer.Lister().List(labels.Everything())
		if err != nil {
			return model.DevicesSnapshot{}, err
		}
		for _, pod := range pods {
			if pod == nil {
				continue
			}
			podKey := pod.Namespace + "/" + pod.Name
			if pod.Spec.NodeName != "" {
				podNodeByKey[podKey] = pod.Spec.NodeName
			}

			seenPodClaims := make(map[string]struct{})
			recordPodClaim := func(claimName *string) {
				if claimName == nil || *claimName == "" {
					return
				}
				claimKey := pod.Namespace + "/" + *claimName
				if _, dup := seenPodClaims[claimKey]; dup {
					return
				}
				seenPodClaims[claimKey] = struct{}{}
				podClaimRefs[claimKey] = appendUniqueString(podClaimRefs[claimKey], pod.Name)
			}
			for _, rc := range pod.Spec.ResourceClaims {
				recordPodClaim(rc.ResourceClaimName)
			}
			for _, rcs := range pod.Status.ResourceClaimStatuses {
				recordPodClaim(rcs.ResourceClaimName)
			}

			ext := model.ExtractPodExtendedResources(pod)
			if len(ext) == 0 {
				continue
			}
			resNames := make([]string, 0, len(ext))
			for resName := range ext {
				resNames = append(resNames, resName)
			}
			slices.Sort(resNames)

			podStatus := derivePodConsumerStatus(pod)
			age := model.FormatAge(pod.CreationTimestamp)
			for _, resName := range resNames {
				qty := ext[resName]
				var allocQty int64
				if pod.Spec.NodeName != "" {
					allocQty = qty
					nodeRes := extAllocByNodeRes[pod.Spec.NodeName]
					if nodeRes == nil {
						nodeRes = make(map[string]int64)
						extAllocByNodeRes[pod.Spec.NodeName] = nodeRes
					}
					nodeRes[resName] += qty
				}
				consumers = append(consumers, model.DeviceConsumerModel{
					Namespace:      pod.Namespace,
					Name:           pod.Name,
					Type:           model.DeviceConsumerTypePod,
					Source:         model.DeviceSourceExtended,
					ResourceClass:  resName,
					PodName:        pod.Name,
					Consumers:      []string{pod.Name},
					NodeName:       pod.Spec.NodeName,
					Devices:        fmt.Sprintf("%d", qty),
					RequestedCount: qty,
					AllocatedCount: allocQty,
					Status:         podStatus,
					CreationTime:   pod.CreationTimestamp,
					Age:            age,
					Raw:            pod.DeepCopy(),
				})
			}
		}
	}

	nodeSet := make(map[string]struct{})
	var pools []model.DevicePoolModel
	if c.nodeInformer != nil {
		nodes, err := c.nodeInformer.Lister().List(labels.Everything())
		if err != nil {
			return model.DevicesSnapshot{}, err
		}
		for _, node := range nodes {
			if node == nil {
				continue
			}
			nodeSet[node.Name] = struct{}{}

			extTotals := make(map[string]int64)
			for resName, qty := range node.Status.Allocatable {
				if model.IsExtendedDeviceResource(resName) && qty.Value() > 0 {
					extTotals[string(resName)] = qty.Value()
				}
			}
			for resName, qty := range node.Status.Capacity {
				if _, hasAlloc := node.Status.Allocatable[resName]; hasAlloc {
					continue
				}
				if model.IsExtendedDeviceResource(resName) && qty.Value() > 0 {
					extTotals[string(resName)] = qty.Value()
				}
			}
			if len(extTotals) == 0 {
				continue
			}

			resNames := make([]string, 0, len(extTotals))
			for resName := range extTotals {
				resNames = append(resNames, resName)
			}
			slices.Sort(resNames)

			age := model.FormatAge(node.CreationTimestamp)
			taintsCount := len(node.Spec.Taints)
			for _, resName := range resNames {
				total := extTotals[resName]
				alloc := extAllocByNodeRes[node.Name][resName]
				status := extendedPoolStatus(node.Spec.Unschedulable, alloc, total)
				pools = append(pools, model.DevicePoolModel{
					Name:         fmt.Sprintf("ext/%s/%s", node.Name, resName),
					Source:       model.DeviceSourceExtended,
					NodeName:     node.Name,
					Resource:     resName,
					Pool:         node.Name,
					Allocated:    alloc,
					Total:        total,
					Tainted:      taintsCount,
					Status:       status,
					CreationTime: node.CreationTimestamp,
					Age:          age,
					Raw:          node.DeepCopy(),
				})
			}
		}
	}

	ksmSnap := c.GetKSMSnapshot()
	ksmPodsByClaim := make(map[string][]string)
	if ksmSnap != nil && ksmSnap.Available {
		for podKey, refs := range ksmSnap.PodResourceClaims {
			podNS, podName, ok := strings.Cut(podKey, "/")
			if !ok || podName == "" {
				continue
			}
			if c.client != nil && c.client.namespace != AllNamespaces && podNS != c.client.namespace {
				continue
			}
			for _, cl := range refs {
				claimName := cl.ResourceClaimName
				if claimName == "" {
					claimName = cl.Name
				}
				if claimName == "" {
					continue
				}
				claimKey := podNS + "/" + claimName
				ksmPodsByClaim[claimKey] = appendUniqueString(ksmPodsByClaim[claimKey], podName)
			}
		}
	}

	allocatedDRA := make(map[string]int)
	seenClaims := make(map[string]struct{})

	if c.resourceClaimInformer != nil {
		claims, err := c.resourceClaimInformer.Lister().List(labels.Everything())
		if err == nil {
			for _, claim := range claims {
				if claim == nil {
					continue
				}
				claimKey := claim.Namespace + "/" + claim.Name
				seenClaims[claimKey] = struct{}{}

				state := "Pending"
				if claim.Status.Allocation != nil {
					if len(claim.Status.ReservedFor) > 0 {
						state = "Bound"
					} else {
						state = "Allocated"
					}
				}

				resourceClass, reqCount := extractClaimRequestMeta(claim.Spec.Devices.Requests)

				var drivers []string
				var devNames []string
				var poolHints []string
				var allocCount int64
				if claim.Status.Allocation != nil {
					for _, res := range claim.Status.Allocation.Devices.Results {
						allocatedDRA[res.Driver+"/"+res.Pool+"/"+res.Device]++
						drivers = appendUniqueString(drivers, res.Driver)
						if res.Device != "" {
							devNames = append(devNames, res.Device)
						}
						poolHints = appendUniqueString(poolHints, res.Pool)
						allocCount++
					}
				}

				netInfo := formatClaimNetworkInfo(claim.Status.Devices)

				var consumersList []string
				for _, ref := range claim.Status.ReservedFor {
					if ref.Resource == "" || strings.EqualFold(ref.Resource, "pods") {
						consumersList = appendUniqueString(consumersList, ref.Name)
					}
				}
				for _, pn := range podClaimRefs[claimKey] {
					consumersList = appendUniqueString(consumersList, pn)
				}
				for _, pn := range ksmPodsByClaim[claimKey] {
					consumersList = appendUniqueString(consumersList, pn)
				}

				podName := ""
				if len(consumersList) > 0 {
					podName = consumersList[0]
				}
				nodeName := ""
				if podName != "" {
					nodeName = podNodeByKey[claim.Namespace+"/"+podName]
				}
				if nodeName == "" {
					for _, ph := range poolHints {
						if _, ok := nodeSet[ph]; ok {
							nodeName = ph
							break
						}
					}
				}

				consumers = append(consumers, model.DeviceConsumerModel{
					Namespace:      claim.Namespace,
					Name:           claim.Name,
					Type:           model.DeviceConsumerTypeDRA,
					Source:         model.DeviceSourceDRA,
					ResourceClass:  resourceClass,
					Driver:         strings.Join(drivers, ","),
					PodName:        podName,
					Consumers:      consumersList,
					NodeName:       nodeName,
					Devices:        strings.Join(devNames, ","),
					RequestedCount: reqCount,
					AllocatedCount: allocCount,
					NetworkInfo:    netInfo,
					Status:         state,
					CreationTime:   claim.CreationTimestamp,
					Age:            model.FormatAge(claim.CreationTimestamp),
					Raw:            claim.DeepCopy(),
				})
			}
		}
	}

	if len(ksmPodsByClaim) > 0 {
		claimKeys := make([]string, 0, len(ksmPodsByClaim))
		for k := range ksmPodsByClaim {
			if _, seen := seenClaims[k]; !seen {
				claimKeys = append(claimKeys, k)
			}
		}
		slices.Sort(claimKeys)
		for _, claimKey := range claimKeys {
			claimNS, claimName, _ := strings.Cut(claimKey, "/")
			podsForClaim := slices.Clone(ksmPodsByClaim[claimKey])
			slices.Sort(podsForClaim)
			podName := ""
			nodeName := ""
			if len(podsForClaim) > 0 {
				podName = podsForClaim[0]
				nodeName = podNodeByKey[claimNS+"/"+podName]
			}
			consumers = append(consumers, model.DeviceConsumerModel{
				Namespace: claimNS,
				Name:      claimName,
				Type:      model.DeviceConsumerTypeDRA,
				Source:    model.DeviceSourceKSM,
				PodName:   podName,
				Consumers: podsForClaim,
				NodeName:  nodeName,
				Devices:   "via KSM",
				Status:    "Claimed",
			})
		}
	}

	if c.resourceSliceInformer != nil {
		rawSlices, err := c.resourceSliceInformer.Lister().List(labels.Everything())
		if err == nil {
			maxGen := make(map[string]int64, len(rawSlices))
			for _, rs := range rawSlices {
				if rs == nil {
					continue
				}
				poolKey := rs.Spec.Driver + "\x00" + rs.Spec.Pool.Name
				if gen, ok := maxGen[poolKey]; !ok || rs.Spec.Pool.Generation > gen {
					maxGen[poolKey] = rs.Spec.Pool.Generation
				}
			}

			for _, rs := range rawSlices {
				if rs == nil {
					continue
				}
				poolKey := rs.Spec.Driver + "\x00" + rs.Spec.Pool.Name
				if rs.Spec.Pool.Generation != maxGen[poolKey] {
					continue
				}

				nodeName := resolveSliceNodeName(rs.Spec)
				total := int64(len(rs.Spec.Devices))
				var allocated int64
				tainted := 0
				devNames := make([]string, 0, len(rs.Spec.Devices))
				for _, dev := range rs.Spec.Devices {
					devNames = append(devNames, dev.Name)
					if allocatedDRA[rs.Spec.Driver+"/"+rs.Spec.Pool.Name+"/"+dev.Name] > 0 {
						allocated++
					}
					if len(dev.Taints) > 0 {
						tainted++
					}
				}

				pools = append(pools, model.DevicePoolModel{
					Name:         rs.Name,
					Source:       model.DeviceSourceDRA,
					NodeName:     nodeName,
					Resource:     rs.Spec.Driver,
					Pool:         rs.Spec.Pool.Name,
					Generation:   rs.Spec.Pool.Generation,
					Allocated:    allocated,
					Total:        total,
					Tainted:      tainted,
					Status:       draPoolStatus(tainted, allocated, total),
					Devices:      devNames,
					CreationTime: rs.CreationTimestamp,
					Age:          model.FormatAge(rs.CreationTimestamp),
					Raw:          rs.DeepCopy(),
				})
			}
		}
	}

	var classes []model.DeviceClassModel
	if c.deviceClassInformer != nil {
		rawClasses, err := c.deviceClassInformer.Lister().List(labels.Everything())
		if err == nil {
			classes = make([]model.DeviceClassModel, 0, len(rawClasses))
			for _, dc := range rawClasses {
				if dc == nil {
					continue
				}
				classes = append(classes, model.NewDeviceClassModel(dc.DeepCopy()))
			}
			slices.SortFunc(classes, func(a, b model.DeviceClassModel) int {
				return strings.Compare(a.Name, b.Name)
			})
		}
	}

	model.SortDevicePoolModelsBy(pools, "NODE", true)
	model.SortDeviceConsumerModelsBy(consumers, "NS", true)
	summary := model.ComputeDevicesSummary(pools, consumers, classes, c.draAvailable.Load())

	return model.DevicesSnapshot{
		Summary:       summary,
		Pools:         pools,
		Consumers:     consumers,
		DeviceClasses: classes,
	}, nil
}

func appendUniqueString(dst []string, val string) []string {
	if val == "" || slices.Contains(dst, val) {
		return dst
	}
	return append(dst, val)
}

func derivePodConsumerStatus(pod *corev1.Pod) string {
	if pod == nil {
		return ""
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
			return cs.State.Waiting.Reason
		}
	}
	if pod.Status.Phase != "" {
		return string(pod.Status.Phase)
	}
	if pod.Spec.NodeName == "" {
		return string(corev1.PodPending)
	}
	return string(corev1.PodRunning)
}

func extendedPoolStatus(unschedulable bool, alloc, total int64) string {
	if unschedulable {
		return "Unschedulable"
	}
	if total > 0 && alloc >= total {
		return "Full"
	}
	if alloc > 0 {
		return "Active"
	}
	return "Available"
}

func draPoolStatus(tainted int, alloc, total int64) string {
	if tainted > 0 {
		return "Tainted"
	}
	if total > 0 && alloc >= total {
		return "Full"
	}
	if alloc > 0 {
		return "Active"
	}
	return "Available"
}

func resolveSliceNodeName(spec resourcev1.ResourceSliceSpec) string {
	if spec.NodeName != nil && *spec.NodeName != "" {
		return *spec.NodeName
	}
	if spec.AllNodes != nil && *spec.AllNodes {
		return "all-nodes"
	}
	if spec.NodeSelector != nil {
		return "selector"
	}
	if spec.PerDeviceNodeSelection != nil && *spec.PerDeviceNodeSelection {
		return "per-device"
	}
	return ""
}

func extractClaimRequestMeta(requests []resourcev1.DeviceRequest) (string, int64) {
	var classes []string
	var reqCount int64
	for _, req := range requests {
		if req.Exactly != nil {
			classes = appendUniqueString(classes, req.Exactly.DeviceClassName)
			if req.Exactly.AllocationMode == "" || req.Exactly.AllocationMode == resourcev1.DeviceAllocationModeExactCount {
				cnt := req.Exactly.Count
				if cnt <= 0 {
					cnt = 1
				}
				reqCount += cnt
			}
			continue
		}
		if len(req.FirstAvailable) > 0 {
			sub := req.FirstAvailable[0]
			classes = appendUniqueString(classes, sub.DeviceClassName)
			if sub.AllocationMode == "" || sub.AllocationMode == resourcev1.DeviceAllocationModeExactCount {
				cnt := sub.Count
				if cnt <= 0 {
					cnt = 1
				}
				reqCount += cnt
			}
		}
	}
	slices.Sort(classes)
	return strings.Join(classes, ","), reqCount
}

func formatClaimNetworkInfo(statuses []resourcev1.AllocatedDeviceStatus) string {
	var parts []string
	for _, ds := range statuses {
		if ds.NetworkData == nil {
			continue
		}
		var segs []string
		if ds.NetworkData.InterfaceName != "" {
			segs = append(segs, ds.NetworkData.InterfaceName)
		}
		if len(ds.NetworkData.IPs) > 0 {
			segs = append(segs, ds.NetworkData.IPs[0])
		}
		if ds.NetworkData.HardwareAddress != "" {
			segs = append(segs, ds.NetworkData.HardwareAddress)
		}
		if len(segs) > 0 {
			parts = append(parts, strings.Join(segs, " "))
		}
	}
	return strings.Join(parts, "; ")
}
