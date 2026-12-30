package update

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"moraina/internal/elevate"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// uninstallKey is where the NSIS installer registers Moraina
// (build/windows/nsis: "Uninstall\${INFO_COMPANYNAME}${INFO_PRODUCTNAME}").
const uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\KilianSenMoraina`

// DetectInstall finds out how this copy of Moraina was installed: by the
// installer if its uninstall entry (read only) points at this exe's
// folder, else it is the portable exe.
func DetectInstall() Install {
	exe, err := os.Executable()
	if err != nil {
		return Install{Kind: KindPackage, Unwritable: err}
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	dir := filepath.Dir(exe)
	if installedBy(dir, registeredDirs()) {
		// The installer asks for administrator rights (UAC) itself when
		// it installs for all users.
		return Install{Kind: KindInstaller, Path: dir, Exe: exe}
	}
	return Install{Kind: KindPortable, Path: exe, Exe: exe, Unwritable: writable(dir)}
}

// installedBy reports whether dir is an installer's install folder: one
// of the folders Moraina's uninstall entries name. An uninstall.exe in the
// folder is not enough: a portable Moraina may sit beside another
// program's, and updating it would run the installer into that program's
// folder.
func installedBy(dir string, registered []string) bool {
	for _, r := range registered {
		if strings.EqualFold(filepath.Clean(r), filepath.Clean(dir)) {
			return true
		}
	}
	return false
}

// installDirOK reports whether the installer helper may install into
// dir: the folder DetectInstall would take for an installer's.
func installDirOK(dir string) bool {
	return installedBy(dir, registeredDirs())
}

// registeredDirs returns the install folders of the installer's uninstall
// entries, per machine and per user.
func registeredDirs() []string {
	var dirs []string
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		k, err := registry.OpenKey(root, uninstallKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
		if err != nil {
			continue
		}
		loc, _, _ := k.GetStringValue("InstallLocation")
		uninst, _, _ := k.GetStringValue("UninstallString")
		_ = k.Close()
		if d := entryDir(loc, uninst); d != "" {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

// entryDir returns the install folder an uninstall entry names: its
// InstallLocation, or the folder of its UninstallString (installers before
// InstallLocation wrote only that); "" if neither is an absolute path.
func entryDir(installLocation, uninstallString string) string {
	if d := strings.TrimSpace(installLocation); filepath.IsAbs(d) {
		return filepath.Clean(d)
	}
	if p := strings.Trim(strings.TrimSpace(uninstallString), `"`); filepath.IsAbs(p) {
		return filepath.Dir(p)
	}
	return ""
}

// WaitForExit waits up to timeout for the process pid to exit.
func WaitForExit(pid int, timeout time.Duration) {
	if pid <= 0 || pid > 1<<31-1 {
		return
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return // gone already, or not ours to wait for
	}
	defer func() { _ = windows.CloseHandle(h) }()
	_, _ = windows.WaitForSingleObject(h, uint32(timeout.Milliseconds()))
}

// detach starts the process in a process group of its own.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
}

// runInstaller runs the NSIS installer silently into dir and waits for it.
// Installing for all users makes Windows ask for administrator rights
// (UAC); the user started the update.
func runInstaller(installer, dir string) error {
	// /D= must come last and is not quoted, even with spaces.
	code, err := elevate.RunAndWait(installer, "/S /D="+dir, 0)
	if err != nil {
		return err
	}
	if code != 0 {
		return errors.New("the installer failed")
	}
	return nil
}

// errSwapUnsupported: app bundles are only replaced on macOS.
var errSwapUnsupported = errors.New("exchanging folders is not supported here")

// swapDirs: app bundles are only replaced on macOS.
func swapDirs(string, string) error { return errSwapUnsupported }
