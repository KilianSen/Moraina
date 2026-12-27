// Command moraina-launcher is moraina.exe in the bin folder of a Moraina
// installed by the Windows installer (build/windows/nsis), the folder the
// installer can put on the PATH: "moraina <folder>" in any terminal (cmd,
// PowerShell, Git Bash, which does not find a .cmd without its extension)
// starts the Moraina beside bin with the same arguments and working
// folder, and returns at once. A running Moraina takes the folder over
// (the single instance hand-over).
//
// It is a GUI-subsystem program (-H windowsgui): started from Explorer,
// the Run box or the installer it opens no console window, and as it only
// starts Moraina and exits, a terminal waiting for it or not makes no
// difference. Its one error, Moraina missing, goes to the terminal it was
// started from (stderr if it has one, else the parent's console), or to a
// message box when there is none.
//
// It is not Moraina: it imports nothing of it, registers nothing, and the
// updater, the integration entries and the uninstaller all name
// <install folder>\moraina.exe (os.Executable of the real app).
//
// The installer also uses it to edit the PATH (a hidden mode, so that no
// PowerShell script is needed, which Group Policy or Constrained Language
// Mode can block):
//
//	moraina.exe --moraina-path add|remove --scope user|machine --dir <folder>
//
// It adds the folder to, or removes it from, the user's or the system's
// Path in the registry and exits 0 if it changed it, 2 if there was
// nothing to do, 1 on errors.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// appName is Moraina's executable, in the folder above bin.
const appName = "moraina.exe"

// pathFlag selects the PATH mode; Moraina has no such flag.
const pathFlag = "--moraina-path"

// Exit codes of the PATH mode.
const (
	exitChanged = 0
	exitFailed  = 1
	exitNothing = 2
)

var (
	procAttachConsole       = windows.NewLazySystemDLL("kernel32.dll").NewProc("AttachConsole")
	user32                  = windows.NewLazySystemDLL("user32.dll")
	procSendMessageTimeoutW = user32.NewProc("SendMessageTimeoutW")
	procMessageBoxW         = user32.NewProc("MessageBoxW")
	procAllowSetForeground  = user32.NewProc("AllowSetForegroundWindow")
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == pathFlag {
		os.Exit(runPath(os.Args[2:]))
	}
	if err := launch(os.Args[1:]); err != nil {
		report(err.Error())
		os.Exit(1)
	}
}

// launch starts Moraina in the folder above this executable's with args,
// in this process's working folder, and does not wait for it.
func launch(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("moraina: cannot find Moraina: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	app := filepath.Join(filepath.Dir(filepath.Dir(exe)), appName)
	if st, err := os.Stat(app); err != nil || !st.Mode().IsRegular() {
		return fmt.Errorf("moraina: Moraina is not installed at %s; reinstall it", app)
	}
	// Not waited for: a context that is never cancelled.
	cmd := exec.CommandContext(context.Background(), app, args...) //nolint:gosec // G204: Moraina beside bin, with the user's own arguments
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS,
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("moraina: starting %s: %w", app, err)
	}
	// Let Moraina (or the running one it hands the folder to) come to the
	// front, as a program started from the terminal directly may.
	_, _, _ = procAllowSetForeground.Call(uintptr(cmd.Process.Pid))
	return cmd.Process.Release()
}

// report shows msg where the user started this from: stderr if it has one
// (Git Bash, a redirect), else the console of the parent (cmd,
// PowerShell), else a message box (Explorer, the Run box).
func report(msg string) {
	if h, err := windows.GetStdHandle(windows.STD_ERROR_HANDLE); err == nil && h != 0 && h != windows.InvalidHandle {
		if t, _ := windows.GetFileType(h); t != windows.FILE_TYPE_UNKNOWN {
			if _, err := os.NewFile(uintptr(h), "stderr").WriteString(msg + "\n"); err == nil {
				return
			}
		}
	}
	const attachParentProcess = 0xFFFFFFFF // ATTACH_PARENT_PROCESS, (DWORD)-1
	if ok, _, _ := procAttachConsole.Call(attachParentProcess); ok != 0 {
		if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
			// The shell has printed its prompt already: start on a new line.
			_, err = f.WriteString("\r\n" + msg + "\r\n")
			_ = f.Close()
			if err == nil {
				return
			}
		}
	}
	text, _ := windows.UTF16PtrFromString(msg)
	title, _ := windows.UTF16PtrFromString("Moraina")
	const mbIconError = 0x10
	_, _, _ = procMessageBoxW.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), mbIconError)
}

// runPath is the PATH mode: args are add|remove, --scope and --dir. The
// installer puts --dir last, so that a folder ending in a backslash,
// which turns its closing quote into a literal one, still works
// (cleanEntry drops the quote).
func runPath(args []string) int {
	if len(args) < 1 {
		return exitFailed
	}
	action := args[0]
	fs := flag.NewFlagSet(pathFlag, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	scope := fs.String("scope", "", "")
	dir := fs.String("dir", "", "")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return exitFailed
	}
	folder := cleanEntry(*dir)
	if (action != "add" && action != "remove") || !filepath.IsAbs(folder) {
		return exitFailed
	}
	var root registry.Key
	var keyPath string
	switch *scope {
	case "user":
		root, keyPath = registry.CURRENT_USER, `Environment`
	case "machine":
		root, keyPath = registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`
	default:
		return exitFailed
	}
	changed, err := editPath(root, keyPath, action == "add", folder)
	switch {
	case err != nil:
		fmt.Fprintln(os.Stderr, err)
		return exitFailed
	case !changed:
		return exitNothing
	}
	broadcastEnvironment()
	return exitChanged
}

// editPath adds folder to, or removes it from, the Path value of the key
// root\keyPath. The value is read without expanding its %VARIABLES% and
// written back with its kind (REG_EXPAND_SZ stays REG_EXPAND_SZ; a new
// one is REG_EXPAND_SZ); a missing value is an empty list.
func editPath(root registry.Key, keyPath string, add bool, folder string) (bool, error) {
	k, err := registry.OpenKey(root, keyPath, registry.QUERY_VALUE|registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) && add {
		k, _, err = registry.CreateKey(root, keyPath, registry.QUERY_VALUE|registry.SET_VALUE)
	}
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	defer func() { _ = k.Close() }()
	old, kind, err := k.GetStringValue("Path")
	if errors.Is(err, registry.ErrNotExist) {
		old, kind, err = "", registry.EXPAND_SZ, nil
	}
	if err != nil {
		return false, err
	}
	expand := func(s string) string {
		if x, err := registry.ExpandString(s); err == nil {
			return x
		}
		return s
	}
	var updated string
	var changed bool
	if add {
		updated, changed = addDir(old, folder, expand)
	} else {
		updated, changed = removeDir(old, folder, expand)
	}
	if !changed {
		return false, nil
	}
	if kind == registry.SZ {
		return true, k.SetStringValue("Path", updated)
	}
	return true, k.SetExpandStringValue("Path", updated)
}

// broadcastEnvironment tells the running programs, Explorer above all
// (and so the programs it starts), that the environment changed.
func broadcastEnvironment() {
	const (
		hwndBroadcast   = 0xffff
		wmSettingChange = 0x001A
		smtoAbortIfHung = 0x0002
	)
	env, _ := windows.UTF16PtrFromString("Environment")
	var result uintptr
	_, _, _ = procSendMessageTimeoutW.Call(hwndBroadcast, wmSettingChange, 0,
		uintptr(unsafe.Pointer(env)), smtoAbortIfHung, 5000, uintptr(unsafe.Pointer(&result)))
}
