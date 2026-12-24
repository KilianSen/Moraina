//go:build !windows

package configdir

import (
	"errors"
	"io/fs"
	"os"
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

// hold checks that the folder at path is not a link. Unix cannot keep a
// folder from being renamed while it is open.
func hold(path string) error {
	link, err := isLink(path)
	if err != nil {
		return err
	}
	if link {
		return errLink
	}
	return nil
}

// Release closes the folders Guard keeps open: none here.
func Release() {}
