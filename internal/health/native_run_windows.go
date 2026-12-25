package health

import (
	"runtime"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

var procCancelSynchronousIo = windows.NewLazySystemDLL("kernel32.dll").NewProc("CancelSynchronousIo")

// Cancelling a stuck native read: the device handles are synchronous, so
// a query a driver does not complete blocks its thread in
// DeviceIoControl. CancelSynchronousIo on that thread asks the driver to
// cancel it (most storage drivers do, then the call fails with
// ERROR_OPERATION_ABORTED and the read goes on to its next query, which is
// cancelled in turn if it blocks too).
const (
	// cancelEvery is how often the stuck thread's I/O is cancelled again.
	cancelEvery = time.Second
	// cancelFor is how long it is tried before the read is left to the OS.
	cancelFor = time.Minute
)

// runNative reads dev on a goroutine locked to its OS thread and sends the
// result on ch. stop, called when the read is given up on, cancels the
// thread's synchronous I/O until the read returns (or for cancelFor).
func runNative(dev Device, ch chan<- Health) (stop func()) {
	return runOnThread(func() Health { return readNative(dev) }, ch)
}

// runOnThread runs read as runNative does.
func runOnThread(read func() Health, ch chan<- Health) (stop func()) {
	t := &nativeThread{started: make(chan struct{}), done: make(chan struct{})}
	go func() {
		runtime.LockOSThread()
		if h, err := windows.OpenThread(windows.THREAD_TERMINATE, false, windows.GetCurrentThreadId()); err == nil {
			t.handle = h
		}
		close(t.started)
		h := read()
		t.finish()
		runtime.UnlockOSThread()
		ch <- h
	}()
	return func() { go t.cancelUntilDone() }
}

// nativeThread is the thread of a native read, for cancelling its I/O.
type nativeThread struct {
	started chan struct{}
	done    chan struct{}
	// mu keeps finish from letting the thread go (to other goroutines)
	// while its I/O is being cancelled.
	mu       sync.Mutex
	finished bool
	handle   windows.Handle
}

// finish marks the read done and closes the thread handle; afterwards the
// thread is never cancelled again.
func (t *nativeThread) finish() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.finished = true
	if t.handle != 0 {
		_ = windows.CloseHandle(t.handle)
		t.handle = 0
	}
	close(t.done)
}

// cancel cancels the thread's pending synchronous I/O, unless the read has
// finished.
func (t *nativeThread) cancel() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.finished && t.handle != 0 {
		_, _, _ = procCancelSynchronousIo.Call(uintptr(t.handle))
	}
}

func (t *nativeThread) cancelUntilDone() {
	<-t.started
	tick := time.NewTicker(cancelEvery)
	defer tick.Stop()
	deadline := time.After(cancelFor)
	for {
		t.cancel()
		select {
		case <-t.done:
			return
		case <-deadline:
			return
		case <-tick.C:
		}
	}
}
