package scan

import "golang.org/x/sys/unix"

// isMountPoint reports whether a volume is mounted at path: statfs names
// the mount point of the volume a path is on.
func isMountPoint(path string) bool {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return false
	}
	return unix.ByteSliceToString(st.Mntonname[:]) == path
}
