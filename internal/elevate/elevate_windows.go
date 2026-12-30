package elevate

import (
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Offered returns what this platform offers.
func Offered() Kind { return KindAdmin }

// IsElevated reports whether the process runs with an elevated token
// (as administrator, past UAC).
func IsElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// TOKEN_ELEVATION_TYPE values.
const (
	// 1, TokenElevationTypeDefault: no split token, a standard user or UAC off.
	tokenElevationTypeFull    = 2 // elevated
	tokenElevationTypeLimited = 3 // an administrator's filtered token
)

// AdminUser reports whether the user is an administrator, so that UAC
// only asks for consent; otherwise it asks for an administrator's
// credentials.
func AdminUser() bool {
	var t, n uint32
	err := windows.GetTokenInformation(windows.GetCurrentProcessToken(), windows.TokenElevationType,
		(*byte)(unsafe.Pointer(&t)), uint32(unsafe.Sizeof(t)), &n)
	if err != nil {
		return false
	}
	return t == tokenElevationTypeLimited || t == tokenElevationTypeFull
}

// shellExecuteInfo is SHELLEXECUTEINFOW.
type shellExecuteInfo struct {
	cbSize      uint32
	fMask       uint32
	hwnd        uintptr
	verb        *uint16
	file        *uint16
	parameters  *uint16
	directory   *uint16
	show        int32
	instApp     uintptr
	idList      uintptr
	class       *uint16
	keyClass    uintptr
	hotKey      uint32
	iconMonitor uintptr
	process     windows.Handle
}

const seeMaskNoAsync = 0x100 // SEE_MASK_NOASYNC: return once the process is started

var procShellExecuteEx = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

// shellExecute calls ShellExecuteExW; tests replace it so as not to prompt.
var shellExecute = func(info *shellExecuteInfo) error {
	ok, _, err := procShellExecuteEx.Call(uintptr(unsafe.Pointer(info)))
	if ok == 0 {
		return err
	}
	return nil
}

// Relaunch starts this executable again as administrator with args,
// which shows the UAC prompt, owned by the window owner (0 for none). It
// returns once the new process has started, or ErrCancelled if the user
// declined. The caller then quits.
func Relaunch(args []string, owner uintptr) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = syscall.EscapeArg(a)
	}
	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	params, err := windows.UTF16PtrFromString(strings.Join(quoted, " "))
	if err != nil {
		return err
	}
	dir, err := windows.UTF16PtrFromString(filepath.Dir(exe))
	if err != nil {
		return err
	}
	info := shellExecuteInfo{
		fMask:      seeMaskNoAsync,
		hwnd:       owner,
		verb:       verb,
		file:       file,
		parameters: params,
		directory:  dir,
		show:       windows.SW_SHOWNORMAL,
	}
	info.cbSize = uint32(unsafe.Sizeof(info))

	// ShellExecuteEx may use COM; run it on a locked, initialized thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cerr := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE)
	if cerr == nil || errors.Is(cerr, syscall.Errno(windows.S_FALSE)) {
		defer windows.CoUninitialize()
	}
	err = shellExecute(&info)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, windows.ERROR_CANCELLED):
		return ErrCancelled
	}
	return err
}

