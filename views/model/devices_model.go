package model

import (
	"maps"
	"strings"

	corev1 "k8s.io/api/core/v1"
	resourcev1 "k8s.io/api/resource/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	DeviceSourceExtended = "Extended"
	DeviceSourceDRA      = "DRA"
	DeviceSourceKSM      = "KSM"

	DeviceConsumerTypeDRA = "DRA"
	DeviceConsumerTypePod = "Pod"
)

// DevicePoolModel normalizes a node extended-resource capacity pool or a DRA ResourceSlice.
type DevicePoolModel struct {
	Name         string
	Source       string
	NodeName     string
	Resource     string
	Pool         string
	Generation   int64
	Allocated    int64
	Total        int64
	Tainted      int
	Status       string
	Devices      []string
	CreationTime metav1.Time
	Age          string
	Raw          any // *corev1.Node or *resourcev1.ResourceSlice
}

// DeviceConsumerModel normalizes a DRA ResourceClaim, KSM-discovered claim, or extended-resource Pod consumer.
type DeviceConsumerModel struct {
	Namespace      string
	Name           string
	Type           string
	Source         string
	ResourceClass  string
	Driver         string
	PodName        string
	Consumers      []string
	NodeName       string
	Devices        string
	RequestedCount int64
	AllocatedCount int64
	NetworkInfo    string
	Status         string
	CreationTime   metav1.Time
	Age            string
	Raw            any // *resourcev1.ResourceClaim, *corev1.Pod, or nil for KSM-only claim
}

// DeviceClassModel normalizes a resource.k8s.io/v1 DeviceClass.
type DeviceClassModel struct {
	Name                 string
	ExtendedResourceName string
	SelectorCount        int
	CreationTime         metav1.Time
	Age                  string
	Raw                  *resourcev1.DeviceClass
}

// DevicesSummary aggregates cluster-wide extended accelerator and DRA device inventory and claims.
type DevicesSummary struct {
	AcceleratorsAllocated int64
	AcceleratorsTotal     int64
	ExtendedAllocated     int64
	ExtendedTotal         int64
	DRASlices             int
	DRADevicesTotal       int64
	DRADevicesAllocated   int64
	TaintedDevices        int
	ClaimsBound           int
	ClaimsPending         int
	ClaimsTotal           int
	AcceleratorPods       int
	DeviceClasses         int
	DRAAvailable          bool
}

// DevicesSnapshot holds a complete point-in-time view of cluster accelerators and DRA resources.
type DevicesSnapshot struct {
	Summary       DevicesSummary
	Pools         []DevicePoolModel
	Consumers     []DeviceConsumerModel
	DeviceClasses []DeviceClassModel
}

// IsExtendedDeviceResource reports whether name identifies a domain-qualified
// extended device resource (for example nvidia.com/gpu, amd.com/gpu, google.com/tpu,
// or deviceclass.resource.kubernetes.io/*), excluding standard Kubernetes built-ins.
func IsExtendedDeviceResource(name corev1.ResourceName) bool {
	s := strings.TrimSpace(string(name))
	if !strings.Contains(s, "/") {
		return false
	}
	if strings.HasPrefix(s, "requests.") ||
		strings.HasPrefix(s, "limits.") ||
		strings.HasPrefix(s, corev1.ResourceHugePagesPrefix) ||
		strings.HasPrefix(s, corev1.ResourceAttachableVolumesPrefix) {
		return false
	}
	if strings.HasPrefix(s, resourcev1.ResourceDeviceClassPrefix) {
		return len(s) > len(resourcev1.ResourceDeviceClassPrefix)
	}
	domain, res, ok := strings.Cut(s, "/")
	if !ok || domain == "" || res == "" {
		return false
	}
	if domain == "kubernetes.io" || strings.HasSuffix(domain, ".kubernetes.io") {
		return false
	}
	return true
}

