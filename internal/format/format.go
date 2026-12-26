package format

import (
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

// Memory formats a memory quantity in Mi or Gi (using Gi only when >= 10Gi to
// match kubectl conventions) as a fixed-width 6-character column string.
func Memory(qty *resource.Quantity) string {
	if qty == nil {
		return "   0Mi"
	}

	bytes := qty.Value()
	if bytes == 0 {
		return "   0Mi"
	}

	mi := bytes / (1024 * 1024)
	if mi >= 10240 {
		gi := bytes / (1024 * 1024 * 1024)
		return fmt.Sprintf("%4dGi", gi)
	}
	return fmt.Sprintf("%4dMi", mi)
}

// CPU formats a CPU quantity in millicores (e.g. "250m" or "n/a").
func CPU(q *resource.Quantity) string {
	if q == nil {
		return "n/a"
	}
	return fmt.Sprintf("%dm", q.MilliValue())
}

// Cores formats a millicore value as decimal cores (e.g. "1.37").
func Cores(millis int64) string {
	if millis <= 0 {
		return "0.00"
	}
	return fmt.Sprintf("%.2f", float64(millis)/1000.0)
}

// Duration formats a duration into a concise human-readable string ("45s", "12m", "3h", "5d").
func Duration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// Uptime formats elapsed time since a creation timestamp ("14d 6h", "3h 12m", "45m").
func Uptime(since time.Time) string {
	if since.IsZero() {
		return "n/a"
	}
	d := time.Since(since)
	if d < 0 {
		d = 0
	}
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	if days > 0 {
		return fmt.Sprintf("%dd %dh", days, hours)
	}
	mins := int(d.Minutes()) % 60
	if hours > 0 {
		return fmt.Sprintf("%dh %dm", hours, mins)
	}
	return fmt.Sprintf("%dm", mins)
}

// EventAge returns the human-readable age of a core/v1 Event (or "?" if unset).
func EventAge(event corev1.Event) string {
	var eventTime time.Time
	if !event.LastTimestamp.IsZero() {
		eventTime = event.LastTimestamp.Time
	} else if !event.EventTime.IsZero() {
		eventTime = event.EventTime.Time
	} else if !event.FirstTimestamp.IsZero() {
		eventTime = event.FirstTimestamp.Time
	} else {
		return "?"
	}
	return Duration(time.Since(eventTime))
}

// TruncateKey shortens a Kubernetes label or annotation key for compact display.
func TruncateKey(key string) string {
	key = strings.TrimPrefix(key, "kubernetes.io/")
	key = strings.TrimPrefix(key, "node.kubernetes.io/")
	key = strings.TrimPrefix(key, "topology.kubernetes.io/")
	if len(key) > 25 {
		key = key[:22] + "..."
	}
	return key
}

// AdaptiveRateMax updates a running peak rate and returns an effective maximum
// rate bounded below by minBaseline (default 512 KiB/s).
func AdaptiveRateMax(currentRate float64, peakRate *float64, minBaseline float64) float64 {
	if minBaseline <= 0 {
		minBaseline = 512 * 1024
	}
	if currentRate > *peakRate {
		*peakRate = currentRate
	}
	effectiveMax := *peakRate
	if effectiveMax < minBaseline {
		effectiveMax = minBaseline
	}
	return effectiveMax
}

// CycleFocus moves a focus index forward or backward with wrap-around.
func CycleFocus(currentIdx int, count int, reverse bool) int {
	if count <= 0 {
		return 0
	}
	if reverse {
		next := currentIdx - 1
		if next < 0 {
			next = count - 1
		}
		return next
	}
	return (currentIdx + 1) % count
}

// BytesRate formats bytes/sec as a compact human-readable string (e.g. "1.2M/s").
func BytesRate(bytesPerSec float64) string {
	if bytesPerSec < 0 {
		bytesPerSec = 0
	}
	if bytesPerSec < 1024 {
		return fmt.Sprintf("%.0fB/s", bytesPerSec)
	}
	if bytesPerSec < 1024*1024 {
		return fmt.Sprintf("%.1fK/s", bytesPerSec/1024)
	}
	if bytesPerSec < 1024*1024*1024 {
		return fmt.Sprintf("%.1fM/s", bytesPerSec/(1024*1024))
	}
	return fmt.Sprintf("%.1fG/s", bytesPerSec/(1024*1024*1024))
}

// Bytes formats a byte count as a compact human-readable string (e.g. "1.2G").
func Bytes(bytes int64) string {
	if bytes < 0 {
		bytes = 0
	}
	if bytes < 1024 {
		return fmt.Sprintf("%dB", bytes)
	}
	if bytes < 1024*1024 {
		return fmt.Sprintf("%.1fK", float64(bytes)/1024)
	}
	if bytes < 1024*1024*1024 {
		return fmt.Sprintf("%.1fM", float64(bytes)/(1024*1024))
	}
	return fmt.Sprintf("%.1fG", float64(bytes)/(1024*1024*1024))
}

// Truncate shortens s to at most maxLen bytes, appending "..." when truncated.
func Truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return s[:maxLen]
	}
	return s[:maxLen-3] + "..."
}
