package elevate

import (
	"context"
	"os"
	"os/exec"
)

// Offered returns what this platform offers.
func Offered() Kind { return KindFullDiskAccess }

// IsElevated reports whether the process runs as root.
func IsElevated() bool { return os.Geteuid() == 0 }

// AdminUser is only meaningful on Windows.
func AdminUser() bool { return false }

// Relaunch is only offered on Windows.
func Relaunch([]string, uintptr) error { return ErrUnsupported }

// WebviewDataPath is only needed on Windows.
func WebviewDataPath() string { return "" }

// fullDiskAccessURL opens Privacy & Security > Full Disk Access.
const fullDiskAccessURL = "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles"

// OpenFullDiskAccess opens the Full Disk Access list in System Settings.
func OpenFullDiskAccess() error {
	return exec.CommandContext(context.Background(), "/usr/bin/open", fullDiskAccessURL).Run()
}

// Protected reports whether path lies in a folder macOS privacy protection
// guards, which only Full Disk Access opens.
func Protected(path string) bool {
	home, _ := os.UserHomeDir()
	return isProtected(path, home)
}

// Command is only offered on Linux and other Unix systems.
func Command(string) string { return "" }
