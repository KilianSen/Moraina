package patterns

import (
	"io/fs"
	"syscall"

	"golang.org/x/sys/windows"
)

// offlineAttrs mark a file whose data is not on this disk (a cloud
// placeholder, a file moved to tape): reading it fetches it.
const offlineAttrs = windows.FILE_ATTRIBUTE_OFFLINE | windows.FILE_ATTRIBUTE_RECALL_ON_OPEN |
	windows.FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS

func placeholder(fi fs.FileInfo) bool {
	d, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	return ok && d.FileAttributes&offlineAttrs != 0
}
