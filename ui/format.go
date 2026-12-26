package ui

import (
	"time"

	"github.com/vladimirvivien/ktop/internal/format"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

// FormatMemory formats a memory quantity in the most appropriate unit (Mi or Gi).
func FormatMemory(qty *resource.Quantity) string {
	return format.Memory(qty)
}

// FormatCPU formats a CPU quantity in millicores (e.g., "250m" or "n/a").
func FormatCPU(q *resource.Quantity) string {
	return format.CPU(q)
}

// FormatDuration formats a duration into a concise human-readable string (e.g. "45s", "12m", "3h", "5d").
func FormatDuration(d time.Duration) string {
	return format.Duration(d)
}

// FormatEventAge returns human-readable age of an event (e.g. "5m", "2h", "3d" or "?").
func FormatEventAge(event corev1.Event) string {
	return format.EventAge(event)
}

// TruncateKey shortens a Kubernetes label or annotation key for compact display.
func TruncateKey(key string) string {
	return format.TruncateKey(key)
}

// AdaptiveRateMax updates a running peak rate and returns an effective maximum
// rate scaled with a minimum baseline (default 512 KB/s).
func AdaptiveRateMax(currentRate float64, peakRate *float64, minBaseline float64) float64 {
	return format.AdaptiveRateMax(currentRate, peakRate, minBaseline)
}

// CycleFocus moves focus index forward or backward within a slice of items.
func CycleFocus(currentIdx int, count int, reverse bool) int {
	return format.CycleFocus(currentIdx, count, reverse)
}

// FormatBytesRate formats bytes/sec as human-readable (e.g., "1.2M/s").
func FormatBytesRate(bytesPerSec float64) string {
	return format.BytesRate(bytesPerSec)
}

// FormatBytes formats bytes as human-readable (e.g., "1.2G").
func FormatBytes(bytes int64) string {
	return format.Bytes(bytes)
}

// Truncate truncates a string to max length, adding "..." if truncated.
func Truncate(s string, maxLen int) string {
	return format.Truncate(s, maxLen)
}
