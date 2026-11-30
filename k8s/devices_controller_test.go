package k8s

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vladimirvivien/ktop/metrics/ksm"
	"github.com/vladimirvivien/ktop/views/model"
	corev1 "k8s.io/api/core/v1"
	resourcev1 "k8s.io/api/resource/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type mockDRADiscovery struct {
	discovery.CachedDiscoveryInterface
	groups *metav1.APIGroupList
	err    error
}

func (m *mockDRADiscovery) ServerGroups() (*metav1.APIGroupList, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.groups, nil
}

func TestController_GetDevicesSnapshot_ExtendedAndDRA(t *testing.T) {
	gpuNode := readyTestNode("gpu-node-1")
	gpuNode.Spec.Taints = []corev1.Taint{{Key: "nvidia.com/gpu", Value: "present", Effect: corev1.TaintEffectNoSchedule}}
	gpuNode.Status.Allocatable = corev1.ResourceList{
		corev1.ResourceCPU: resource.MustParse("16"),
		"nvidia.com/gpu":   resource.MustParse("4"),
	}
	cpuNode := readyTestNode("cpu-node-1")
	cpuNode.Status.Allocatable = corev1.ResourceList{
		corev1.ResourceCPU:    resource.MustParse("8"),
		corev1.ResourceMemory: resource.MustParse("32Gi"),
	}

	activeGPUPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ml", Name: "trainer-0"},
		Spec: corev1.PodSpec{
			NodeName: "gpu-node-1",
			Containers: []corev1.Container{{
				Name: "train",
				Resources: corev1.ResourceRequirements{
					Limits: corev1.ResourceList{"nvidia.com/gpu": resource.MustParse("2")},
				},
			}},
		},
		Status: corev1.PodStatus{Phase: corev1.PodRunning},
	}
	completedGPUPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ml", Name: "trainer-done"},
		Spec: corev1.PodSpec{
			NodeName: "gpu-node-1",
			Containers: []corev1.Container{{
				Name: "train",
				Resources: corev1.ResourceRequirements{
					Limits: corev1.ResourceList{"nvidia.com/gpu": resource.MustParse("2")},
				},
			}},
		},
		Status: corev1.PodStatus{Phase: corev1.PodSucceeded},
	}
	pendingGPUPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ml", Name: "trainer-wait"},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{
				Name: "train",
				Resources: corev1.ResourceRequirements{
					Limits: corev1.ResourceList{"nvidia.com/gpu": resource.MustParse("1")},
				},
			}},
		},
		Status: corev1.PodStatus{Phase: corev1.PodPending},
	}
	draPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ml", Name: "dra-infer-0"},
		Spec:       corev1.PodSpec{NodeName: "gpu-node-1"},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning},
	}

	nodePtr := "gpu-node-1"
	staleSlice := &resourcev1.ResourceSlice{
		ObjectMeta: metav1.ObjectMeta{Name: "slice-old"},
		Spec: resourcev1.ResourceSliceSpec{
			Driver:   "gpu.nvidia.com",
			Pool:     resourcev1.ResourcePool{Name: "gpu-node-1", Generation: 1, ResourceSliceCount: 1},
			NodeName: &nodePtr,
			Devices:  []resourcev1.Device{{Name: "gpu-old"}},
		},
	}
	currentSlice := &resourcev1.ResourceSlice{
		ObjectMeta: metav1.ObjectMeta{Name: "slice-current"},
		Spec: resourcev1.ResourceSliceSpec{
			Driver:   "gpu.nvidia.com",
			Pool:     resourcev1.ResourcePool{Name: "gpu-node-1", Generation: 2, ResourceSliceCount: 1},
			NodeName: &nodePtr,
			Devices: []resourcev1.Device{
				{Name: "gpu-0"},
				{
					Name:   "gpu-1",
					Taints: []resourcev1.DeviceTaint{{Key: "health", Value: "degraded", Effect: resourcev1.DeviceTaintEffectNoSchedule}},
				},
			},
		},
	}

	boundClaim := &resourcev1.ResourceClaim{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ml", Name: "claim-bound"},
		Spec: resourcev1.ResourceClaimSpec{
			Devices: resourcev1.DeviceClaim{
				Requests: []resourcev1.DeviceRequest{{
					Name:    "req-gpu",
					Exactly: &resourcev1.ExactDeviceRequest{DeviceClassName: "nvidia-h100", Count: 1},
				}},
			},
		},
		Status: resourcev1.ResourceClaimStatus{
			Allocation: &resourcev1.AllocationResult{
				Devices: resourcev1.DeviceAllocationResult{
					Results: []resourcev1.DeviceRequestAllocationResult{{
						Request: "req-gpu",
						Driver:  "gpu.nvidia.com",
						Pool:    "gpu-node-1",
						Device:  "gpu-0",
					}},
				},
			},
			ReservedFor: []resourcev1.ResourceClaimConsumerReference{{
				Resource: "pods",
				Name:     "dra-infer-0",
				UID:      types.UID("pod-uid-1"),
			}},
			Devices: []resourcev1.AllocatedDeviceStatus{{
				Driver: "gpu.nvidia.com",
				Pool:   "gpu-node-1",
				Device: "gpu-0",
				NetworkData: &resourcev1.NetworkDeviceData{
					InterfaceName:   "net1",
					IPs:             []string{"192.0.2.10/24"},
					HardwareAddress: "02:42:ac:11:00:02",
				},
			}},
		},
	}
	pendingClaim := &resourcev1.ResourceClaim{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ml", Name: "claim-pending"},
		Spec: resourcev1.ResourceClaimSpec{
			Devices: resourcev1.DeviceClaim{
				Requests: []resourcev1.DeviceRequest{{
					Name:    "req-gpu",
					Exactly: &resourcev1.ExactDeviceRequest{DeviceClassName: "nvidia-h100", Count: 2},
				}},
			},
		},
	}

	extClassName := "nvidia.com/gpu"
	deviceClass := &resourcev1.DeviceClass{
		ObjectMeta: metav1.ObjectMeta{Name: "nvidia-h100"},
		Spec: resourcev1.DeviceClassSpec{
			ExtendedResourceName: &extClassName,
			Selectors:            []resourcev1.DeviceSelector{{}},
		},
	}

	fakeClient := fake.NewSimpleClientset(
		gpuNode, cpuNode,
		activeGPUPod, completedGPUPod, pendingGPUPod, draPod,
		staleSlice, currentSlice,
		boundClaim, pendingClaim,
		deviceClass,
	)
	client := NewWithClient(fakeClient, AllNamespaces, "ctx", nil)
	ctrl := client.Controller()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := ctrl.StartInformers(ctx, time.Second, time.Second); err != nil {
		t.Fatalf("StartInformers: %v", err)
	}

	snap, err := ctrl.GetDevicesSnapshot(ctx)
	if err != nil {
		t.Fatalf("GetDevicesSnapshot: %v", err)
	}

	if !snap.Summary.DRAAvailable {
		t.Fatal("expected DRAAvailable = true")
	}
	if len(snap.Pools) != 2 {
		t.Fatalf("expected 2 current pools (1 extended + 1 latest-gen DRA slice), got %d: %+v", len(snap.Pools), snap.Pools)
	}
	if snap.Summary.ExtendedAllocated != 2 || snap.Summary.ExtendedTotal != 4 {
		t.Fatalf("unexpected extended summary: alloc=%d total=%d", snap.Summary.ExtendedAllocated, snap.Summary.ExtendedTotal)
	}
	if snap.Summary.DRASlices != 1 || snap.Summary.DRADevicesAllocated != 1 || snap.Summary.DRADevicesTotal != 2 {
		t.Fatalf("unexpected DRA summary: %+v", snap.Summary)
	}
	if snap.Summary.TaintedDevices != 2 {
		t.Fatalf("expected 2 total taints (1 node + 1 DRA device), got %d", snap.Summary.TaintedDevices)
	}
	if snap.Summary.ClaimsBound != 1 || snap.Summary.ClaimsPending != 1 || snap.Summary.ClaimsTotal != 2 {
		t.Fatalf("unexpected claims summary: %+v", snap.Summary)
	}
	if snap.Summary.AcceleratorPods != 2 || snap.Summary.DeviceClasses != 1 {
		t.Fatalf("unexpected pod/class counts: %+v", snap.Summary)
	}

	var foundBound, foundPending bool
	for _, c := range snap.Consumers {
		if c.Name == "claim-bound" {
			foundBound = true
			if c.Status != "Bound" || c.PodName != "dra-infer-0" || c.NodeName != "gpu-node-1" ||
				c.Devices != "gpu-0" || c.NetworkInfo == "" {
				t.Fatalf("unexpected bound claim consumer: %+v", c)
			}
		}
		if c.Name == "claim-pending" {
			foundPending = true
			if c.Status != "Pending" || c.RequestedCount != 2 {
				t.Fatalf("unexpected pending claim consumer: %+v", c)
			}
		}
		if c.Name == "trainer-done" {
			t.Fatalf("terminated pod trainer-done must not appear in consumers")
		}
	}
	if !foundBound || !foundPending {
		t.Fatalf("expected both bound and pending DRA claims, got %+v", snap.Consumers)
	}
	for _, p := range snap.Pools {
		if p.Name == "slice-old" {
			t.Fatalf("stale generation ResourceSlice must be filtered out")
		}
		if p.Source == model.DeviceSourceDRA && (p.Status != "Tainted" || !slices.Equal(p.Devices, []string{"gpu-0", "gpu-1"})) {
			t.Fatalf("unexpected DRA pool model: %+v", p)
		}
	}
}

