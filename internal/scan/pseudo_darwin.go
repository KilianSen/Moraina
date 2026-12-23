package scan

import (
	"diskvis/internal/volumes"

	"golang.org/x/sys/unix"
)

// pseudoMounts returns the mount points of devfs and autofs, from the
// kernel's cached mount table (MNT_NOWAIT never asks the filesystems).
func pseudoMounts() map[string]bool {
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil || n == 0 {
		return nil
	}
	buf := make([]unix.Statfs_t, n)
	n, err = unix.Getfsstat(buf, unix.MNT_NOWAIT)
	if err != nil {
		return nil
	}
	out := map[string]bool{}
	for i := range buf[:n] {
		dir := unix.ByteSliceToString(buf[i].Mntonname[:])
		out[dir] = volumes.PseudoFS[unix.ByteSliceToString(buf[i].Fstypename[:])]
	}
	return out
}

// bindMounts returns nil: macOS has no bind mounts.
func bindMounts() map[string]bool { return nil }
