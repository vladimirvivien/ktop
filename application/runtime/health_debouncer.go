package runtime

import (
	"sync"
	"time"
)

// MetricsHealthTransition indicates a debounced transition in metrics source availability.
type MetricsHealthTransition uint8

const (
	MetricsTransitionNone MetricsHealthTransition = iota
	MetricsTransitionConnected
	MetricsTransitionDisconnected
)

const (
	defaultRequiredConsecOK = 2
	defaultMinUnhealthyTime = 5 * time.Second
)

// MetricsHealthDebouncer filters transient metrics-source health flapping during
// server restarts while allowing immediate transitions on initial startup.
type MetricsHealthDebouncer struct {
	mu               sync.Mutex
	lastHealthy      bool
	consecOK         int
	lastErrorTime    time.Time
	requiredConsecOK int
	minUnhealthyTime time.Duration
	now              func() time.Time
}

// NewMetricsHealthDebouncer creates a debouncer initialized with initialHealthy.
func NewMetricsHealthDebouncer(initialHealthy bool) *MetricsHealthDebouncer {
	return &MetricsHealthDebouncer{
		lastHealthy:      initialHealthy,
		requiredConsecOK: defaultRequiredConsecOK,
		minUnhealthyTime: defaultMinUnhealthyTime,
		now:              time.Now,
	}
}

// Update records a metrics health observation and returns whether a user-visible
// state transition occurred. When apiHealthy is false, transitions are suppressed
// because API-level health notifications take precedence.
func (d *MetricsHealthDebouncer) Update(healthy bool, apiHealthy bool) MetricsHealthTransition {
	d.mu.Lock()
	defer d.mu.Unlock()

	if !apiHealthy {
		d.lastHealthy = healthy
		d.consecOK = 0
		return MetricsTransitionNone
	}

	if healthy {
		d.consecOK++
		if d.lastHealthy {
			return MetricsTransitionNone
		}

		isInitialStartup := d.lastErrorTime.IsZero()
		if !isInitialStartup {
			if d.consecOK < d.requiredConsecOK {
				return MetricsTransitionNone
			}
			if d.now().Sub(d.lastErrorTime) < d.minUnhealthyTime {
				return MetricsTransitionNone
			}
		}

		d.lastHealthy = true
		return MetricsTransitionConnected
	}

	d.consecOK = 0
	d.lastErrorTime = d.now()
	if d.lastHealthy {
		d.lastHealthy = false
		return MetricsTransitionDisconnected
	}
	return MetricsTransitionNone
}

// IsHealthy reports the debounced healthy state.
func (d *MetricsHealthDebouncer) IsHealthy() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lastHealthy
}