// ExtractPodExtendedResources computes the effective per-extended-resource counts
// requested/limited by an active Pod, accounting for regular containers, restartable
// sidecar init containers, standard init containers, and pod-level resources.
func ExtractPodExtendedResources(pod *corev1.Pod) map[string]int64 {
	if pod == nil || pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
		return nil
	}

	totals := make(map[string]int64)
	addContainerMax := func(req, lim corev1.ResourceList, dst map[string]int64) {
		per := extractMaxExtendedFromLists(req, lim)
		for k, v := range per {
			dst[k] += v
		}
	}

	for _, ctr := range pod.Spec.Containers {
		addContainerMax(ctr.Resources.Requests, ctr.Resources.Limits, totals)
	}
	for _, ic := range pod.Spec.InitContainers {
		if ic.RestartPolicy != nil && *ic.RestartPolicy == corev1.ContainerRestartPolicyAlways {
			addContainerMax(ic.Resources.Requests, ic.Resources.Limits, totals)
			continue
		}
		per := extractMaxExtendedFromLists(ic.Resources.Requests, ic.Resources.Limits)
		for k, v := range per {
			if v > totals[k] {
				totals[k] = v
			}
		}
	}

	if pod.Spec.Resources != nil {
		per := extractMaxExtendedFromLists(pod.Spec.Resources.Requests, pod.Spec.Resources.Limits)
		for k, v := range per {
			if v > totals[k] {
				totals[k] = v
			}
		}
	}

	if len(totals) == 0 {
		return nil
	}
	return maps.Clone(totals)
}

func extractMaxExtendedFromLists(req, lim corev1.ResourceList) map[string]int64 {
	var out map[string]int64
	record := func(list corev1.ResourceList) {
		for resName, qty := range list {
			if !IsExtendedDeviceResource(resName) {
				continue
			}
			val := qty.Value()
			if val <= 0 {
				continue
			}
			if out == nil {
				out = make(map[string]int64)
			}
			key := string(resName)
			if val > out[key] {
				out[key] = val
			}
		}
	}
	record(req)
	record(lim)
	return out
}

// FormatAge formats a Kubernetes creation timestamp as a concise trimmed duration string.
func FormatAge(ts metav1.Time) string {
	return strings.TrimSpace(timeSince(ts))
}

// NewDeviceClassModel builds a normalized DeviceClassModel from a resource.k8s.io/v1 DeviceClass.
func NewDeviceClassModel(dc *resourcev1.DeviceClass) DeviceClassModel {
	if dc == nil {
		return DeviceClassModel{}
	}
	extName := ""
	if dc.Spec.ExtendedResourceName != nil {
		extName = *dc.Spec.ExtendedResourceName
	}
	return DeviceClassModel{
		Name:                 dc.Name,
		ExtendedResourceName: extName,
		SelectorCount:        len(dc.Spec.Selectors),
		CreationTime:         dc.CreationTimestamp,
		Age:                  strings.TrimSpace(timeSince(dc.CreationTimestamp)),
		Raw:                  dc,
	}
}

// ComputeDevicesSummary aggregates pool capacities, allocations, taints, and claim/pod counts.
func ComputeDevicesSummary(pools []DevicePoolModel, consumers []DeviceConsumerModel, classes []DeviceClassModel, draAvailable bool) DevicesSummary {
	summary := DevicesSummary{
		DeviceClasses: len(classes),
		DRAAvailable:  draAvailable,
	}
	for _, p := range pools {
		switch p.Source {
		case DeviceSourceExtended:
			summary.ExtendedAllocated += p.Allocated
			summary.ExtendedTotal += p.Total
		case DeviceSourceDRA:
			summary.DRASlices++
			summary.DRADevicesAllocated += p.Allocated
			summary.DRADevicesTotal += p.Total
		}
		summary.TaintedDevices += p.Tainted
	}
	summary.AcceleratorsAllocated = summary.ExtendedAllocated + summary.DRADevicesAllocated
	summary.AcceleratorsTotal = summary.ExtendedTotal + summary.DRADevicesTotal

	for _, c := range consumers {
		switch c.Type {
		case DeviceConsumerTypeDRA:
			summary.ClaimsTotal++
			switch c.Status {
			case "Bound", "Allocated", "Claimed":
				summary.ClaimsBound++
			case "Pending":
				summary.ClaimsPending++
			}
		case DeviceConsumerTypePod:
			summary.AcceleratorPods++
		}
	}
	return summary
}

