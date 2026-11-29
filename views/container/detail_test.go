package container

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/vladimirvivien/ktop/k8s"
	"github.com/vladimirvivien/ktop/ui"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestContainerDetailPanel_UniformDetailColumnsAndExpand(t *testing.T) {
	ts, err := ui.NewTestScreen(184, 44)
	if err != nil {
		t.Fatalf("NewTestScreen failed: %v", err)
	}
	t.Cleanup(ts.Close)

	panel := NewDetailPanel()
	panel.SetAppFocus(ts.Focus)
	panel.SetQueueUpdateFunc(func(fn func()) { fn() })

	longImage := "ghcr.io/myorg/api-svc:v1.2.3-build99"
	longCmd := "/usr/local/bin/api-svc --serve-http"
	longArgs := "--workers=16 --log-format=json-v2"

	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "prod", Name: "web-0"},
		Spec: corev1.PodSpec{
			NodeName: "worker-1",
			Containers: []corev1.Container{
				{
					Name:    "api",
					Image:   longImage,
					Command: []string{longCmd},
					Args:    []string{longArgs},
					Env:     []corev1.EnvVar{{Name: "LOG_LEVEL", Value: "debug"}},
					VolumeMounts: []corev1.VolumeMount{
						{Name: "cfg", MountPath: "/etc/config", ReadOnly: true},
					},
				},
			},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			PodIP: "10.244.0.15",
			ContainerStatuses: []corev1.ContainerStatus{
				{
					Name:        "api",
					Ready:       true,
					ContainerID: "containerd://0123456789abcdef0123456789abcdef",
					ImageID:     "docker-pullable://sha256:abcdef0123456789",
					State:       corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
				},
			},
		},
	}

	panel.SetGetPodFunc(func(_ context.Context, _, _ string) (*corev1.Pod, error) {
		return pod, nil
	})
	panel.SetLogStreamFunc(func(_ context.Context, _, _ string, _ k8s.LogOptions) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("server listening on :8080\n")), nil
	})

	specTriggered := false
	backCalled := false
	panel.SetOnShowSpec(func(namespace, podName, containerName string, spec *corev1.Container) {
		if namespace == "prod" && podName == "web-0" && containerName == "api" && spec != nil {
			specTriggered = true
		}
	})
	panel.SetOnBack(func() { backCalled = true })

	panel.ShowContainer("prod", "web-0", "api")
	t.Cleanup(panel.Cleanup)

	root := panel.GetRootView()
	ts.Draw(root)
	panel.InitFocus()
	ts.Draw(root)

	if got := panel.GetFocusedPanelName(); got != "logs" {
		t.Fatalf("expected InitFocus to land on %q, got %q", "logs", got)
	}

	// 'x' on Logs expands Logs full-height and HandleEscape collapses it without closing.
	ts.SendRune(root, 'x')
	if !panel.IsExpanded() {
		t.Fatal("expected Logs expanded after 'x'")
	}
	ts.Draw(root)
	if !strings.Contains(ts.Text(), "expanded") || strings.Contains(ts.Text(), "Container Detail") {
		t.Fatalf("expected expanded Logs hiding Container Detail, got:\n%s", ts.Text())
	}
	if !panel.HandleEscape() || panel.IsExpanded() || backCalled {
		t.Fatal("expected HandleEscape to collapse Logs expand without calling onBack")
	}

	// Tab switches focus to Container Detail.
	ts.SendKey(root, tcell.KeyTab, 0, tcell.ModNone)
	if got := panel.GetFocusedPanelName(); got != "detail" {
		t.Fatalf("expected Tab to move focus to %q, got %q", "detail", got)
	}
	ts.Draw(root)
	if !strings.Contains(ts.Text(), "▸ Container Info") {
		t.Fatalf("expected active column marker on Container Info, got:\n%s", ts.Text())
	}

	// Right / Left arrow switches sub-columns.
	ts.SendKey(root, tcell.KeyRight, 0, tcell.ModNone)
	ts.Draw(root)
	if !strings.Contains(ts.Text(), "▸ State Details") {
		t.Fatalf("expected active column on State Details after Right arrow, got:\n%s", ts.Text())
	}
	ts.SendKey(root, tcell.KeyLeft, 0, tcell.ModNone)
	ts.Draw(root)
	if !strings.Contains(ts.Text(), "▸ Container Info") {
		t.Fatalf("expected active column restored to Container Info after Left arrow, got:\n%s", ts.Text())
	}

	// 'x' expands Container Detail hiding Logs and displaying untruncated/extra fields.
	ts.SendRune(root, 'x')
	if !panel.IsExpanded() {
		t.Fatal("expected Container Detail expanded after 'x'")
	}
	ts.Draw(root)
	expandedText := ts.Text()
	for _, want := range []string{
		"[expanded]",
		longImage,
		longCmd,
		longArgs,
		"Env:LOG_LEVEL",
		"/etc/config <- cfg (ro)",
	} {
		if !strings.Contains(expandedText, want) {
			t.Fatalf("expected %q in expanded Container Detail, got:\n%s", want, expandedText)
		}
	}
	if strings.Contains(expandedText, "Logs (") {
		t.Fatalf("expected Logs hidden while Container Detail expanded, got:\n%s", expandedText)
	}

	// HandleEscape collapses expand without invoking onBack.
	if !panel.HandleEscape() || panel.IsExpanded() || backCalled {
		t.Fatal("expected HandleEscape to collapse Container Detail expand without calling onBack")
	}

	// Enter, 'v', and 's' trigger spec modal on focused Container Detail.
	ts.SendKey(root, tcell.KeyEnter, 0, tcell.ModNone)
	if !specTriggered {
		t.Fatal("expected Enter on focused Container Detail to trigger ShowSpec")
	}
	specTriggered = false
	ts.SendRune(root, 'v')
	if !specTriggered {
		t.Fatal("expected 'v' on focused Container Detail to trigger ShowSpec")
	}
	specTriggered = false
	ts.SendRune(root, 's')
	if !specTriggered {
		t.Fatal("expected 's' on focused Container Detail to trigger ShowSpec")
	}
}
