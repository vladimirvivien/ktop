package format

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestMemoryAndCPU(t *testing.T) {
	if got := Memory(nil); got != "   0Mi" {
		t.Fatalf("Memory(nil) = %q, want %q", got, "   0Mi")
	}
	q15 := resource.MustParse("15Gi")
	if got := Memory(&q15); got != "  15Gi" {
		t.Fatalf("Memory(15Gi) = %q, want %q", got, "  15Gi")
	}
	q2 := resource.MustParse("2Gi")
	if got := Memory(&q2); got != "2048Mi" {
		t.Fatalf("Memory(2Gi) = %q, want %q", got, "2048Mi")
	}
	if got := CPU(nil); got != "n/a" {
		t.Fatalf("CPU(nil) = %q, want n/a", got)
	}
	qc := resource.MustParse("250m")
	if got := CPU(&qc); got != "250m" {
		t.Fatalf("CPU(250m) = %q, want 250m", got)
	}
	if got := Cores(1370); got != "1.37" {
		t.Fatalf("Cores(1370) = %q, want 1.37", got)
	}
}

func TestDurationUptimeAndEventAge(t *testing.T) {
	if got := Duration(45 * time.Second); got != "45s" {
		t.Fatalf("Duration(45s) = %q", got)
	}
	if got := Duration(48 * time.Hour); got != "2d" {
		t.Fatalf("Duration(48h) = %q", got)
	}
	if got := Uptime(time.Time{}); got != "n/a" {
		t.Fatalf("Uptime(zero) = %q, want n/a", got)
	}
	if got := Uptime(time.Now().Add(-26 * time.Hour)); got != "1d 2h" {
		t.Fatalf("Uptime(26h) = %q, want 1d 2h", got)
	}
	if got := EventAge(corev1.Event{}); got != "?" {
		t.Fatalf("EventAge(empty) = %q, want ?", got)
	}
	ev := corev1.Event{LastTimestamp: metav1.Time{Time: time.Now().Add(-5 * time.Minute)}}
	if got := EventAge(ev); got != "5m" && got != "4m" {
		t.Fatalf("EventAge(5m) = %q, want ~5m", got)
	}
}

func TestBytesRatesAndStrings(t *testing.T) {
	if got := Bytes(2048); got != "2.0K" {
		t.Fatalf("Bytes(2048) = %q", got)
	}
	if got := BytesRate(1024 * 1024); got != "1.0M/s" {
		t.Fatalf("BytesRate(1MiB/s) = %q", got)
	}
	if got := Truncate("abcdefgh", 6); got != "abc..." {
		t.Fatalf("Truncate = %q", got)
	}
	if got := TruncateKey("kubernetes.io/hostname"); got != "hostname" {
		t.Fatalf("TruncateKey = %q", got)
	}
	if got := CycleFocus(0, 3, true); got != 2 {
		t.Fatalf("CycleFocus = %d, want 2", got)
	}
}
