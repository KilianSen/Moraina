//go:build !windows

package dupes

import (
	"os"
	"syscall"
)

func openFile(path string) (*os.File, error) {
	return os.Open(path) //nolint:gosec // reading the files of the user's own scan is the point
}

type fileInfo struct {
	id      identity
	size    int64
	mtimeNs int64
	offline bool
}

func statFile(f *os.File) (fileInfo, error) {
	fi, err := f.Stat()
	if err != nil {
		return fileInfo{}, err
	}
	out := fileInfo{size: fi.Size(), mtimeNs: fi.ModTime().UnixNano()}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		out.id = identity{vol: devOf(st), ino: st.Ino, ok: true}
		out.offline = dataless(st)
	}
	return out, nil
}

// volumeOf: one queue for all files; the scan rarely spans file systems.
func volumeOf(string) string { return "" }

func isNetwork(string) bool { return false }
