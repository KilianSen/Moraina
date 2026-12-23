package fileops

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func reveal(path string) error {
	winDir, err := windows.GetWindowsDirectory()
	if err != nil {
		return err
	}
	exe := filepath.Join(winDir, "explorer.exe")
	cmd := exec.CommandContext(context.Background(), exe) //nolint:gosec // G204: a fixed system program, the path is passed below
	// explorer parses its command line itself and does not understand Go's
	// argument quoting ("/select,C:\a b" in quotes). Paths cannot contain
	// quotes on Windows, so quoting just the path is safe.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `"` + exe + `" /select,"` + path + `"`}
	if err := cmd.Start(); err != nil {
		return &fs.PathError{Op: "reveal", Path: path, Err: err}
	}
	// explorer's exit code means nothing (it is 1 even on success), so only
	// reap the process.
	go func() { _ = cmd.Wait() }()
	return nil
}

func open(path string) error {
	file, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return withCOM(func() error {
		// A nil verb runs the default action, as a double-click in Explorer does.
		if err := windows.ShellExecute(0, nil, file, nil, nil, windows.SW_SHOWNORMAL); err != nil {
			return &fs.PathError{Op: "open", Path: path, Err: err}
		}
		return nil
	})
}

var procSHFileOperationW = windows.NewLazySystemDLL("shell32.dll").NewProc("SHFileOperationW")

// shFileOpStruct is SHFILEOPSTRUCTW with the natural alignment of 64-bit
// Windows (the 32-bit header packs it to 1 byte, which Wails does not target).
type shFileOpStruct struct {
	hwnd                  uintptr
	wFunc                 uint32
	pFrom                 *uint16
	pTo                   *uint16
	fFlags                uint16
	fAnyOperationsAborted int32
	hNameMappings         uintptr
	lpszProgressTitle     *uint16
}

const (
	foDelete           = 0x0003
	fofSilent          = 0x0004 // no progress dialog
	fofNoConfirmation  = 0x0010 // the app asked already
	fofAllowUndo       = 0x0040 // recycle instead of delete
	fofNoErrorUI       = 0x0400 // errors are returned, not shown
	fofWantNukeWarning = 0x4000 // but do ask before deleting permanently
)

// trash uses SHFileOperationW, which recycles the way Explorer does.
// FOF_NOCONFIRMATION alone would make it delete permanently, without asking,
// whatever cannot be recycled (a network share, a drive without a Recycle
// Bin, a file too large for it); FOF_WANTNUKEWARNING makes Windows ask the
// user first in that case, and "No" is reported as cancelled.
func trash(path string) error {
	from, err := windows.UTF16FromString(path)
	if err != nil {
		return err
	}
	from = append(from, 0) // pFrom is a list ended by an empty string
	op := shFileOpStruct{
		wFunc:  foDelete,
		pFrom:  &from[0],
		fFlags: fofAllowUndo | fofNoConfirmation | fofSilent | fofNoErrorUI | fofWantNukeWarning,
	}
	err = withCOM(func() error {
		r, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(&op)))
		runtime.KeepAlive(from)
		if r != 0 {
			return shellError(uint32(r))
		}
		if op.fAnyOperationsAborted != 0 {
			return windows.ERROR_CANCELLED
		}
		return nil
	})
	if err == nil {
		if _, serr := os.Lstat(path); serr == nil {
			err = errors.New("it is still there after moving it to the Recycle Bin")
		}
	}
	if err != nil {
		return &fs.PathError{Op: "move to Recycle Bin", Path: path, Err: err}
	}
	return nil
}

// shellError maps a result of SHFileOperation to an error. Besides Win32
// error codes it returns its own DE_* codes from before Win32 (0x71-0xB7).
func shellError(code uint32) error {
	switch code {
	case 0x75: // DE_OPCANCELLED
		return windows.ERROR_CANCELLED
	case 0x78: // DE_ACCESSDENIEDSRC
		return windows.ERROR_ACCESS_DENIED
	case 0x79, 0x81: // DE_PATHTOODEEP, DE_FILENAMETOOLONG
		return windows.ERROR_FILENAME_EXCED_RANGE
	case 0x7C: // DE_INVALIDFILES
		return windows.ERROR_FILE_NOT_FOUND
	case 0x402: // an unknown error, usually a path longer than MAX_PATH
		return fmt.Errorf("the shell failed (error 0x%X); the path may be too long", code)
	}
	if code >= 0x71 && code <= 0xB7 {
		return fmt.Errorf("the shell failed (error 0x%X)", code)
	}
	return syscall.Errno(code)
}

// withCOM runs fn on a thread with COM initialized for a single-threaded
// apartment, which the shell functions require.
func withCOM(fn func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE)
	// S_FALSE: already initialized on this thread, which still needs a
	// matching uninitialize. Any other failure (a thread in another
	// apartment) leaves COM usable, so go ahead without it.
	if err == nil || errors.Is(err, syscall.Errno(windows.S_FALSE)) {
		defer windows.CoUninitialize()
	}
	return fn()
}
