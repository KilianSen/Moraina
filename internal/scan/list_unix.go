//go:build !windows

package scan

import (
	"io/fs"
	"os"
	"syscall"
)

type volInfo struct{}

func newVolInfo(string) *volInfo { return &volInfo{} }

// devOf returns the device a file lives on, to detect mount points.
func devOf(fi fs.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev)
	}
	return 0
}

// listDir reads a directory and lstats every entry.
// TODO: getattrlistbulk on macOS returns attributes with the listing.
func listDir(path string, _ *volInfo) ([]entry, error) {
	f, err := os.Open(path) //nolint:gosec // G304: reading arbitrary directories is the point of a disk scanner
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	des, err := f.ReadDir(-1) // unlike os.ReadDir, does not sort
	out := make([]entry, 0, len(des))
	for _, d := range des {
		fi, ierr := d.Info()
		if ierr != nil {
			continue // vanished between listing and stat
		}
		e := entry{name: d.Name(), mtime: fi.ModTime().Unix()}
		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			e.link = true
		case fi.IsDir():
			e.dir = true
		default:
			e.size = fi.Size()
			e.alloc = fi.Size()
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			e.dev = uint64(st.Dev)
			e.ino = uint64(st.Ino)
			e.nlink = uint64(st.Nlink)
			if !e.dir && !e.link {
				e.alloc = int64(st.Blocks) * 512
			}
		}
		out = append(out, e)
	}
	return out, err
}
