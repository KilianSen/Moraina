//go:build unix

package scan

import (
	"os"
	"path/filepath"
	"syscall"
)

// resolveDir returns the path of the directory at path with every
// symbolic link resolved, and its device and inode.
func resolveDir(path string) (string, fileID, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fileID{}, err
	}
	fi, err := os.Stat(resolved)
	if err != nil {
		return "", fileID{}, err
	}
	if !fi.IsDir() {
		return "", fileID{}, errNotDir
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return "", fileID{}, os.ErrInvalid
	}
	return resolved, fileID{uint64(st.Dev), uint64(st.Ino)}, nil
}

// cloudDir is false: listDir reports no folder whose listing is elsewhere.
func cloudDir(string) bool { return false }

// stdHidden reports whether a directory entry is hidden: a dot name.
func stdHidden(name string, _ os.FileInfo) bool { return isDotHidden(name) }

// isDotHidden reports whether name is hidden by the Unix convention.
func isDotHidden(name string) bool { return len(name) > 1 && name[0] == '.' }
