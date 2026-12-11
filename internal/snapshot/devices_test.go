package snapshot

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/vladimirvivien/ktop/views/model"
)

func TestBuild_DevicesCloneAndJSONRoundTrip(t *testing.T) {
	in := BuildInput{
		Cluster: ClusterInfo{Context: "gpu-cluster"},
		Devices: &model.DevicesSnapshot{
			Summary: model.DevicesSummary{
				AcceleratorsAllocated: 3,
				AcceleratorsTotal:     6,
				ExtendedAllocated:     2,
				ExtendedTotal:         4,
				DRASlices:             1,
				DRADevicesTotal:       2,
				DRADevicesAllocated:   1,
				TaintedDevices:        1,
				ClaimsBound:           1,
				ClaimsPending:         1,
				ClaimsTotal:           2,
				AcceleratorPods:       1,
				DeviceClasses:         1,
				DRAAvailable:          true,
			},
			Pools: []model.DevicePoolModel{
				{
					Name:      "ext/gpu-1/nvidia.com/gpu",
					Source:    model.DeviceSourceExtended,
					NodeName:  "gpu-1",
					Resource:  "nvidia.com/gpu",
					Pool:      "gpu-1",
					Allocated: 2,
					Total:     4,
					Tainted:   1,
					Status:    "Active",
					Age:       "1h",
				},
				{
					Name:       "slice-0",
					Source:     model.DeviceSourceDRA,
					NodeName:   "gpu-1",
					Resource:   "gpu.nvidia.com",
					Pool:       "gpu-pool",
					Generation: 2,
					Allocated:  1,
					Total:      2,
					Tainted:    1,
					Status:     "Tainted",
					Devices:    []string{"gpu-0", "gpu-1"},
					Age:        "30m",
				},
			},
			Consumers: []model.DeviceConsumerModel{
				{
					Namespace:      "ml",
					Name:           "train-claim",
					Type:           model.DeviceConsumerTypeDRA,
					Source:         model.DeviceSourceDRA,
					ResourceClass:  "gpu.nvidia.com",
					Driver:         "gpu.nvidia.com",
					PodName:        "train-0",
					Consumers:      []string{"train-0"},
					NodeName:       "gpu-1",
					Devices:        "gpu-0",
					RequestedCount: 1,
					AllocatedCount: 1,
					NetworkInfo:    "eth0 10.0.0.5",
					Status:         "Bound",
					Age:            "10m",
				},
				{
					Namespace:      "ml",
					Name:           "infer-0",
					Type:           model.DeviceConsumerTypePod,
					Source:         model.DeviceSourceExtended,
					ResourceClass:  "nvidia.com/gpu",
					PodName:        "infer-0",
					Consumers:      []string{"infer-0"},
					NodeName:       "gpu-1",
					Devices:        "2",
					RequestedCount: 2,
					AllocatedCount: 2,
					Status:         "Running",
					Age:            "20m",
				},
			},
			DeviceClasses: []model.DeviceClassModel{
				{
					Name:                 "gpu.nvidia.com",
					ExtendedResourceName: "nvidia.com/gpu",
					SelectorCount:        1,
					Age:                  "2h",
				},
			},
		},
	}

	b := NewBuilder()
	ctx := context.Background()
	snap, err := b.Build(ctx, in)
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if snap.Devices == nil {
		t.Fatal("expected Devices populated in Snapshot")
	}

	cloned := snap.Clone()
	cloned.Devices.Pools[1].Devices[0] = "mutated"
	cloned.Devices.Consumers[0].Consumers[0] = "mutated-pod"
	cloned.Devices.DeviceClasses[0].Name = "mutated-class"

	if snap.Devices.Pools[1].Devices[0] != "gpu-0" {
		t.Fatalf("Clone aliased Pools.Devices: %v", snap.Devices.Pools[1].Devices)
	}
	if snap.Devices.Consumers[0].Consumers[0] != "train-0" {
		t.Fatalf("Clone aliased Consumers.Consumers: %v", snap.Devices.Consumers[0].Consumers)
	}
	if snap.Devices.DeviceClasses[0].Name != "gpu.nvidia.com" {
		t.Fatalf("Clone aliased DeviceClasses: %v", snap.Devices.DeviceClasses)
	}

	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	var decoded Snapshot
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	if !reflect.DeepEqual(decoded.Devices, snap.Devices) {
		t.Fatalf("JSON round-trip mismatch:\ngot:  %+v\nwant: %+v", decoded.Devices, snap.Devices)
	}

	emptySnap, err := b.Build(ctx, BuildInput{})
	if err != nil {
		t.Fatalf("Build empty failed: %v", err)
	}
	emptyRaw, err := json.Marshal(emptySnap)
	if err != nil {
		t.Fatalf("json.Marshal empty failed: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(emptyRaw, &obj); err != nil {
		t.Fatalf("json.Unmarshal map failed: %v", err)
	}
	if _, exists := obj["devices"]; exists {
		t.Fatalf("expected devices key omitted when nil, got %v", obj["devices"])
	}
}
