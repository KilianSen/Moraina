//go:build unix

package scan

import (
	"errors"
	"syscall"

	"golang.org/x/sys/unix"
)

// refreshVolOf returns volume information for listing folders again.
// There is none on Unix: hard links are told apart by their link count.
func refreshVolOf(v *volInfo, _ *Scan) *volInfo { return v }

// longNames returns dirty: short names are a Windows thing.
func longNames(dirty []Dirty) []Dirty { return dirty }

// longForm returns path: short names are a Windows thing.
func longForm(path string) string { return path }

// isNotDir reports whether err says a path is not a folder.
func isNotDir(err error) bool { return errors.Is(err, syscall.ENOTDIR) }

// linkCount is not needed on Unix, where the listing has link counts.
func linkCount(string) uint32 { return 0 }

// fileNow is what a file says of itself; see the Windows fileNowOf.
type fileNow struct {
	size, alloc, mtime int64
	nlink              uint32
}

// fileNowOf is not needed on Unix, where the listing's sizes and times are
// the files' own.
func fileNowOf(string) (fileNow, bool) { return fileNow{}, false }

// probesLinks: a Unix listing has link counts but no other names, so a
// refresh probes for them (probe.go).
const probesLinks = true

// fileKey returns the hard-link key (device, inode) of the file at path.
func fileKey(path string) (linkKey, bool) {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return linkKey{}, false
	}
	return linkKey{uint64(st.Dev), uint64(st.Ino)}, true
}
