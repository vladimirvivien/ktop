package runtime

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vladimirvivien/ktop/health"
	"github.com/vladimirvivien/ktop/internal/snapshot"
)

type fakeProvider struct {
	waitErr  error
	captures atomic.Int32
	capErr   error
}

func (f *fakeProvider) WaitReady(_ context.Context) error {
	return f.waitErr
}

func (f *fakeProvider) Capture(_ context.Context) (*snapshot.Snapshot, error) {
	n := f.captures.Add(1)
	if f.capErr != nil {
		return nil, f.capErr
	}
	return &snapshot.Snapshot{
		Timestamp: time.Now(),
		Summary: snapshot.SummaryData{
			AllocatableCPUMillis:   4000,
			UsageCPUMillis:         int64(n) * 200,
			AllocatableMemoryBytes: 8192,
			UsageMemoryBytes:       2048,
		},
	}, nil
}

func TestMetricsHealthDebouncer(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	d := NewMetricsHealthDebouncer(false)
	d.now = func() time.Time { return now }

	// Initial startup: first healthy signal connects immediately.
	if tr := d.Update(true, true); tr != MetricsTransitionConnected {
		t.Fatalf("initial healthy transition = %v, want Connected", tr)
	}

	// Disconnect fires immediately.
	if tr := d.Update(false, true); tr != MetricsTransitionDisconnected {
		t.Fatalf("disconnect transition = %v, want Disconnected", tr)
	}

	// Recovery too soon after error (<5s) is suppressed even with 2 OKs.
	now = now.Add(2 * time.Second)
	if tr := d.Update(true, true); tr != MetricsTransitionNone {
		t.Fatalf("first premature OK transition = %v, want None", tr)
	}
	if tr := d.Update(true, true); tr != MetricsTransitionNone {
		t.Fatalf("second premature OK transition = %v, want None", tr)
	}

	// After >=5s and >=2 consecutive OKs, recovery succeeds.
	now = now.Add(4 * time.Second)
	if tr := d.Update(true, true); tr != MetricsTransitionConnected {
		t.Fatalf("debounced recovery transition = %v, want Connected", tr)
	}

	// When API is unhealthy, transitions are suppressed.
	if tr := d.Update(false, false); tr != MetricsTransitionNone {
		t.Fatalf("API-unhealthy transition = %v, want None", tr)
	}
}

func TestLiveRuntime_StreamsSnapshotsAndHistory(t *testing.T) {
	prov := &fakeProvider{}

	var (
		mu        sync.Mutex
		snapshots []*snapshot.Snapshot
		statuses  []StatusEvent
	)
	doneCh := make(chan struct{})
	var closeOnce sync.Once

	rt, err := NewLiveRuntime(nil, nil, LiveOptions{
		Provider:     prov,
		PollInterval: 20 * time.Millisecond,
		OnSnapshot: func(s *snapshot.Snapshot) {
			mu.Lock()
			snapshots = append(snapshots, s)
			count := len(snapshots)
			mu.Unlock()
			if count >= 2 {
				closeOnce.Do(func() { close(doneCh) })
			}
		},
		OnStatus: func(ev StatusEvent) {
			mu.Lock()
			statuses = append(statuses, ev)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("NewLiveRuntime failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- rt.Run(ctx)
	}()

	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("timed out waiting for live snapshots")
	}

	rt.TriggerRefresh()
	time.Sleep(30 * time.Millisecond)
	rt.Stop()

	if err := <-errCh; err != nil {
		t.Fatalf("Run returned unexpected error: %v", err)
	}

	mu.Lock()
	snapCount := len(snapshots)
	statusCount := len(statuses)
	mu.Unlock()

	if snapCount < 2 {
		t.Fatalf("expected >=2 snapshots, got %d", snapCount)
	}
	if statusCount == 0 {
		t.Fatalf("expected initial status event")
	}
	if rt.History().Len() < 2 {
		t.Fatalf("expected history store to accumulate >=2 samples, got %d", rt.History().Len())
	}
}

func TestLiveRuntime_APIHealthAndAsyncReconnect(t *testing.T) {
	prov := &fakeProvider{}

	reconnected := make(chan struct{}, 1)
	apiEvents := make(chan APIHealthEvent, 16)

	rt, err := NewLiveRuntime(nil, nil, LiveOptions{
		Provider: prov,
		OnAPIHealth: func(ev APIHealthEvent) {
			apiEvents <- ev
		},
	})
	if err != nil {
		t.Fatalf("NewLiveRuntime failed: %v", err)
	}

	rt.APIHealthTracker().SetOnTryReconnect(func() {
		select {
		case reconnected <- struct{}{}:
		default:
		}
	})

	for i := 0; i < 6; i++ {
		rt.APIHealthTracker().ReportError(errors.New("connection refused"))
	}
	if !rt.IsAPIDisconnected() {
		t.Fatalf("expected API state to reach APIDisconnected after exhausting retries, got %v", rt.APIState())
	}

	var sawDisconnected bool
	for len(apiEvents) > 0 {
		ev := <-apiEvents
		if ev.State == health.APIDisconnected {
			sawDisconnected = true
		}
	}
	if !sawDisconnected {
		t.Fatal("expected APIDisconnected event")
	}

	rt.TryReconnect()
	select {
	case <-reconnected:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for async TryReconnect")
	}
}
