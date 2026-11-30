package model

import (
	"slices"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestIsExtendedDeviceResource(t *testing.T) {
	tests := []struct {
		name corev1.ResourceName
		want bool
	}{
		{name: "nvidia.com/gpu", want: true},
		{name: "nvidia.com/mig-1g.5gb", want: true},
		{name: "amd.com/gpu", want: true},
		{name: "intel.com/gpu", want: true},
		{name: "habana.ai/gaudi", want: true},
		{name: "google.com/tpu", want: true},
		{name: "aws.amazon.com/neuron", want: true},
		{name: "aws.amazon.com/efa", want: true},
		{name: corev1.ResourceName(resourcev1.ResourceDeviceClassPrefix + "gpu"), want: true},
		{name: corev1.ResourceCPU, want: false},
		{name: corev1.ResourceMemory, want: false},
		{name: corev1.ResourceEphemeralStorage, want: false},
		{name: corev1.ResourcePods, want: false},
		{name: "hugepages-2Mi", want: false},
		{name: "example.com/hugepages", want: true},
		{name: "hugepages-1Gi/foo", want: false},
		{name: "attachable-volumes-aws-ebs", want: false},
		{name: "attachable-volumes-csi/vol", want: false},
		{name: "requests.nvidia.com/gpu", want: false},
		{name: "limits.nvidia.com/gpu", want: false},
		{name: "kubernetes.io/hostname", want: false},
		{name: "beta.kubernetes.io/instance-type", want: false},
		{name: "/missing-domain", want: false},
		{name: "missing-res/", want: false},
	}

	for _, tc := range tests {
		if got := IsExtendedDeviceResource(tc.name); got != tc.want {
			t.Errorf("IsExtendedDeviceResource(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestExtractPodExtendedResources(t *testing.T) {
	alwaysRestart := corev1.ContainerRestartPolicyAlways

	if got := ExtractPodExtendedResources(nil); got != nil {
		t.Fatalf("expected nil for nil pod, got %v", got)
	}

	for _, phase := range []corev1.PodPhase{corev1.PodSucceeded, corev1.PodFailed} {
		terminated := &corev1.Pod{
			Status: corev1.PodStatus{Phase: phase},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{{
					Name: "gpu",
					Resources: corev1.ResourceRequirements{
						Limits: corev1.ResourceList{"nvidia.com/gpu": resource.MustParse("1")},
					},
				}},
			},
		}
		if got := ExtractPodExtendedResources(terminated); got != nil {
			t.Fatalf("expected nil for %s pod, got %v", phase, got)
		}
	}

	pod := &corev1.Pod{
		Status: corev1.PodStatus{Phase: corev1.PodRunning},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{
				{
					Name: "worker-1",
					Resources: corev1.ResourceRequirements{
						Requests: corev1.ResourceList{
							corev1.ResourceCPU: resource.MustParse("1"),
							"nvidia.com/gpu":   resource.MustParse("1"),
						},
						Limits: corev1.ResourceList{
							"nvidia.com/gpu": resource.MustParse("2"),
						},
					},
				},
				{
					Name: "worker-2",
					Resources: corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							"nvidia.com/gpu": resource.MustParse("1"),
							"google.com/tpu": resource.MustParse("1"),
						},
					},
				},
			},
			InitContainers: []corev1.Container{
				{
					Name:          "sidecar-mon",
					RestartPolicy: &alwaysRestart,
					Resources: corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							"nvidia.com/gpu": resource.MustParse("1"),
						},
					},
				},
				{
					Name: "init-prep",
					Resources: corev1.ResourceRequirements{
						Limits: corev1.ResourceList{
							// Less than sum(worker-1 + worker-2 + sidecar = 4), so max keeps 4.
							"nvidia.com/gpu": resource.MustParse("2"),
							// Exceeds regular containers (0), so init raises amd.com/gpu to 2.
							"amd.com/gpu": resource.MustParse("2"),
						},
					},
				},
			},
			Resources: &corev1.ResourceRequirements{
				Requests: corev1.ResourceList{
					// PodLevelResources max takes precedence when larger.
					"google.com/tpu": resource.MustParse("4"),
				},
			},
		},
	}

	got := ExtractPodExtendedResources(pod)
	if got["nvidia.com/gpu"] != 4 {
		t.Fatalf("expected nvidia.com/gpu = 4 (2+1+1), got %v", got)
	}
	if got["amd.com/gpu"] != 2 {
		t.Fatalf("expected amd.com/gpu = 2 from init container max, got %v", got)
	}
	if got["google.com/tpu"] != 4 {
		t.Fatalf("expected google.com/tpu = 4 from pod-level resources, got %v", got)
	}
	if _, hasCPU := got[string(corev1.ResourceCPU)]; hasCPU {
		t.Fatalf("unexpected non-extended resource cpu in %v", got)
	}
}

