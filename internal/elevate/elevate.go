// Package elevate helps read folders a scan was denied: on Windows by
// relaunching Moraina as administrator, on macOS by pointing at the Full
// Disk Access setting, on Linux with a command to run as root.
//
// Nothing here elevates on its own: every function acts only when the user
// asked for it.
package elevate

import (
	"errors"
	"path/filepath"
	"strings"
)

// Kind is the kind of help a platform offers for denied folders.
type Kind string

const (
	// KindNone offers nothing.
	KindNone Kind = ""
	// KindAdmin relaunches the app as administrator (Windows, UAC).
	KindAdmin Kind = "admin"
	// KindFullDiskAccess opens the Full Disk Access setting (macOS):
	// there privacy protection (TCC), not ownership, denies most reads.
	KindFullDiskAccess Kind = "fullDiskAccess"
	// KindSudo suggests a command to run as root (Linux and other Unix):
	// relaunching a GTK/WebKit GUI as root is unreliable and unsafe.
	KindSudo Kind = "sudo"
)

// ErrCancelled is returned by Relaunch when the user declined the prompt.
var ErrCancelled = errors.New("elevation was cancelled")

// ErrUnsupported is returned by actions the platform does not offer.
var ErrUnsupported = errors.ErrUnsupported

// shellQuote quotes s for a POSIX shell.
func shellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/._-+=:,@") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// sudoCommand returns a command that scans path as root: with moraina-cli
// if cli is its path ("" if it is not installed), else with du.
func sudoCommand(path, cli string) string {
	if cli != "" {
		return "sudo " + shellQuote(cli) + " scan --depth 2 " + shellQuote(path)
	}
	// -d is the depth option of both GNU and BSD du (--max-depth is GNU only).
	return "sudo du -x -h -d 2 -- " + shellQuote(path) + " | sort -h | tail -n 40"
}

// protectedDirs are the folders, relative to the home folder or (with a
// leading /) absolute, that macOS privacy protection (TCC) guards: an app
// without Full Disk Access gets EPERM there even as their owner. A
// trailing * matches any name starting with what precedes it.
var protectedDirs = []string{
	"Library/Mail",
	"Library/Messages",
	"Library/Safari",
	"Library/Cookies",
	"Library/HomeKit",
	"Library/IdentityServices",
	"Library/Calendars",
	"Library/Reminders",
	"Library/Suggestions",
	"Library/PersonalizationPortrait",
	"Library/Metadata/CoreSpotlight",
	"Library/Biome",
	"Library/Accounts",
	"Library/Application Support/AddressBook",
	"Library/Application Support/CallHistoryDB",
	"Library/Application Support/CallHistoryTransactions",
	"Library/Application Support/com.apple.TCC",
	"Library/Application Support/FaceTime",
	"Library/Application Support/Knowledge",
	"Library/Containers/com.apple.*",
	"Library/Group Containers/group.com.apple.*",
	"Library/Daemon Containers",
	"Desktop",
	"Documents",
	"Downloads",
	"Pictures/Photos Library.photoslibrary",
	"/Library/Application Support/com.apple.TCC",
	"/private/var/db/dslocal",
	"/Volumes",
}

// isProtected reports whether path lies in one of protectedDirs, with home
// as the home folder. Paths use forward slashes (it is for macOS).
func isProtected(path, home string) bool {
	path = filepath.ToSlash(filepath.Clean(path))
	home = strings.TrimSuffix(filepath.ToSlash(home), "/")
	for _, d := range protectedDirs {
		full := d
		if !strings.HasPrefix(d, "/") {
			if home == "" {
				continue
			}
			full = home + "/" + d
		}
		if prefix, ok := strings.CutSuffix(full, "*"); ok {
			if strings.HasPrefix(path, prefix) {
				return true
			}
			continue
		}
		if path == full || strings.HasPrefix(path, full+"/") {
			return true
		}
	}
	return false
}

// reachesProtected reports whether a scan of root reads folders privacy
// protection guards: root lies in one of protectedDirs or holds one.
func reachesProtected(root, home string) bool {
	if isProtected(root, home) {
		return true
	}
	root = strings.TrimSuffix(filepath.ToSlash(filepath.Clean(root)), "/") + "/"
	home = strings.TrimSuffix(filepath.ToSlash(home), "/")
	for _, d := range protectedDirs {
		if !strings.HasPrefix(d, "/") {
			if home == "" {
				continue
			}
			d = home + "/" + d
		}
		if strings.HasPrefix(d, root) {
			return true
		}
	}
	return false
}
