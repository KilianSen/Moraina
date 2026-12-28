package patterns

import (
	"errors"
	"io/fs"
	"os"
)

// errNotLocal is returned by openLocal for a file it does not read.
var errNotLocal = errors.New("not a file whose data is on this disk")

// notPlain are the modes of entries that are not plain files: reading a
// named pipe or a device could block for good.
const notPlain = fs.ModeDir | fs.ModeNamedPipe | fs.ModeSocket | fs.ModeDevice | fs.ModeCharDevice

// openLocal opens a project file next to a directory being scanned (a
// package.json, a .gitignore) for reading, but only a plain file whose data
// is on this disk. A cloud placeholder (OneDrive, iCloud Drive, Dropbox and
// other file providers) would be downloaded by reading it, and the read
// waits until it is: for good while offline or while the provider does
// not answer, which would stall the scan that asked.
func openLocal(name string) (*os.File, error) {
	fi, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&notPlain != 0 || placeholder(fi) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: errNotLocal}
	}
	return os.Open(name) //nolint:gosec // a project file next to a directory being scanned
}