func TestController_GetDevicesSnapshot_KSMFallbackAndCPUOnlyEmpty(t *testing.T) {
	cpuNode := readyTestNode("cpu-1")
	cpuNode.Status.Allocatable = corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("4")}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ai", Name: "infer-0"},
		Spec:       corev1.PodSpec{NodeName: "cpu-1"},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning},
	}

	// 1. CPU-only cluster without DRA informers (404 NotFound on DRA resources).
	cpuOnlyClient := fake.NewSimpleClientset(cpuNode, pod)
	for _, res := range []string{"resourceslices", "resourceclaims", "deviceclasses"} {
		r := res
		cpuOnlyClient.PrependReactor("list", r, func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewNotFound(schema.GroupResource{Group: resourcev1.GroupName, Resource: r}, "")
		})
	}

	cCPU := NewWithClient(cpuOnlyClient, AllNamespaces, "ctx", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := cCPU.Controller().StartInformers(ctx, time.Second, time.Second); err != nil {
		t.Fatalf("StartInformers CPU-only: %v", err)
	}
	snapCPU, err := cCPU.Controller().GetDevicesSnapshot(ctx)
	if err != nil {
		t.Fatalf("GetDevicesSnapshot CPU-only: %v", err)
	}
	if snapCPU.Summary.DRAAvailable || len(snapCPU.Pools) != 0 || len(snapCPU.Consumers) != 0 {
		t.Fatalf("expected clean empty CPU-only snapshot, got %+v", snapCPU)
	}

	// 2. KSM enrichment synthesizes ResourceClaim consumer when resourceclaims is 403 Forbidden.
	forbidClient := fake.NewSimpleClientset(cpuNode, pod)
	forbidClient.PrependReactor("list", "resourceclaims", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: resourcev1.GroupName, Resource: "resourceclaims"}, "", nil)
	})
	cKSM := NewWithClient(forbidClient, AllNamespaces, "ctx", nil)
	snapFromKSMTest(t, cKSM, ctx)
}

