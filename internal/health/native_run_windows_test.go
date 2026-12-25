package health

import (
	"errors"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// A read blocked in synchronous I/O (here a pipe nobody writes to) is
// cancelled by stop, and its result still arrives.
func TestRunOnThreadCancels(t *testing.T) {
	var r, w windows.Handle
	if err := windows.CreatePipe(&r, &w, nil, 0); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(r); _ = windows.CloseHandle(w) }()
	var readErr error
	ch := make(chan Health, 1)
	stop := runOnThread(func() Health {
		var b [1]byte
		var n uint32
		readErr = windows.ReadFile(r, b[:], &n, nil)
		return Health{Device: "pipe"}
	}, ch)
	select {
	case <-ch:
		t.Fatal("the pipe read returned without data")
	case <-time.After(100 * time.Millisecond):
	}
	stop()
	select {
	case h := <-ch:
		if h.Device != "pipe" || !errors.Is(readErr, windows.ERROR_OPERATION_ABORTED) {
			t.Errorf("%+v, read error %v", h, readErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the blocked read was not cancelled")
	}
}
