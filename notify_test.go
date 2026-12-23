package main

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

// TestNotifierShutdownWhileStarting: shutting down (on the main thread)
// does not wait for a start that waits for the main thread.
func TestNotifierShutdownWhileStarting(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	calls := 0
	n := &notifier{startup: func() (*notifications.NotificationService, error) {
		calls++
		close(started)
		<-release // waiting for the main thread
		return nil, errors.New("no service")
	}}
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() { _, _ = n.start() })
	}
	<-started
	done := make(chan struct{})
	go func() {
		n.shutdown()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown waits for the service to start")
	}
	close(release)
	wg.Wait()
	if calls != 1 {
		t.Errorf("started %d times", calls)
	}
	// After shutdown nothing starts it.
	if _, err := (&notifier{closed: true}).start(); !errors.Is(err, errQuitting) {
		t.Errorf("start after shutdown: %v", err)
	}
}
