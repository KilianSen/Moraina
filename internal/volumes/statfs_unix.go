//go:build linux || darwin

package volumes

import (
	"path/filepath"
	"syscall"
)

// mountVolume describes a mount point before its size is known.
func mountVolume(path, fsType string, network bool) Volume {
	v := Volume{Path: path, Label: filepath.Base(path), FS: fsType, Network: network}
	if path == "/" {
		v.Label = "/"
	}
	return v
}

// statVolume asks for the size of a mount. On a hard NFS mount whose server
// is gone this may never return; the caller times it out.
//
// Free is what an unprivileged user can still write (f_bavail), as df's
// "Avail" and as on Windows; the blocks reserved for root count as used.
func statVolume(v Volume) (Volume, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(v.Path, &st); err != nil {
		return v, err
	}
	bs := blockSize(&st)
	v.Total = int64(uint64(st.Blocks) * bs)
	v.Free = int64(uint64(st.Bavail) * bs)
	return v, nil
}
