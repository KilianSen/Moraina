package volumes

import (
	"os"
	"syscall"
)

// candidates returns the mounted real filesystems from
// /proc/self/mountinfo. Reading it never touches the filesystems
// themselves, so it cannot hang; see selectMounts for what is listed.
func candidates() []Volume {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return []Volume{mountVolume("/", "", false)}
	}
	defer func() { _ = f.Close() }()
	isDir := func(path string) bool {
		fi, err := os.Lstat(path)
		return err == nil && fi.IsDir()
	}
	mounts := selectMounts(ParseMountInfo(f), isDir)
	out := make([]Volume, 0, len(mounts))
	for _, m := range mounts {
		out = append(out, mountVolume(m.Point, m.FSType, linuxNetworkFS[m.FSType]))
	}
	return out
}

// blockSize returns the unit of the block counts: the fragment size, which
// is what f_blocks counts in; f_bsize is only the preferred I/O size, and
// differs from it on some filesystems.
func blockSize(st *syscall.Statfs_t) uint64 {
	if st.Frsize > 0 {
		return uint64(st.Frsize)
	}
	return uint64(st.Bsize)
}
