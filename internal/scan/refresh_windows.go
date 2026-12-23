package scan

import (
	"errors"

	"golang.org/x/sys/windows"
)

// refreshVolOf returns volume information for listing folders again: the
// same listing class, without counting hard links once. Every file a
// refresh lists is already counted (it keeps what the scan counted for
// unchanged files) or new, and NTFS reuses the record numbers of deleted
// files at once, so a new file would often look like a link to one
// already counted.
func refreshVolOf(v *volInfo) *volInfo {
	r := &volInfo{}
	r.class.Store(v.class.Load())
	return r
}

// isNotDir reports whether err says a path is not a folder.
func isNotDir(err error) bool { return errors.Is(err, windows.ERROR_DIRECTORY) }

// linkCount returns the number of hard links of the file at path, 0 if it
// cannot be asked.
func linkCount(path string) uint32 {
	info, ok := standardInfo(path)
	if !ok {
		return 0
	}
	return info.NumberOfLinks
}
