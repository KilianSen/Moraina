//go:build linux || darwin

package volumes

import (
	"path/filepath"
	"syscall"
)

func statVolume(path, fsType string) Volume {
	v := Volume{Path: path, Label: filepath.Base(path), FS: fsType}
	if path == "/" {
		v.Label = "/"
	}
	var st syscall.Statfs_t
	if syscall.Statfs(path, &st) == nil {
		bs := uint64(st.Bsize)
		v.Total = int64(uint64(st.Blocks) * bs)
		v.Free = int64(uint64(st.Bavail) * bs)
	}
	return v
}