func snapFromKSMTest(t *testing.T, client *Client, ctx context.Context) {
	t.Helper()
	restCfg := &rest.Config{
		Host: "http://ksm.local",
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			body := "kube_pod_resourceclaim_info{namespace=\"ai\",pod=\"infer-0\",name=\"gpu\",resourceclaim_name=\"infer-0-gpu-claim\"} 1\n"
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/plain"}},
				Body:       io.NopCloser(strings.NewReader(body)),
				Request:    req,
			}, nil
		}),
	}
	ksmCol := ksm.NewCollector(nil, restCfg, ksm.Config{
		Mode:     ksm.ModeAuto,
		Endpoint: "kube-system/kube-state-metrics:8080",
	})
	if got := ksmCol.ScrapeOnce(ctx); got == nil || !got.Available {
		t.Fatalf("expected in-memory KSM scrape to succeed, got %+v", got)
	}
	client.Controller().SetKSMCollector(ksmCol)
	if err := client.Controller().StartInformers(ctx, time.Second, time.Second); err != nil {
		t.Fatalf("StartInformers KSM fallback: %v", err)
	}
	snap, err := client.Controller().GetDevicesSnapshot(ctx)
	if err != nil {
		t.Fatalf("GetDevicesSnapshot KSM fallback: %v", err)
	}
	if len(snap.Consumers) != 1 {
		t.Fatalf("expected 1 synthesized KSM consumer, got %+v", snap.Consumers)
	}
	c := snap.Consumers[0]
	if c.Name != "infer-0-gpu-claim" || c.Source != model.DeviceSourceKSM || c.Status != "Claimed" ||
		c.PodName != "infer-0" || c.NodeName != "cpu-1" || c.Devices != "via KSM" {
		t.Fatalf("unexpected KSM fallback consumer: %+v", c)
	}
}

func TestClient_HasResourceV1API(t *testing.T) {
	fakeClient := fake.NewSimpleClientset()

	withoutDRA := &Client{
		kubeClient: fakeClient,
		discoClient: &mockDRADiscovery{
			CachedDiscoveryInterface: memory.NewMemCacheClient(fakeClient.Discovery()),
			groups: &metav1.APIGroupList{
				Groups: []metav1.APIGroup{{
					Name:             "apps",
					PreferredVersion: metav1.GroupVersionForDiscovery{Version: "v1"},
				}},
			},
		},
	}
	if withoutDRA.HasResourceV1API() {
		t.Fatal("expected HasResourceV1API() = false when resource.k8s.io/v1 is absent")
	}

	withDRA := &Client{
		kubeClient: fakeClient,
		discoClient: &mockDRADiscovery{
			CachedDiscoveryInterface: memory.NewMemCacheClient(fakeClient.Discovery()),
			groups: &metav1.APIGroupList{
				Groups: []metav1.APIGroup{{
					Name:             resourcev1.GroupName,
					PreferredVersion: metav1.GroupVersionForDiscovery{Version: "v1"},
					Versions:         []metav1.GroupVersionForDiscovery{{Version: "v1"}},
				}},
			},
		},
	}
	if !withDRA.HasResourceV1API() {
		t.Fatal("expected HasResourceV1API() = true when resource.k8s.io/v1 is present")
	}
}
