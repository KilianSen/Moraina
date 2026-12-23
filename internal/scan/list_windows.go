package scan

import (
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	dirBufSize  = 256 * 1024
	attrSparse  = 0x200
	attrOffline = 0x1000
	// A reparse tag with this bit is a "name surrogate": it points somewhere
	// else (symlinks, junctions, mounted folders). Others, such as OneDrive
	// placeholders or deduplicated files, are ordinary files and directories.
	tagNameSurrogate = 0x20000000
	// FILETIME counts 100 ns intervals since 1601.
	filetimeUnixEpoch = 116444736000000000
	filetimePerSecond = 10_000_000
)

// dirClass describes one information class of GetFileInformationByHandleEx
// that lists a directory. All of them start like FILE_FULL_DIR_INFO:
//
//	0  NextEntryOffset uint32    40 EndOfFile      int64
//	4  FileIndex       uint32    48 AllocationSize int64
//	8  CreationTime    int64     56 FileAttributes uint32
//	16 LastAccessTime  int64     60 FileNameLength uint32 (bytes)
//	24 LastWriteTime   int64     64 EaSize         uint32 (the reparse tag
//	32 ChangeTime      int64        of reparse points)
type dirClass struct {
	first, next uint32 // the restart class for the first call, then the other
	nameOff     int    // where FileName starts
	idOff       int    // where the 64-bit file ID is, or 0
	tagOff      int    // where the reparse tag is
}

const dirHeaderSize = 68

var (
	// classFull is FILE_FULL_DIR_INFO: no file IDs, understood everywhere.
	classFull = &dirClass{windows.FileFullDirectoryRestartInfo, windows.FileFullDirectoryInfo, 68, 0, 64}
	// classIDExtd is FILE_ID_EXTD_DIR_INFO (Windows 8 and later), which
	// adds ReparsePointTag at 68 and a 128-bit file ID at 72. On NTFS its
	// low 64 bits are the file's MFT reference, the same for all its hard
	// links. (FILE_ID_BOTH_DIR_INFO has the ID too, but it also returns
	// short names, which made listing C:\Windows 20 times slower.)
	classIDExtd = &dirClass{windows.FileIdExtdDirectoryRestartInfo, windows.FileIdExtdDirectoryInfo, 88, 72, 68}
)

var (
	procGetCompressedFileSize = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCompressedFileSizeW")
	dirBufPool                = sync.Pool{New: func() any { b := make([]byte, dirBufSize); return &b }}
	errMalformed              = errors.New("malformed directory listing")
)

// volInfo is what listDir knows about the volume of one scan.
type volInfo struct {
	// class is the listing class in use; nil after the driver rejected the
	// classes, and listDirStd is used instead.
	class atomic.Pointer[dirClass]

	// On NTFS, files are counted once however many hard links they have
	// (WinSxS shares most of its files with System32): seen has a bit per
	// MFT record already counted. The listing has no link count, so every
	// file is checked; a bitmap of MFT record numbers, which are dense,
	// costs one bit per record (a few hundred KiB for a system drive)
	// rather than a map entry per file.
	dedupe bool
	// volRoot is the root of the scanned volume ("C:\"). Only folders on
	// it are deduplicated: a link followed to another volume lists file IDs
	// of that volume, which would collide with this one's.
	volRoot string
	seenMu  sync.Mutex
	seen    map[uint64]*[seenPageBits / 64]uint64
}

const seenPageBits = 1 << 16

// newVolInfo picks the listing class for the volume of root. Network
// drives are not asked anything (a dead server would stall the call) and
// get the plain class: file IDs from SMB servers are not reliable enough
// to drop data as already counted.
func newVolInfo(root string) *volInfo {
	v := &volInfo{}
	v.class.Store(classFull)
	volRoot := volumeRoot(localFinalPath(root))
	if volRoot == "" {
		return v
	}
	p, err := windows.UTF16PtrFromString(volRoot)
	if err != nil || windows.GetDriveType(p) == windows.DRIVE_REMOTE {
		return v
	}
	var flags uint32
	fsName := make([]uint16, windows.MAX_PATH+1)
	if windows.GetVolumeInformation(p, nil, 0, nil, nil, &flags, &fsName[0], uint32(len(fsName))) != nil {
		return v
	}
	const hardLinks = 0x00400000 // FILE_SUPPORTS_HARD_LINKS
	if windows.UTF16ToString(fsName) == "NTFS" && flags&windows.FILE_SUPPORTS_OPEN_BY_FILE_ID != 0 && flags&hardLinks != 0 {
		v.class.Store(classIDExtd)
		v.dedupe = true
		v.volRoot = volRoot
		v.seen = map[uint64]*[seenPageBits / 64]uint64{}
	}
	return v
}

