package health

import (
	"context"
	"runtime"

	"golang.org/x/sys/windows"
)

// runBounded runs fn on a goroutine locked to its OS thread and waits for
// it until ctx ends or selfTestNativeTimeout passes; it reports whether fn
// returned. A call given up on has its synchronous I/O cancelled the way
// a stuck health read's is (see runNative).
func runBounded(ctx context.Context, fn func()) bool {
	ctx, cancel := context.WithTimeout(ctx, selfTestNativeTimeout)
	defer cancel()
	t := &nativeThread{started: make(chan struct{}), done: make(chan struct{})}
	go func() {
		runtime.LockOSThread()
		if h, err := windows.OpenThread(windows.THREAD_TERMINATE, false, windows.GetCurrentThreadId()); err == nil {
			t.handle = h
		}
		close(t.started)
		fn()
		t.finish()
		runtime.UnlockOSThread()
	}()
	select {
	case <-t.done:
		return true
	case <-ctx.Done():
		go t.cancelUntilDone()
		return false
	}
}
