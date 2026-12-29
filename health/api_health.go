package health

import (
	"fmt"
	"log/slog"
	"sync"
	"time"
)

// APIState represents the current health state of the Kubernetes API connection
type APIState int

const (
	APIHealthy      APIState = iota // Connected and working
	APIUnhealthy                    // Experiencing errors, retrying
	APIDisconnected                 // Given up, waiting for manual reconnect
)

func (s APIState) String() string {
	switch s {
	case APIHealthy:
		return "Healthy"
	case APIUnhealthy:
		return "Unhealthy"
	case APIDisconnected:
		return "Disconnected"
	default:
		return "Unknown"
	}
}

// APIHealthTracker monitors Kubernetes API server health with retry logic
type APIHealthTracker struct {
	state            APIState
	retryCount       int
	maxRetries       int
	baseBackoff      time.Duration
	lastError        error
	lastSuccessTime  time.Time
	lastErrorTime    time.Time // Track when we last saw an error
	retryTimer       *time.Timer
	consecutiveOK    int           // Consecutive successful checks needed to recover
	requiredConsecOK int           // Number of consecutive OKs required before declaring healthy
	minUnhealthyTime time.Duration // Minimum time to stay unhealthy before recovery
	mu               sync.RWMutex

	// Callbacks
	onStateChange  func(APIState, string) // For toast notifications
	onHealthy      func()                 // Resume normal operation
	onDisconnected func()                 // Zero out UI values
	onTryReconnect func()                 // Trigger immediate health check
}

const (
	// DefaultMaxRetries is the default number of automatic reconnect attempts
	// before transitioning to APIDisconnected (shared by startup and mid-session).
	DefaultMaxRetries = 5

	// DefaultBaseBackoff is the initial exponential backoff delay (2s, 4s, 8s, 16s, 32s).
	DefaultBaseBackoff = 2 * time.Second
)

// BackoffForAttempt returns the exponential backoff delay for a 1-based retry
// attempt (base * 2^(attempt-1)).
func BackoffForAttempt(base time.Duration, attempt int) time.Duration {
	if base <= 0 {
		base = DefaultBaseBackoff
	}
	if attempt < 1 {
		attempt = 1
	}
	shift := attempt - 1
	if shift > 10 {
		shift = 10
	}
	return base * time.Duration(1<<shift)
}

// NewAPIHealthTracker creates a new health tracker with the given state change callback
func NewAPIHealthTracker(onStateChange func(APIState, string)) *APIHealthTracker {
	return &APIHealthTracker{
		state:            APIHealthy,
		maxRetries:       DefaultMaxRetries,
		baseBackoff:      DefaultBaseBackoff,
		lastSuccessTime:  time.Now(),
		onStateChange:    onStateChange,
		requiredConsecOK: 3,                // Require 3 consecutive successful checks before declaring healthy
		minUnhealthyTime: 10 * time.Second, // Must stay unhealthy for at least 10 seconds before recovery
	}
}

// SetOnHealthy sets the callback for when connection becomes healthy
func (h *APIHealthTracker) SetOnHealthy(callback func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onHealthy = callback
}

// SetOnDisconnected sets the callback for when connection is lost after all retries
func (h *APIHealthTracker) SetOnDisconnected(callback func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onDisconnected = callback
}

// SetOnTryReconnect sets the callback for when user requests reconnection
// This allows the controller to trigger an immediate health check
func (h *APIHealthTracker) SetOnTryReconnect(callback func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onTryReconnect = callback
}

// ReportSuccess should be called when an API operation succeeds
func (h *APIHealthTracker) ReportSuccess() {
	h.mu.Lock()

	h.lastSuccessTime = time.Now()
	h.lastError = nil

	// Cancel any pending retry timer
	if h.retryTimer != nil {
		h.retryTimer.Stop()
		h.retryTimer = nil
	}

	// If already healthy, just reset consecutive counter and return
	if h.state == APIHealthy {
		h.consecutiveOK = h.requiredConsecOK // Keep it at max
		h.mu.Unlock()
		return
	}

	// Check if we've been unhealthy long enough to consider recovery
	// This prevents false recovery from stale/cached responses right after an error
	if !h.lastErrorTime.IsZero() && time.Since(h.lastErrorTime) < h.minUnhealthyTime {
		// Too soon after last error - don't count this success
		// This prevents flapping from cached responses
		h.mu.Unlock()
		return
	}

	// Increment consecutive success counter
	h.consecutiveOK++

	// Require multiple consecutive successes before declaring healthy
	// This prevents flapping when connection is unstable
	var (
		stateCb   func(APIState, string)
		healthyCb func()
		restored  bool
	)
	if h.consecutiveOK >= h.requiredConsecOK {
		h.state = APIHealthy
		h.retryCount = 0
		h.consecutiveOK = h.requiredConsecOK
		stateCb = h.onStateChange
		healthyCb = h.onHealthy
		restored = true
	}
	h.mu.Unlock()

	if restored {
		slog.Info("kubernetes API connection restored")
		if stateCb != nil {
			stateCb(APIHealthy, "API connection restored")
		}
		if healthyCb != nil {
			healthyCb()
		}
	}
}

