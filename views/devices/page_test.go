package devices

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/vladimirvivien/ktop/application"
	"github.com/vladimirvivien/ktop/k8s"
	"github.com/vladimirvivien/ktop/ui"
	"github.com/vladimirvivien/ktop/views/model"
	corev1 "k8s.io/api/core/v1"
	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func sampleDevicesSnapshot(now time.Time) model.DevicesSnapshot {
	nodeObj := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "gpu-node-1",
			CreationTimestamp: metav1.NewTime(now.Add(-2 * time.Hour)),
		},
		Status: corev1.NodeStatus{
			Allocatable: corev1.ResourceList{"nvidia.com/gpu": resource.MustParse("4")},
		},
	}
	sliceObj := &resourcev1.ResourceSlice{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "gpu-node-1-slice",
			CreationTimestamp: metav1.NewTime(now.Add(-1 * time.Hour)),
		},
		Spec: resourcev1.ResourceSliceSpec{
			Driver: "gpu.nvidia.com",
			Pool:   resourcev1.ResourcePool{Name: "gpu-pool", Generation: 2},
		},
	}
	claimObj := &resourcev1.ResourceClaim{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:         "ml",
			Name:              "train-claim",
			CreationTimestamp: metav1.NewTime(now.Add(-30 * time.Minute)),
		},
	}
	podObj := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:         "prod",
			Name:              "infer-0",
			CreationTimestamp: metav1.NewTime(now.Add(-45 * time.Minute)),
		},
		Spec: corev1.PodSpec{NodeName: "gpu-node-1"},
	}

	pools := []model.DevicePoolModel{
		{
			Name:         "ext/gpu-node-1/nvidia.com/gpu",
			Source:       model.DeviceSourceExtended,
			NodeName:     "gpu-node-1",
			Resource:     "nvidia.com/gpu",
			Pool:         "gpu-node-1",
			Allocated:    2,
			Total:        4,
			Tainted:      0,
			Status:       "Active",
			CreationTime: nodeObj.CreationTimestamp,
			Age:          "2h",
			Raw:          nodeObj,
		},
		{
			Name:         "gpu-node-1-slice",
			Source:       model.DeviceSourceDRA,
			NodeName:     "gpu-node-1",
			Resource:     "gpu.nvidia.com",
			Pool:         "gpu-pool",
			Generation:   2,
			Allocated:    1,
			Total:        2,
			Tainted:      1,
			Status:       "Tainted",
			Devices:      []string{"gpu-0", "gpu-1"},
			CreationTime: sliceObj.CreationTimestamp,
			Age:          "1h",
			Raw:          sliceObj,
		},
	}

	consumers := []model.DeviceConsumerModel{
		{
			Namespace:      "ml",
			Name:           "train-claim",
			Type:           model.DeviceConsumerTypeDRA,
			Source:         model.DeviceSourceDRA,
			ResourceClass:  "gpu.nvidia.com",
			Driver:         "gpu.nvidia.com",
			PodName:        "train-0",
			NodeName:       "gpu-node-1",
			Devices:        "gpu-0",
			RequestedCount: 1,
			AllocatedCount: 1,
			Status:         "Bound",
			CreationTime:   claimObj.CreationTimestamp,
			Age:            "30m",
			Raw:            claimObj,
		},
		{
			Namespace:      "prod",
			Name:           "infer-0",
			Type:           model.DeviceConsumerTypePod,
			Source:         model.DeviceSourceExtended,
			ResourceClass:  "nvidia.com/gpu",
			PodName:        "infer-0",
			NodeName:       "gpu-node-1",
			Devices:        "2",
			RequestedCount: 2,
			AllocatedCount: 2,
			Status:         "Running",
			CreationTime:   podObj.CreationTimestamp,
			Age:            "45m",
			Raw:            podObj,
		},
		{
			Namespace: "ai",
			Name:      "ksm-only-claim",
			Type:      model.DeviceConsumerTypeDRA,
			Source:    model.DeviceSourceKSM,
			PodName:   "eval-0",
			NodeName:  "gpu-node-1",
			Devices:   "via KSM",
			Status:    "Claimed",
		},
	}

	classes := []model.DeviceClassModel{{Name: "gpu.nvidia.com"}}
	return model.DevicesSnapshot{
		Summary:       model.ComputeDevicesSummary(pools, consumers, classes, true),
		Pools:         pools,
		Consumers:     consumers,
		DeviceClasses: classes,
	}
}

