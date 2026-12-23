package dupes

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// openFile opens path for reading, sharing it fully so that other programs
// can go on writing, renaming or deleting it meanwhile, and hinting that it
// is read from start to end.
func openFile(path string) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_SEQUENTIAL_SCAN, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}

type fileInfo struct {
	id      identity
	size    int64
	mtimeNs int64
	offline bool
}

// Attributes of files whose data is not on this disk (cloud placeholders,
// files moved to tape): reading them would fetch it.
const offlineAttrs = windows.FILE_ATTRIBUTE_OFFLINE | windows.FILE_ATTRIBUTE_RECALL_ON_OPEN |
	windows.FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS

const filetimeUnixEpoch = 116444736000000000 // 100 ns intervals from 1601 to 1970

func statFile(f *os.File) (fileInfo, error) {
	var d windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &d); err != nil {
		return fileInfo{}, &os.PathError{Op: "stat", Path: f.Name(), Err: err}
	}
	ino := uint64(d.FileIndexHigh)<<32 | uint64(d.FileIndexLow)
	ft := int64(d.LastWriteTime.HighDateTime)<<32 | int64(d.LastWriteTime.LowDateTime)
	return fileInfo{
		// Some network file systems report no file index.
		id:      identity{vol: uint64(d.VolumeSerialNumber), ino: ino, ok: ino != 0},
		size:    int64(d.FileSizeHigh)<<32 | int64(d.FileSizeLow),
		mtimeNs: (ft - filetimeUnixEpoch) * 100,
		offline: d.FileAttributes&offlineAttrs != 0,
	}, nil
}

// longPath adds the \\?\ prefix so paths longer than MAX_PATH work.
func longPath(path string) string {
	switch {
	case strings.HasPrefix(path, `\\?\`):
		return path
	case strings.HasPrefix(path, `\\`):
		return `\\?\UNC\` + path[2:]
	default:
		return `\\?\` + path
	}
}

// volumeOf names the volume path is on: its drive letter or share.
func volumeOf(path string) string {
	return strings.ToUpper(filepath.VolumeName(path))
}

// isNetwork reports whether the volume is a network share or drive.
func isNetwork(vol string) bool {
	if strings.HasPrefix(vol, `\\`) {
		return true
	}
	root, err := windows.UTF16PtrFromString(vol + `\`)
	if err != nil {
		return false
	}
	return windows.GetDriveType(root) == windows.DRIVE_REMOTE
}
