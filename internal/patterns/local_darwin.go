package patterns

import (
	"io/fs"
	"syscall"
)

// sfDataless marks a file provider placeholder whose data is not on this
// disk (SF_DATALESS in sys/stat.h): reading it downloads it.
const sfDataless = 0x40000000

func placeholder(fi fs.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Flags&sfDataless != 0
}