func dispatchDevicesKey(app *application.Application, p tview.Primitive, ev *tcell.EventKey) {
	if p == nil {
		return
	}
	if h := p.InputHandler(); h != nil {
		h(ev, func(next tview.Primitive) {
			if next != nil && app != nil {
				app.Focus(next)
			}
		})
	}
}

func TestDevicesPage_CPUOnlyEmptyStateHasNoFakeRows(t *testing.T) {
	t.Cleanup(func() {
		_, _ = ui.ResolveAndApplyTheme("dark", "truecolor")
	})

	app := application.New(nil, nil)
	page := New(app, "Devices")
	app.RegisterPage(application.PageDescriptor{
		ID:         "devices",
		Title:      "Devices",
		Key:        '6',
		RootType:   application.PageDevices,
		Panel:      page,
		ChildNames: []string{"devices", "claims"},
	})
	if err := app.Setup(context.Background()); err != nil {
		t.Fatalf("Setup failed: %v", err)
	}

	page.applySnapshot(model.DevicesSnapshot{
		Summary: model.DevicesSummary{DRAAvailable: false},
	})

	if got := page.pools.table.GetRowCount(); got != 1 {
		t.Fatalf("expected header-only 1 row for empty pools table, got %d", got)
	}
	if got := page.claims.table.GetRowCount(); got != 1 {
		t.Fatalf("expected header-only 1 row for empty claims table, got %d", got)
	}

	ts, err := ui.NewTestScreen(160, 36)
	if err != nil {
		t.Fatalf("NewTestScreen failed: %v", err)
	}
	t.Cleanup(ts.Close)

	ts.Draw(app.RootPrimitive())
	text := ts.Text()
	for _, want := range []string{
		"Accelerators: 0/0 alloc",
		"DRA: Unavailable",
		"Device Pools & Slices (0)",
		"Claims & Accelerator Pods (0)",
		"DRA API unavailable / CPU-only cluster",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected %q on empty CPU-only Devices screen, got:\n%s", want, text)
		}
	}
}

