package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// How long lockSquatted waits for the first instance's window: it creates
// the lock a moment before the window.
const (
	squatWait  = 500 * time.Millisecond
	squatRetry = 25 * time.Millisecond
)

var procFindWindowExW = windows.NewLazySystemDLL("user32.dll").NewProc("FindWindowExW")

// lockSquatted reports whether the single instance lock id is held, but
// not by a DiskVis: Wails' lock is a mutex any program in the session may
// create, and a second instance hands its arguments to the first one's
// window and exits. If the mutex exists but no window of this program
// answers, DiskVis runs without the lock instead of exiting at once.
func lockSquatted(id string) bool {
	prefix := "wails-app-" + id
	name, err := windows.UTF16PtrFromString(prefix + "-sim")
	if err != nil {
		return false
	}
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, name)
	if err != nil {
		// No such mutex (we will be the first), or one we may not open:
		// not Wails' then, which any process of the session may open.
		return !errors.Is(err, windows.ERROR_FILE_NOT_FOUND)
	}
	_ = windows.CloseHandle(h)
	deadline := time.Now().Add(squatWait)
	for {
		if hwnd := findLockWindow(prefix+"-sic", prefix+"-siw"); hwnd != 0 {
			return !ownProgram(hwnd)
		}
		if time.Now().After(deadline) {
			return true
		}
		time.Sleep(squatRetry)
	}
}

// findLockWindow finds the first instance's hidden message window.
func findLockWindow(class, title string) windows.HWND {
	c, err1 := windows.UTF16PtrFromString(class)
	t, err2 := windows.UTF16PtrFromString(title)
	if err1 != nil || err2 != nil {
		return 0
	}
	const hwndMessage = ^uintptr(2) // HWND_MESSAGE (-3): message-only windows
	for _, parent := range []uintptr{hwndMessage, 0} {
		r, _, _ := procFindWindowExW.Call(parent, 0, uintptr(unsafe.Pointer(c)), uintptr(unsafe.Pointer(t)))
		if r != 0 {
			return windows.HWND(r)
		}
	}
	return 0
}

// ownProgram reports whether the window hwnd belongs to a process running
// this executable.
func ownProgram(hwnd windows.HWND) bool {
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err != nil || pid == 0 {
		return false
	}
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		// An elevated or protected owner we may not ask: give it the
		// benefit of the doubt, as before.
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	_ = windows.CloseHandle(p)
	return ownProcess(pid)
}

// ownProcess reports whether the process pid runs this executable; false
// if it cannot be asked.
func ownProcess(pid uint32) bool {
	if pid == 0 {
		return false
	}
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(p) }()
	buf := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(p, 0, &buf[0], &size); err != nil {
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	return sameFile(windows.UTF16ToString(buf[:size]), exe)
}

// sameFile reports whether two paths name the same file.
func sameFile(a, b string) bool {
	if strings.EqualFold(filepath.Clean(a), filepath.Clean(b)) {
		return true
	}
	fa, err1 := os.Stat(a)
	fb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(fa, fb)
}
