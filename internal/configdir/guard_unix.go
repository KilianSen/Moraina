//go:build !windows

package configdir

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// isLink reports whether path is a symbolic link.
func isLink(path string) (bool, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, errNotExist
	}
	if err != nil {
		return false, err
	}
	return fi.Mode()&fs.ModeSymlink != 0, nil
}

// systemLink reports whether the symbolic link at path belongs to root and
// lies in a folder of root's that no one else may change (written by
// root alone, or sticky, where only an entry's owner can replace it): a
// link only root could have made and can replace, such as macOS's /var.
func systemLink(path string) bool {
	return ownedByRoot(path, false) && ownedByRoot(filepath.Dir(path), true)
}

// ownedByRoot reports whether path belongs to root: the item itself, not
// followed, or for a folder (followed: the links above it are checked
// already) also that no one else may add, rename or replace entries in it.
func ownedByRoot(path string, folder bool) bool {
	stat := os.Lstat
	if folder {
		stat = os.Stat
	}
	fi, err := stat(path)
	if err != nil {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != 0 {
		return false
	}
	if !folder {
		return true
	}
	return fi.IsDir() && (fi.Mode().Perm()&0o022 == 0 || fi.Mode()&fs.ModeSticky != 0)
}

// hold checks that the folder at path is not a link. Unix cannot keep a
// folder from being renamed while it is open: there is nothing to release.
func hold(path string) (release func(), err error) {
	link, err := isLink(path)
	if err != nil {
		return nil, err
	}
	if link {
		return nil, errLink
	}
	return func() {}, nil
}

// keep keeps nothing open (see hold).
func keep([]func()) {}

// Release closes the folders Guard keeps open: none here.
func Release() {}