func TestDevicesPage_RenderFilterSortExpandAndInspect(t *testing.T) {
	t.Cleanup(func() {
		_, _ = ui.ResolveAndApplyTheme("dark", "truecolor")
	})

	podObj := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "prod", Name: "infer-0"},
		Spec: corev1.PodSpec{
			NodeName: "gpu-node-1",
			Containers: []corev1.Container{{
				Name:  "server",
				Image: "nvcr.io/nvidia/tritonserver:latest",
			}},
		},
		Status: corev1.PodStatus{Phase: corev1.PodPhase("Running")},
	}
	fakeCS := fake.NewSimpleClientset(podObj)
	client := k8s.NewWithClient(fakeCS, k8s.AllNamespaces, "ctx", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := client.Controller().StartInformers(ctx, time.Second, time.Second); err != nil {
		t.Fatalf("StartInformers failed: %v", err)
	}

	app := application.New(client, nil)
	var drilledNS, drilledPod string
	app.SetPodDetailCallback(func(ns, pod string) {
		drilledNS = ns
		drilledPod = pod
	})

	page := New(app, "Devices")
	app.RegisterPage(application.PageDescriptor{
		ID:         "devices",
		Title:      "Devices",
		Key:        '6',
		RootType:   application.PageDevices,
		Panel:      page,
		ChildNames: []string{"devices", "claims"},
	})
	if err := app.Setup(ctx); err != nil {
		t.Fatalf("Setup failed: %v", err)
	}

	snap := sampleDevicesSnapshot(time.Now().UTC())
	page.applySnapshot(snap)

	ts, err := ui.NewTestScreen(170, 40)
	if err != nil {
		t.Fatalf("NewTestScreen failed: %v", err)
	}
	t.Cleanup(ts.Close)

	ts.Draw(app.RootPrimitive())
	text := ts.Text()
	for _, want := range []string{
		"Accelerators: 3/6 alloc",
		"DRA: Active (1 slices)",
		"Claims: 2/2 bound",
		"Pods: 1",
		"Tainted: 1",
		"Classes: 1",
		"Device Pools & Slices (2)",
		"nvidia.com/gpu",
		"gpu.nvidia.com",
		"Claims & Accelerator Pods (3)",
		"train-claim",
		"infer-0",
		"ksm-only-claim",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected %q on Devices screen, got:\n%s", want, text)
		}
	}

	// Verify sorting on pools table using 'a' (ALLOC/TOTAL).
	app.Focus(page.pools.table)
	dispatchDevicesKey(app, page.pools.table, tcell.NewEventKey(tcell.KeyRune, 'a', tcell.ModNone))
	if col, asc := page.pools.ctrl.GetSortParams(); col != "ALLOC/TOTAL" || !asc {
		t.Fatalf("expected sort by ALLOC/TOTAL asc, got (%q, %v)", col, asc)
	}
	if len(page.pools.displayed) != 2 || page.pools.displayed[0].Resource != "gpu.nvidia.com" {
		t.Fatalf("expected DRA pool (alloc=1) sorted first, got %+v", page.pools.displayed)
	}

	// Verify namespace filter scopes claims table and recomputes summary.
	page.SetNamespaceFilter("ml")
	if len(page.claims.displayed) != 1 || page.claims.displayed[0].Name != "train-claim" {
		t.Fatalf("expected namespace filter 'ml' to leave train-claim only, got %+v", page.claims.displayed)
	}
	page.SetNamespaceFilter("")

	// Verify '/' row filter on claims table and Esc clear.
	app.Focus(page.claims.table)
	dispatchDevicesKey(app, page.claims.table, tcell.NewEventKey(tcell.KeyRune, '/', tcell.ModNone))
	for _, ch := range "infer" {
		dispatchDevicesKey(app, page.claims.table, tcell.NewEventKey(tcell.KeyRune, ch, tcell.ModNone))
	}
	dispatchDevicesKey(app, page.claims.table, tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone))
	if len(page.claims.displayed) != 1 || page.claims.displayed[0].Name != "infer-0" {
		t.Fatalf("expected row filter 'infer' to leave infer-0, got %+v", page.claims.displayed)
	}
	if !page.HandleEscape() || len(page.claims.displayed) != 3 {
		t.Fatalf("expected HandleEscape to clear filter and restore 3 claims, got %d", len(page.claims.displayed))
	}

	// Verify 'x' expand toggle and Esc collapse.
	dispatchDevicesKey(app, page.claims.table, tcell.NewEventKey(tcell.KeyRune, 'x', tcell.ModNone))
	if !page.IsExpanded() {
		t.Fatal("expected page.IsExpanded() = true after 'x'")
	}
	if !page.HandleEscape() || page.IsExpanded() {
		t.Fatal("expected HandleEscape to collapse expanded table")
	}

	// Verify 'v' opens YAML modal for ResourceClaim (train-claim, sorted second by NS: ai < ml < prod).
	// Order by NS asc: row 1 = ai/ksm-only-claim, row 2 = ml/train-claim, row 3 = prod/infer-0.
	page.claims.table.Select(2, 0)
	dispatchDevicesKey(app, page.claims.table, tcell.NewEventKey(tcell.KeyRune, 'v', tcell.ModNone))
	ts.Draw(app.RootPrimitive())
	if !strings.Contains(ts.Text(), "ResourceClaim YAML: ml/train-claim") {
		t.Fatalf("expected ResourceClaim YAML modal on 'v', got:\n%s", ts.Text())
	}
	dispatchDevicesKey(app, app.FocusedPrimitive(), tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone))
	ts.Draw(app.RootPrimitive())
	if strings.Contains(ts.Text(), "ResourceClaim YAML: ml/train-claim") {
		t.Fatalf("expected ResourceClaim YAML modal closed on Esc, got:\n%s", ts.Text())
	}

	// Verify Enter on KSM-only claim (ai/ksm-only-claim, no pod cached & Raw == nil) does not panic or open YAML modal.
	page.claims.table.Select(1, 0)
	dispatchDevicesKey(app, page.claims.table, tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone))
	if app.HasActiveModalPage() {
		t.Fatal("expected no YAML modal for KSM-only claim without Raw object")
	}

	// Verify Enter on Pod consumer (prod/infer-0, present in fake informer) drills into PodDetail.
	page.claims.table.Select(3, 0)
	dispatchDevicesKey(app, page.claims.table, tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone))
	if drilledNS != "prod" || drilledPod != "infer-0" {
		t.Fatalf("expected NavigateToPodDetail(prod, infer-0), got (%q, %q)", drilledNS, drilledPod)
	}
}
