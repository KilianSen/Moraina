//go:build unix && !darwin

package elevate

import (
	"os"
	"os/exec"
	"path/filepath"
)

// Offered returns what this platform offers.
func Offered() Kind { return KindSudo }

// IsElevated reports whether the process runs as root.
func IsElevated() bool { return os.Geteuid() == 0 }

// AdminUser is only meaningful on Windows.
func AdminUser() bool { return false }

// Relaunch is only offered on Windows: a GTK/WebKit GUI started as root
// through pkexec or sudo has no access to the user's Wayland or X session
// (no WAYLAND_DISPLAY, DISPLAY or XAUTHORITY), and running a web view as
// root is a needless risk. Command suggests a scan in a terminal instead.
func Relaunch([]string, uintptr) error { return ErrUnsupported }

// WebviewDataPath is only needed on Windows.
func WebviewDataPath() string { return "" }

// OpenFullDiskAccess is only offered on macOS.
func OpenFullDiskAccess() error { return ErrUnsupported }

// Protected is only meaningful on macOS.
func Protected(string) bool { return false }

// NeedsFullDiskAccess is only meaningful on macOS.
func NeedsFullDiskAccess(string) bool { return false }

// Command returns a shell command that scans path as root and prints
// where the space went: with moraina-cli when it is installed next to
// Moraina or on PATH, else with du.
func Command(path string) string {
	return sudoCommand(path, findCLI())
}

func findCLI() string {
	if exe, err := os.Executable(); err == nil {
		p := filepath.Join(filepath.Dir(exe), "moraina-cli")
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return p
		}
	}
	if p, err := exec.LookPath("moraina-cli"); err == nil {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
	}
	return ""
}
