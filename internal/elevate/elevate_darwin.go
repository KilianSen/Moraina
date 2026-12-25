package elevate

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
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

// NeedsFullDiskAccess reports whether Full Disk Access would let a scan of
// root read more: Moraina does not have it, and root holds folders privacy
// protection guards (as a scan of "/" or of the home folder does). The
// folders a scan lists as denied may not show it: it keeps only the first
// few, and a scan of "/" meets folders only root may read first.
func NeedsFullDiskAccess(root string) bool {
	home, _ := os.UserHomeDir()
	return reachesProtected(root, home) && !hasFullDiskAccess(home)
}

// hasFullDiskAccess tries files only Full Disk Access opens. Without it
// they fail with EPERM; a probe that is missing or fails otherwise says
// nothing, and with no answer Moraina is taken to have access.
func hasFullDiskAccess(home string) bool {
	probes := []string{"/Library/Application Support/com.apple.TCC/TCC.db"}
	if home != "" {
		probes = append(probes, filepath.Join(home, "Library", "Safari"))
	}
	for _, p := range probes {
		f, err := os.Open(p) //nolint:gosec // G304: fixed paths
		if err == nil {
			_ = f.Close()
			return true
		}
		if errors.Is(err, fs.ErrPermission) {
			return false
		}
	}
	return true
}
