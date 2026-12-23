//go:build unix

package update

import (
	"errors"
	"os"
	"syscall"
)

// openHeld opens the file at path for reading, refusing a symbolic link.
// Unix has no share modes: the installer helper, which relies on them, is
// only used on Windows.
func openHeld(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0) //nolint:gosec // a staged update
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, &os.PathError{Op: "open", Path: path, Err: errors.Join(err, errors.New("not a plain file"))}
	}
	return f, nil
}
