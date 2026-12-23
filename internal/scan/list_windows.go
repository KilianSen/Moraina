package scan

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// fileFullDirInfo mirrors FILE_FULL_DIR_INFO, which x/sys does not define.
type fileFullDirInfo struct {
	NextEntryOffset uint32
	FileIndex       uint32
	CreationTime    int64
	LastAccessTime  int64
	LastWriteTime   int64
	ChangeTime      int64
	EndOfFile       int64
	AllocationSize  int64
	FileAttributes  uint32
	FileNameLength  uint32
	EaSize          uint32 // holds the reparse tag for reparse points
	FileName        [1]uint16
}

const (
	dirBufSize     = 256 * 1024
	attrSparse     = 0x200
	attrCompressed = 0x800
	// A reparse tag with this bit is a "name surrogate": it points somewhere
	// else (symlinks, junctions). Others, such as OneDrive placeholders or
	// deduplicated files, are ordinary files and directories.
	tagNameSurrogate = 0x20000000
	// FILETIME counts 100 ns intervals since 1601.
	filetimeUnixEpoch = 116444736000000000
)

var (
	procGetCompressedFileSize = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCompressedFileSizeW")
	dirBufPool                = sync.Pool{New: func() any { b := make([]byte, dirBufSize); return &b }}
)

type volInfo struct{}

func newVolInfo(string) *volInfo { return &volInfo{} }

// devOf is unused on Windows: a drive letter is one volume, and mount
// points inside it are reparse points, which are never followed.
func devOf(fs.FileInfo) uint64 { return 0 }

// listDir reads a directory with GetFileInformationByHandleEx, which
// returns names, sizes, allocation and times for many entries per call.
func listDir(path string, _ *volInfo) ([]entry, error) {
	p, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	defer func() { _ = windows.CloseHandle(h) }()

	bufp, ok := dirBufPool.Get().(*[]byte)
	if !ok {
		b := make([]byte, dirBufSize)
		bufp = &b
	}
	defer dirBufPool.Put(bufp)
	buf := *bufp

	var out []entry
	class := uint32(windows.FileFullDirectoryRestartInfo)
	for {
		err := windows.GetFileInformationByHandleEx(h, class, &buf[0], uint32(len(buf)))
		class = windows.FileFullDirectoryInfo
		if err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				return out, nil
			}
			return out, &fs.PathError{Op: "readdir", Path: path, Err: err}
		}
		for off := 0; ; {
			info := (*fileFullDirInfo)(unsafe.Pointer(&buf[off]))
			name := unsafe.Slice(&info.FileName[0], info.FileNameLength/2)
			if !isDotName(name) {
				out = append(out, makeEntry(path, info, name))
			}
			if info.NextEntryOffset == 0 {
				break
			}
			off += int(info.NextEntryOffset)
		}
	}
}

// isDotName reports whether name is "." or "..".
func isDotName(name []uint16) bool {
	return (len(name) == 1 && name[0] == '.') || (len(name) == 2 && name[0] == '.' && name[1] == '.')
}

func makeEntry(dir string, info *fileFullDirInfo, name []uint16) entry {
	attrs := info.FileAttributes
	e := entry{
		name:  windows.UTF16ToString(name),
		mtime: (info.LastWriteTime - filetimeUnixEpoch) / 10_000_000,
	}
	switch {
	case attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && info.EaSize&tagNameSurrogate != 0:
		e.link = true
	case attrs&windows.FILE_ATTRIBUTE_DIRECTORY != 0:
		e.dir = true
	default:
		e.size = info.EndOfFile
		e.alloc = info.AllocationSize
		if attrs&(attrSparse|attrCompressed) != 0 {
			e.alloc = compressedSize(filepath.Join(dir, e.name), e.alloc)
		}
	}
	return e
}

// compressedSize asks Windows for the real on-disk size of a compressed or
// sparse file; the directory listing reports the uncompressed allocation.
func compressedSize(path string, fallback int64) int64 {
	p, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return fallback
	}
	var high uint32
	low, _, callErr := procGetCompressedFileSize.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&high)))
	if uint32(low) == 0xFFFFFFFF && !errors.Is(callErr, windows.ERROR_SUCCESS) {
		return fallback
	}
	return int64(high)<<32 | int64(uint32(low))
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
