//go:build !windows

package dupes

import (
	"errors"
	"os"
	"syscall"
)

// openFile opens the regular file path for reading. A link is not
// followed (it would lead elsewhere) and a FIFO or device is not read (a
// FIFO would block a worker for good): the scan saw a regular file, so
// either one means the file changed since. O_NONBLOCK makes opening a
// FIFO return at once; on a regular file it does nothing.
func openFile(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // reading the files of the user's own scan is the point
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, errChanged // a symlink now
		}
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, errChanged
	}
	return f, nil
}

type fileInfo struct {
	id      identity
	size    int64
	mtimeNs int64
	// ctimeNs is the inode's change time, which no program can set: a
	// file whose contents were rewritten and its mtime put back still has
	// a new one.
	ctimeNs int64
	offline bool
}

func statFile(f *os.File) (fileInfo, error) {
	fi, err := f.Stat()
	if err != nil {
		return fileInfo{}, err
	}
	out := fileInfo{size: fi.Size(), mtimeNs: fi.ModTime().UnixNano()}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		out.id = identity{vol: devOf(st), ino: [2]uint64{st.Ino}, ok: true}
		out.offline = dataless(st)
		out.ctimeNs = ctimeOf(st)
	}
	return out, nil
}

// volumeOf: one queue for all files; the scan rarely spans file systems.
func volumeOf(string) string { return "" }

func isNetwork(string) bool { return false }
