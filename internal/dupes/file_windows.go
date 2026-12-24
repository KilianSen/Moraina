package dupes

import (
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// share lets other programs go on writing, renaming or deleting a file
// while it is read.
const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE

// openFile opens the regular file path for reading, hinting that it is
// read from start to end.
//
// It looks at the file first without asking for its data, and without
// following a reparse point: opening a placeholder whose data is
// elsewhere (cloud, tape) for reading may fetch it (RECALL_ON_OPEN), and
// a link or junction would lead elsewhere. A hydrated cloud file, a
// reparse point that is no link, is read as any file.
func openFile(path string) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES, share, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	var look windows.ByHandleFileInformation
	var tag fileAttributeTagInfo
	err = windows.GetFileInformationByHandle(h, &look)
	if err == nil && look.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		err = windows.GetFileInformationByHandleEx(h, windows.FileAttributeTagInfo, (*byte)(unsafe.Pointer(&tag)), uint32(unsafe.Sizeof(tag)))
	}
	_ = windows.CloseHandle(h)
	switch {
	case err != nil:
		return nil, &os.PathError{Op: "stat", Path: path, Err: err}
	case look.FileAttributes&offlineAttrs != 0:
		return nil, errOffline
	case look.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0,
		look.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && tag.ReparseTag&reparseTagNameSurrogate != 0:
		return nil, errChanged // a folder, link or junction now: the scan saw a file
	}
	h, err = windows.CreateFile(p, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_SEQUENTIAL_SCAN, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(h), path)
	// The same file as looked at, not one put in its place meanwhile.
	var got windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &got); err != nil {
		_ = f.Close()
		return nil, &os.PathError{Op: "stat", Path: path, Err: err}
	}
	if got.VolumeSerialNumber != look.VolumeSerialNumber || got.FileIndexHigh != look.FileIndexHigh || got.FileIndexLow != look.FileIndexLow {
		_ = f.Close()
		return nil, errChanged
	}
	return f, nil
}

// fileAttributeTagInfo is FILE_ATTRIBUTE_TAG_INFO.
type fileAttributeTagInfo struct {
	FileAttributes uint32
	ReparseTag     uint32
}

// reparseTagNameSurrogate marks reparse points that stand for another
// file or folder: symlinks, junctions (IsReparseTagNameSurrogate).
const reparseTagNameSurrogate = 0x20000000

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
