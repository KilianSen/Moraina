//go:build !darwin && !windows

package patterns

import "io/fs"

// placeholder reports no file as a placeholder: elsewhere a cloud file's
// data is on this disk or the file is not listed (FUSE mounts are
// another file system, which a scan does not cross by default).
func placeholder(fs.FileInfo) bool { return false }