// ReportError should be called when an API operation fails
func (h *APIHealthTracker) ReportError(err error) {
	h.mu.Lock()

	// Already disconnected, don't process more errors or update timestamps
	// This allows recovery when server comes back online
	if h.state == APIDisconnected {
		h.mu.Unlock()
		return
	}

	h.lastError = err
	h.lastErrorTime = time.Now()
	h.consecutiveOK = 0 // Reset consecutive success counter on any error

	var (
		stateCb        func(APIState, string)
		notifyState    APIState
		notifyMsg      string
		shouldNotify   bool
		disconnectedCb func()
		retryCount     int
	)

	// First error - transition to unhealthy
	if h.state == APIHealthy {
		h.state = APIUnhealthy
		h.retryCount = 1
		retryCount = h.retryCount
		stateCb = h.onStateChange
		notifyState = APIUnhealthy
		notifyMsg = "API connection lost. Retrying..."
		shouldNotify = stateCb != nil
		h.scheduleRetry()
	} else if h.state == APIUnhealthy {
		h.retryCount++
		retryCount = h.retryCount
		if h.retryCount > h.maxRetries {
			h.state = APIDisconnected
			stateCb = h.onStateChange
			notifyState = APIDisconnected
			notifyMsg = "API disconnected. Press R to reconnect"
			shouldNotify = stateCb != nil
			disconnectedCb = h.onDisconnected
		} else {
			stateCb = h.onStateChange
			notifyState = APIUnhealthy
			notifyMsg = fmt.Sprintf("Reconnecting... (%d/%d)", h.retryCount, h.maxRetries)
			shouldNotify = stateCb != nil
			h.scheduleRetry()
		}
	}
	h.mu.Unlock()

	slog.Warn("kubernetes API health check error", "state", notifyState.String(), "retry", retryCount, "error", err)
	if shouldNotify {
		stateCb(notifyState, notifyMsg)
	}
	if disconnectedCb != nil {
		disconnectedCb()
	}
}

// scheduleRetry sets up the next retry with exponential backoff (caller must hold h.mu).
func (h *APIHealthTracker) scheduleRetry() {
	// Cancel existing timer
	if h.retryTimer != nil {
		h.retryTimer.Stop()
	}

	// Calculate backoff: 2s, 4s, 8s, 16s, 32s
	backoff := BackoffForAttempt(h.baseBackoff, h.retryCount)

	h.retryTimer = time.AfterFunc(backoff, func() {
		h.mu.Lock()
		var (
			cb  func(APIState, string)
			msg string
		)
		if h.state == APIUnhealthy && h.onStateChange != nil {
			remaining := h.maxRetries - h.retryCount
			if remaining > 0 {
				cb = h.onStateChange
				msg = fmt.Sprintf("Retry in %v... (%d left)", backoff, remaining)
			}
		}
		h.mu.Unlock()

		if cb != nil {
			cb(APIUnhealthy, msg)
		}
	})
}

// TryReconnect attempts to reconnect when in disconnected state (called when user presses 'R').
func (h *APIHealthTracker) TryReconnect() {
	h.mu.Lock()

	if h.state != APIDisconnected {
		h.mu.Unlock()
		return
	}

	h.state = APIUnhealthy
	h.retryCount = 0
	h.lastError = nil
	h.lastErrorTime = time.Time{} // Reset error time to allow immediate recovery

	// Capture callbacks before releasing lock to avoid deadlock with QueueUpdateDraw/UI readers.
	stateCb := h.onStateChange
	reconnectCallback := h.onTryReconnect
	h.mu.Unlock()

	if stateCb != nil {
		stateCb(APIUnhealthy, "Reconnecting...")
	}

	if reconnectCallback != nil {
		go reconnectCallback()
	}
}

// GetState returns the current API health state
func (h *APIHealthTracker) GetState() APIState {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.state
}

// GetLastError returns the last error encountered
func (h *APIHealthTracker) GetLastError() error {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.lastError
}

// GetRetryCount returns the current retry count
func (h *APIHealthTracker) GetRetryCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.retryCount
}

// GetStatusMessage returns a human-readable status message
func (h *APIHealthTracker) GetStatusMessage() string {
	h.mu.RLock()
	defer h.mu.RUnlock()

	switch h.state {
	case APIHealthy:
		return "Connected"
	case APIUnhealthy:
		return fmt.Sprintf("Retrying (%d/%d)", h.retryCount, h.maxRetries)
	case APIDisconnected:
		return "Disconnected - Press R to reconnect"
	default:
		return "Unknown"
	}
}

// IsHealthy returns true if the API connection is healthy
func (h *APIHealthTracker) IsHealthy() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.state == APIHealthy
}

// IsDisconnected returns true if the API connection has been lost after all retries
func (h *APIHealthTracker) IsDisconnected() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.state == APIDisconnected
}