// WebviewDataPath returns the folder the WebView2 of an elevated instance
// keeps its data in, or "" to use the default. An elevated and a normal
// instance cannot share one WebView2 user data folder while both run (the
// browser processes run at different integrity levels), and files the
// elevated one created there would belong to the administrators. The
// folder is in the user's profile, where any program the user runs could
// create it first: %LOCALAPPDATA%\Moraina must be a real folder (no link)
// and is held open, and the data folder in it must be a real folder with
// no other accounts than SYSTEM, the Administrators and the user, else it
// is moved aside (see secureDir and dataDirSDDL).
//
// If that fails, it returns "" and WebView2 uses its default folder
// (%APPDATA%\moraina.exe, the normal instance's), rather than refusing
// to start: Wails cannot show the window without a data folder, and the
// default folder is no more open to the user's programs than the
// elevated one, which WebView2 needs the user's account to have full
// control of anyway. It only means the elevated window may fail to open
// while a normal instance runs. Nothing is created or removed through a
// link meanwhile.
func WebviewDataPath() string {
	if !IsElevated() {
		return ""
	}
	base, err := os.UserCacheDir() // %LOCALAPPDATA%
	if err != nil {
		return ""
	}
	parent := filepath.Join(base, "Moraina")
	if err := realDir(parent); err != nil {
		log.Printf("WebView2 data folder: %v", err)
		return ""
	}
	trusted, user, err := dataDirSIDs()
	if err != nil {
		log.Printf("WebView2 data folder: %v", err)
		return ""
	}
	// Version 2026.12.0 made "WebView2-Administrator" for the
	// Administrators only, which WebView2 cannot use; only an elevated
	// process can remove it. Only that folder is removed: not a link, not
	// a folder the user's programs could have put links into.
	if admins, err := adminSIDs(); err == nil {
		_ = removeTrustedDir(filepath.Join(parent, "WebView2-Administrator"), admins)
	}
	dir := filepath.Join(parent, "WebView2-Elevated")
	if err := secureDir(dir, dataDirSDDL(user), trusted); err != nil {
		log.Printf("WebView2 data folder: %v", err)
		return ""
	}
	return dir
}

// OpenFullDiskAccess is only offered on macOS.
func OpenFullDiskAccess() error { return ErrUnsupported }

// Protected is only meaningful on macOS.
func Protected(string) bool { return false }

// NeedsFullDiskAccess is only meaningful on macOS.
func NeedsFullDiskAccess(string) bool { return false }

// Command is only offered on Linux and other Unix systems.
func Command(string) string { return "" }

const seeMaskNoCloseProcess = 0x40 // SEE_MASK_NOCLOSEPROCESS: return the process handle

// RunAndWait starts the program file with params through the shell, so
// that Windows asks for administrator rights (UAC) if its manifest
// requires them, waits for it to exit and returns its exit code. The
// prompt is owned by the window owner (0 for none). It returns
// ErrCancelled if the user declined. The updater runs the installer with
// it, after the user chose to update.
func RunAndWait(file, params string, owner uintptr) (uint32, error) {
	f, err := windows.UTF16PtrFromString(file)
	if err != nil {
		return 0, err
	}
	p, err := windows.UTF16PtrFromString(params)
	if err != nil {
		return 0, err
	}
	// The elevated program starts in the system folder, not next to the
	// file: that folder (the update cache) is writable by the user, and a
	// DLL planted in the working folder must not load as administrator.
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return 0, err
	}
	dir, err := windows.UTF16PtrFromString(sys)
	if err != nil {
		return 0, err
	}
	info := shellExecuteInfo{
		fMask:      seeMaskNoAsync | seeMaskNoCloseProcess,
		hwnd:       owner,
		file:       f,
		parameters: p,
		directory:  dir,
		show:       windows.SW_SHOWNORMAL,
	}
	info.cbSize = uint32(unsafe.Sizeof(info))

	runtime.LockOSThread()
	cerr := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE)
	err = shellExecute(&info)
	if cerr == nil || errors.Is(cerr, syscall.Errno(windows.S_FALSE)) {
		windows.CoUninitialize()
	}
	runtime.UnlockOSThread()
	switch {
	case errors.Is(err, windows.ERROR_CANCELLED):
		return 0, ErrCancelled
	case err != nil:
		return 0, err
	case info.process == 0:
		return 0, errors.New("the program was not started")
	}
	defer func() { _ = windows.CloseHandle(info.process) }()
	if _, err := windows.WaitForSingleObject(info.process, windows.INFINITE); err != nil {
		return 0, err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(info.process, &code); err != nil {
		return 0, err
	}
	return code, nil
}