func TestComputeDevicesSummaryAndDeviceClassModel(t *testing.T) {
	now := metav1.NewTime(time.Now().UTC().Add(-15 * time.Minute))
	extName := "nvidia.com/gpu"
	dc := NewDeviceClassModel(&resourcev1.DeviceClass{
		ObjectMeta: metav1.ObjectMeta{Name: "gpu.nvidia.com", CreationTimestamp: now},
		Spec: resourcev1.DeviceClassSpec{
			ExtendedResourceName: &extName,
			Selectors:            []resourcev1.DeviceSelector{{}},
		},
	})
	if dc.Name != "gpu.nvidia.com" || dc.ExtendedResourceName != extName || dc.SelectorCount != 1 {
		t.Fatalf("unexpected DeviceClassModel: %+v", dc)
	}

	pools := []DevicePoolModel{
		{Source: DeviceSourceExtended, NodeName: "n1", Resource: "nvidia.com/gpu", Allocated: 2, Total: 4, Tainted: 1},
		{Source: DeviceSourceDRA, NodeName: "n2", Resource: "gpu.nvidia.com", Allocated: 1, Total: 2, Tainted: 1},
	}
	consumers := []DeviceConsumerModel{
		{Type: DeviceConsumerTypeDRA, Status: "Bound"},
		{Type: DeviceConsumerTypeDRA, Status: "Allocated"},
		{Type: DeviceConsumerTypeDRA, Status: "Claimed"},
		{Type: DeviceConsumerTypeDRA, Status: "Pending"},
		{Type: DeviceConsumerTypePod, Status: "Running"},
		{Type: DeviceConsumerTypePod, Status: "Pending"},
	}

	s := ComputeDevicesSummary(pools, consumers, []DeviceClassModel{dc}, true)
	if s.ExtendedAllocated != 2 || s.ExtendedTotal != 4 ||
		s.DRASlices != 1 || s.DRADevicesAllocated != 1 || s.DRADevicesTotal != 2 ||
		s.AcceleratorsAllocated != 3 || s.AcceleratorsTotal != 6 ||
		s.TaintedDevices != 2 || s.ClaimsBound != 3 || s.ClaimsPending != 1 ||
		s.ClaimsTotal != 4 || s.AcceleratorPods != 2 || s.DeviceClasses != 1 || !s.DRAAvailable {
		t.Fatalf("unexpected DevicesSummary: %+v", s)
	}
}

func TestSortDevicePoolsAndConsumers(t *testing.T) {
	t1 := metav1.NewTime(time.Unix(1700000000, 0))
	t2 := metav1.NewTime(time.Unix(1700000100, 0))

	pools := []DevicePoolModel{
		{Name: "p2", NodeName: "node-b", Source: DeviceSourceExtended, Resource: "nvidia.com/gpu", Pool: "node-b", Allocated: 1, Total: 4, Tainted: 0, Status: "Active", CreationTime: t2},
		{Name: "p1", NodeName: "node-a", Source: DeviceSourceDRA, Resource: "dra.example.com", Pool: "pool-a", Allocated: 3, Total: 4, Tainted: 2, Status: "Tainted", CreationTime: t1},
	}
	SortDevicePoolModelsBy(pools, "NODE", true)
	if pools[0].Name != "p1" {
		t.Fatalf("expected node-a first, got %+v", pools)
	}
	SortDevicePoolModelsBy(pools, "ALLOC/TOTAL", false)
	if pools[0].Name != "p1" {
		t.Fatalf("expected highest allocated first, got %+v", pools)
	}
	SortDevicePoolModelsBy(pools, "TAINTS", false)
	if pools[0].Name != "p1" {
		t.Fatalf("expected highest tainted first, got %+v", pools)
	}
	SortDevicePoolModelsBy(pools, "SOURCE", false)
	if pools[0].Source != DeviceSourceExtended {
		t.Fatalf("expected Extended first descending, got %+v", pools)
	}

	consumers := []DeviceConsumerModel{
		{Namespace: "prod", Name: "z-claim", Type: DeviceConsumerTypeDRA, ResourceClass: "gpu", PodName: "pod-b", NodeName: "n2", Devices: "gpu-1", Status: "Pending", CreationTime: t2},
		{Namespace: "default", Name: "a-pod", Type: DeviceConsumerTypePod, ResourceClass: "amd.com/gpu", PodName: "a-pod", NodeName: "n1", Devices: "2", Status: "Running", CreationTime: t1},
	}
	SortDeviceConsumerModelsBy(consumers, "NS", true)
	if consumers[0].Namespace != "default" {
		t.Fatalf("expected default namespace first, got %+v", consumers)
	}
	SortDeviceConsumerModelsBy(consumers, "NAME", false)
	if consumers[0].Name != "z-claim" {
		t.Fatalf("expected z-claim first descending by NAME, got %+v", consumers)
	}
	SortDeviceConsumerModelsBy(consumers, "TYPE", true)
	if !slices.Equal([]string{consumers[0].Type, consumers[1].Type}, []string{DeviceConsumerTypeDRA, DeviceConsumerTypePod}) {
		t.Fatalf("unexpected TYPE sort: %+v", consumers)
	}
	SortDeviceConsumerModelsBy(consumers, "AGE", false)
	if consumers[0].Name != "z-claim" {
		t.Fatalf("expected newest (t2) first descending by AGE, got %+v", consumers)
	}
}
