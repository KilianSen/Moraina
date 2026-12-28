package scan

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// sfDataless marks a file provider placeholder (iCloud Drive, OneDrive and
// others in ~/Library/CloudStorage) whose data is not on this disk
// (SF_DATALESS in sys/stat.h). Reading such a file downloads it; listing
// such a folder downloads its listing, and either waits until the
// provider answers.
const sfDataless = 0x40000000

// dataless reports whether st is of a dataless placeholder.
func dataless(st *unix.Stat_t) bool { return st.Flags&sfDataless != 0 }

// cloudDir reports whether the folder at path (links resolved) is a
// dataless placeholder, whose listing is in the cloud.
func cloudDir(path string) bool {
	var st unix.Stat_t
	return ignoringEINTR(func() error { return unix.Stat(path, &st) }) == nil && dataless(&st)
}

// stdCloud reports whether the standard library's file info is of a
// dataless placeholder.
func stdCloud(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Flags&sfDataless != 0
}
