package scan

import (
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/sys/windows"
)

var procCancelSynchronousIo = windows.NewLazySystemDLL("kernel32.dll").NewProc("CancelSynchronousIo")

// stuckKey returns the volume of abs that listing calls left behind are
// counted by: its drive (c:) or share (\\server\share), from the path
// alone, so that it is known before the root is opened (which hangs on a
// dead share too).
func stuckKey(abs string, _ uint64) string {
	return strings.ToLower(filepath.VolumeName(abs))
}

// volumeName names the volume key in a message: the drive or share.
func volumeName(key, _ string) string {
	if strings.HasPrefix(key, `\\`) {
		return key
	}
	return strings.ToUpper(key) + `\`
}

// osThread is the OS thread a lister goroutine is locked to, opened with
// THREAD_TERMINATE, the access CancelSynchronousIo needs.
type osThread struct{ h windows.Handle }

// lockThread locks the calling goroutine to its OS thread and opens the
// thread for cancelling its I/O; nil if it cannot be opened (the
// goroutine stays locked: unlockThread undoes it).
func lockThread() *osThread {
	runtime.LockOSThread()
	h, err := windows.OpenThread(windows.THREAD_TERMINATE, false, windows.GetCurrentThreadId())
	if err != nil {
		return nil
	}
	return &osThread{h: h}
}

// unlockThread closes the thread and unlocks the goroutine from it. It
// runs when no listing call runs on it any more.
func unlockThread(t *osThread) {
	if t != nil {
		_ = windows.CloseHandle(t.h)
	}
	runtime.UnlockOSThread()
}

// cancelIO cancels the synchronous I/O the thread is blocked in, if any:
// the call fails with ERROR_OPERATION_ABORTED.
func (t *osThread) cancelIO() {
	_, _, _ = procCancelSynchronousIo.Call(uintptr(t.h))
}