// volumeRoot returns the root of the volume path is on ("C:\",
// "\\server\share\"), or "" for paths it does not understand.
func volumeRoot(path string) string {
	if strings.HasPrefix(path, `\\`) && !strings.HasPrefix(path, `\\?\`) && !strings.HasPrefix(path, `\\.\`) {
		return "" // UNC: a network share
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	buf := make([]uint16, windows.MAX_PATH+1)
	if windows.GetVolumePathName(p, &buf[0], uint32(len(buf))) != nil {
		return ""
	}
	return windows.UTF16ToString(buf)
}

// localFinalPath resolves the links in path (a scan root that is a
// junction to another volume is read as that volume) unless it is on a
// network drive, which is not asked anything. It returns path when it
// cannot be resolved.
func localFinalPath(path string) string {
	volRoot := volumeRoot(path)
	if volRoot == "" {
		return path
	}
	p, err := windows.UTF16PtrFromString(volRoot)
	if err != nil || windows.GetDriveType(p) == windows.DRIVE_REMOTE {
		return path
	}
	final, err := finalPath(path)
	if err != nil {
		return path
	}
	return final
}

// finalPath returns the path a folder really is at, its links resolved:
// "C:\â€¦", or "\\server\share\â€¦" for a link to a network share.
func finalPath(path string) (string, error) {
	p, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(p, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0) // FILE_NAME_NORMALIZED, VOLUME_NAME_DOS
		if err != nil {
			return "", err
		}
		if int(n) < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]uint16, n+1)
	}
	s := windows.UTF16ToString(buf)
	if rest, ok := strings.CutPrefix(s, `\\?\UNC\`); ok {
		return `\\` + rest, nil
	}
	return strings.TrimPrefix(s, `\\?\`), nil
}

// firstLinks clears the allocation of every file in out whose MFT record
// was already counted, and marks the others counted.
func (v *volInfo) firstLinks(out []entry) {
	v.seenMu.Lock()
	defer v.seenMu.Unlock()
	for i := range out {
		e := &out[i]
		if e.dir || e.link || e.ino == 0 {
			continue
		}
		rec := e.ino & (1<<48 - 1) // the sequence number is in the top 16 bits
		page := v.seen[rec/seenPageBits]
		if page == nil {
			page = new([seenPageBits / 64]uint64)
			v.seen[rec/seenPageBits] = page
		}
		word, bit := &page[rec%seenPageBits/64], uint64(1)<<(rec%64)
		if *word&bit != 0 {
			e.alloc = 0 // a hard link to data already counted
		}
		*word |= bit
	}
}

// onVolume reports whether path lies on the scanned volume.
func (v *volInfo) onVolume(path string) bool {
	return len(path) >= len(v.volRoot) && strings.EqualFold(path[:len(v.volRoot)], v.volRoot)
}

// devOf is unused on Windows: a drive letter is one volume, and mount
// points inside it are reparse points, which are never followed.
func devOf(fs.FileInfo) uint64 { return 0 }

// linkPath returns the path to pass to os.Readlink: with the \\?\ prefix,
// so that long names and names ending in a dot or space work.
func linkPath(path string) string { return longPath(path) }

// errUnsupported is returned by listWith when the driver rejects the class.
var errUnsupported = errors.New("listing class not supported")

// listDir reads a directory with GetFileInformationByHandleEx, which
// returns names, sizes, allocation and times for many entries per call.
func listDir(path string, v *volInfo) ([]entry, error) {
	for {
		class := v.class.Load()
		if class == nil {
			return listDirStd(path, v)
		}
		out, err := listWith(path, class)
		if errors.Is(err, errUnsupported) {
			// Fall back for the whole volume, to the plain class and then to
			// the standard library.
			next := classFull
			if class == classFull {
				next = nil
			}
			v.class.CompareAndSwap(class, next)
			continue
		}
		if v.dedupe && class.idOff > 0 && v.onVolume(path) {
			v.firstLinks(out)
		}
		return out, err
	}
}

func listWith(path string, class *dirClass) ([]entry, error) {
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
	for first := true; ; first = false {
		infoClass := class.next
		if first {
			infoClass = class.first
		}
		err := windows.GetFileInformationByHandleEx(h, infoClass, &buf[0], uint32(len(buf)))
		switch {
		case err == nil:
		case errors.Is(err, windows.ERROR_NO_MORE_FILES):
			return out, nil
		case first && errors.Is(err, windows.ERROR_FILE_NOT_FOUND):
			// An empty directory without "." and "..", such as the root of
			// an empty volume (go.dev/issue/61159).
			return nil, nil
		case first && (errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_NOT_SUPPORTED)):
			return nil, errUnsupported
		default:
			return out, &fs.PathError{Op: "readdir", Path: path, Err: err}
		}
		if out, err = parseDirInfo(out, buf, class, path); err != nil {
			return out, &fs.PathError{Op: "readdir", Path: path, Err: err}
		}
	}
}

// parseDirInfo appends the entries of one buffer of directory information
// to out, checking every offset against the buffer.
func parseDirInfo(out []entry, buf []byte, class *dirClass, dir string) ([]entry, error) {
	le := binary.LittleEndian
	for off := 0; ; {
		if off < 0 || off+dirHeaderSize > len(buf) || off+class.nameOff > len(buf) {
			return out, errMalformed
		}
		b := buf[off:]
		next := int(le.Uint32(b[0:]))
		nameLen := int(le.Uint32(b[60:]))
		nameEnd := class.nameOff + nameLen
		if nameLen%2 != 0 || nameEnd > len(b) || (next != 0 && next < nameEnd) {
			return out, errMalformed
		}
		var name []uint16
		if nameLen > 0 {
			name = unsafe.Slice((*uint16)(unsafe.Pointer(&b[class.nameOff])), nameLen/2)
		}
		if !isDotName(name) {
			info := dirInfo{
				lastWrite: int64(le.Uint64(b[24:])),
				eof:       int64(le.Uint64(b[40:])),
				alloc:     int64(le.Uint64(b[48:])),
				attrs:     le.Uint32(b[56:]),
				tag:       le.Uint32(b[class.tagOff:]),
			}
			if class.idOff > 0 {
				info.id = le.Uint64(b[class.idOff:])
			}
			out = append(out, makeEntry(dir, &info, name))
		}
		if next == 0 {
			return out, nil
		}
		off += next
	}
}

// dirInfo holds the fields of a listing entry that makeEntry uses.
type dirInfo struct {
	lastWrite, eof, alloc int64
	attrs, tag            uint32
	id                    uint64
}

// isDotName reports whether name is "." or "..".
func isDotName(name []uint16) bool {
	return (len(name) == 1 && name[0] == '.') || (len(name) == 2 && name[0] == '.' && name[1] == '.')
}

func makeEntry(dir string, info *dirInfo, name []uint16) entry {
	attrs := info.attrs
	e := entry{name: windows.UTF16ToString(name), mtime: filetimeToUnix(info.lastWrite), hidden: attrs&attrHidden != 0}
	switch {
	case attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && info.tag&tagNameSurrogate != 0:
		e.link = true
		e.target = readlink(filepath.Join(dir, e.name))
	case attrs&windows.FILE_ATTRIBUTE_DIRECTORY != 0:
		e.dir = true
		// Listing it would make the cloud provider fetch its contents.
		e.cloud = attrs&windows.FILE_ATTRIBUTE_RECALL_ON_OPEN != 0
	default:
		e.size = info.eof
		e.alloc = info.alloc
		e.ino = info.id
		// The data of a cloud placeholder is not on this disk: what the
		// listing reports is right, and asking more could download it.
		e.cloud = attrs&(windows.FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS|attrOffline) != 0
		// NTFS reports what a compressed or sparse file really allocates
		// in the listing already; a file compressed by the Windows Overlay
		// Filter shows as allocating nothing (and as neither sparse nor a
		// reparse point), so only those are asked.
		if !e.cloud && e.alloc == 0 && e.size > 0 && attrs&attrSparse == 0 {
			e.alloc = compressedSize(filepath.Join(dir, e.name), e.alloc)
		}
	}
	return e
}

// readlink returns where a symlink or junction points, or "".
func readlink(path string) string {
	target, err := os.Readlink(linkPath(path))
	if err != nil {
		return ""
	}
	return target
}

// filetimeToUnix converts a FILETIME to unix seconds, rounding down. 0
// (not set, which some network filesystems report) stays 0, "unknown",
// rather than becoming the year 1601.
func filetimeToUnix(ft int64) int64 {
	if ft == 0 {
		return 0
	}
	d := ft - filetimeUnixEpoch
	s := d / filetimePerSecond
	if d%filetimePerSecond < 0 {
		s-- // division truncates toward zero; times before 1970 round down too
	}
	return s
}

// compressedSize asks Windows what a file occupies on disk. A directory
// listing does not tell for files compressed by the Windows Overlay Filter
// (CompactOS, compact /exe), whose data is kept in another stream and
// which it reports as using none.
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

// longPath adds the \\?\ prefix so paths longer than MAX_PATH work. Paths
// that already name a device (\\?\…, \\.\…) are left alone.
func longPath(path string) string {
	switch {
	case strings.HasPrefix(path, `\\?\`), strings.HasPrefix(path, `\\.\`):
		return path
	case strings.HasPrefix(path, `\\`):
		return `\\?\UNC\` + path[2:]
	default:
		return `\\?\` + path
	}
}