// SortDevicePoolModelsBy sorts DevicePoolModel items in-place by column name and direction.
func SortDevicePoolModelsBy(items []DevicePoolModel, column string, ascending bool) {
	tieLess := func(a, b DevicePoolModel) bool {
		if a.NodeName != b.NodeName {
			return a.NodeName < b.NodeName
		}
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		if a.Resource != b.Resource {
			return a.Resource < b.Resource
		}
		if a.Pool != b.Pool {
			return a.Pool < b.Pool
		}
		return a.Name < b.Name
	}

	sortSliceBy(items, ascending, func(a, b DevicePoolModel) bool {
		switch column {
		case "SOURCE":
			if a.Source != b.Source {
				return a.Source < b.Source
			}
			return tieLess(a, b)
		case "RESOURCE / DRIVER":
			if a.Resource != b.Resource {
				return a.Resource < b.Resource
			}
			return tieLess(a, b)
		case "POOL":
			if a.Pool != b.Pool {
				return a.Pool < b.Pool
			}
			return tieLess(a, b)
		case "ALLOC/TOTAL":
			if a.Allocated != b.Allocated {
				return a.Allocated < b.Allocated
			}
			if a.Total != b.Total {
				return a.Total < b.Total
			}
			return tieLess(a, b)
		case "TAINTS":
			if a.Tainted != b.Tainted {
				return a.Tainted < b.Tainted
			}
			return tieLess(a, b)
		case "STATUS":
			if a.Status != b.Status {
				return a.Status < b.Status
			}
			return tieLess(a, b)
		case "AGE":
			if !a.CreationTime.Equal(&b.CreationTime) {
				return a.CreationTime.Before(&b.CreationTime)
			}
			return tieLess(a, b)
		default: // NODE
			return tieLess(a, b)
		}
	})
}

// SortDeviceConsumerModelsBy sorts DeviceConsumerModel items in-place by column name and direction.
func SortDeviceConsumerModelsBy(items []DeviceConsumerModel, column string, ascending bool) {
	tieLess := func(a, b DeviceConsumerModel) bool {
		if a.Namespace != b.Namespace || a.Name != b.Name {
			return compareNamespaced(a.Namespace, a.Name, b.Namespace, b.Name)
		}
		if a.ResourceClass != b.ResourceClass {
			return a.ResourceClass < b.ResourceClass
		}
		return a.Type < b.Type
	}

	sortSliceBy(items, ascending, func(a, b DeviceConsumerModel) bool {
		switch column {
		case "TYPE":
			if a.Type != b.Type {
				return a.Type < b.Type
			}
			return tieLess(a, b)
		case "NAME":
			if a.Name != b.Name || a.Namespace != b.Namespace {
				return compareNamespaced(a.Name, a.Namespace, b.Name, b.Namespace)
			}
			return a.ResourceClass < b.ResourceClass
		case "CLASS / RESOURCE":
			if a.ResourceClass != b.ResourceClass {
				return a.ResourceClass < b.ResourceClass
			}
			return tieLess(a, b)
		case "POD":
			if a.PodName != b.PodName {
				return a.PodName < b.PodName
			}
			return tieLess(a, b)
		case "NODE":
			if a.NodeName != b.NodeName {
				return a.NodeName < b.NodeName
			}
			return tieLess(a, b)
		case "DEVICES":
			if a.Devices != b.Devices {
				return a.Devices < b.Devices
			}
			return tieLess(a, b)
		case "STATUS":
			if a.Status != b.Status {
				return a.Status < b.Status
			}
			return tieLess(a, b)
		case "AGE":
			if !a.CreationTime.Equal(&b.CreationTime) {
				return a.CreationTime.Before(&b.CreationTime)
			}
			return tieLess(a, b)
		default: // NS
			return tieLess(a, b)
		}
	})
}
