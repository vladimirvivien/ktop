package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/vladimirvivien/ktop/ui"
)

func TestApplication_ReconnectKeyDoesNotSelfDeadlock(t *testing.T) {
	t.Cleanup(func() {
		_, _ = ui.ResolveAndApplyTheme("dark", "truecolor")
	})

	simScreen := tcell.NewSimulationScreen("UTF-8")
	if err := simScreen.Init(); err != nil {
		t.Fatalf("SimulationScreen.Init failed: %v", err)
	}

	app := New(nil, nil)
	app.tviewApp.SetScreen(simScreen)
	if err := app.setup(context.Background()); err != nil {
		t.Fatalf("setup failed: %v", err)
	}

	reconnected := make(chan struct{}, 1)
	app.GetAPIHealthTracker().SetOnTryReconnect(func() {
		select {
		case reconnected <- struct{}{}:
		default:
		}
	})

	runErr := make(chan error, 1)
	go func() {
		runErr <- app.tviewApp.Run()
	}()
	t.Cleanup(func() {
		app.Stop()
		select {
		case <-runErr:
		case <-time.After(2 * time.Second):
		}
	})

	// Drive tracker into APIDisconnected while the event loop is active so
	// state-change QueueUpdateDraw calls drain cleanly.
	for i := 0; i <= 5; i++ {
		app.GetAPIHealthTracker().ReportError(errors.New("connection refused"))
	}
	if !app.IsAPIDisconnected() {
		t.Fatalf("expected API state to be disconnected, got %v", app.GetAPIHealth())
	}

	// Execute 'R' directly on the tview main loop goroutine (via QueueUpdateDraw)
	// to verify TryReconnect does not block the main loop waiting on QueueUpdateDraw.
	keyDone := make(chan struct{})
	app.QueueUpdateDraw(func() {
		rem := app.HandleInput(tcell.NewEventKey(tcell.KeyRune, 'R', tcell.ModNone))
		if rem != nil {
			t.Errorf("expected 'R' while disconnected to be consumed, got %v", rem)
		}
		close(keyDone)
	})

	select {
	case <-keyDone:
	case <-time.After(2 * time.Second):
		t.Fatal("pressing 'R' on UI goroutine deadlocked")
	}

	select {
	case <-reconnected:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for TryReconnect callback after pressing 'R'")
	}
}
