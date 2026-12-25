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
	procFindFirstFileName     = windows.NewLazySystemDLL("kernel32.dll").NewProc("FindFirstFileNameW")
	procFindNextFileName      = windows.NewLazySystemDLL("kernel32.dll").NewProc("FindNextFileNameW")
	dirBufPool                = sync.Pool{New: func() any { b := make([]byte, dirBufSize); return &b }}
	errMalformed              = errors.New("malformed directory listing")
)

// volInfo is what listDir knows about the volume of one scan.
type volInfo struct {
	// class is the listing class in use; nil after the driver rejected the
	// classes, and listDirStd is used instead.
	class atomic.Pointer[dirClass]

	// On NTFS, files are counted once however many hard links they have
	// (WinSxS shares most of its files with System32): the seen pages
	// have a bit per MFT record already counted. The listing has no link
	// count, so every file is checked; a bitmap of MFT record numbers,
	// which are dense, costs one bit per record (about 600 KiB for a
	// volume of 5M records) rather than a map entry per file.
	dedupe bool
	// volRoot is the root of the scanned volume ("C:\"). Only folders on
	// it are deduplicated: a link followed to another volume lists file IDs
	// of that volume, which would collide with this one's.
	volRoot string
	*linkBits
	// refresh is set on the volume information of live refreshes, which
	// share the scan's linkBits (see refreshLinks).
	refresh *refreshLinks
}

// linkBits is what a scan of an NTFS volume keeps about the MFT records it
// counted.
type linkBits struct {
	seenMu sync.Mutex
	seen   map[uint64]*seenPage
	// dups are the further links the scan found, by node ID (noteLinks),
	// handed to the scan's hardLinks when it is done (endScan).
	dups     []linkDup
	scanDone bool
}

type linkDup struct {
	ino  uint64
	node uint32
}

const seenPageBits = 1 << 16

// seenPage covers seenPageBits MFT records: whether each was counted and,
// while the scan runs, what for (see seenScan). Only the bits are kept
// after the scan, for live refreshes.
type seenPage struct {
	bits [seenPageBits / 64]uint64
	scan *seenScan
}

// seenScan is what a scan keeps per MFT record until it is done: the
// allocation counted for it, in units of 8 bytes (what NTFS allocates is
// a multiple of 8), saturating, for links whose directory entries
// disagree (see firstLinks); and the ID of the node that carries it, for
// telling hard links their carrier (noteLinks).
type seenScan struct {
	alloc   [seenPageBits]uint32
	carrier [seenPageBits]uint32
}

// refreshLinks is what a live refresh asks about the tree when it lists
// a new file that may be a hard link of one counted already.
type refreshLinks struct {
	// known reports whether the file is known as linked, with its carrier.
	known func(linkKey) bool
	// find returns the file node at a path that carries its data, or nil.
	find func(path string) *Node
}

// newVolInfo picks the listing class for the volume of root. Network
// drives are not asked anything (a dead server would stall the call) and
// get the plain class: file IDs from SMB servers are not reliable enough
// to drop data as already counted.
//
// Hard links are told apart on local NTFS only. The listing has file IDs
// but no link counts, so every file whose ID was seen is dropped as a
// further link, which only an ID that names one file on one volume
// allows. An SMB server's IDs are its own (Samba makes them from inode
// numbers, which collide where a share spans filesystems, and reports
// "NTFS" as the file system name like Windows does), and asking each file
// for its link count costs a round trip per file. ReFS IDs are 128-bit
// and not dense MFT record numbers, which the per-record bitmap below
// relies on. FAT and exFAT have no hard links.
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
		v.linkBits = &linkBits{seen: map[uint64]*seenPage{}}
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
	final, _, err := resolveDir(path)
	if err != nil {
		return path
	}
	return final
}

// countLinks counts every file of the listing of dir once however many
// hard links it has, leaving out the entries skip says are not counted
// (excluded): a file whose MFT record was already counted gets no
// allocation. It runs after exclusion, so that a link whose other name is
// excluded keeps its allocation.
//
// During a live refresh (v.refresh set) it is told the new files of a
// listing only (skip leaves out the others) and works out each one's
// link count instead: see refreshLinks.
func (v *volInfo) countLinks(dir string, out []entry, skip func(i int) bool) {
	if !v.linksByID(dir) {
		return
	}
	if v.refresh != nil {
		v.refreshLinks(dir, out, skip)
		return
	}
	v.firstLinks(dir, out, skip)
}

// linksByID reports whether hard links in the folder dir are told apart by
// their file IDs: on the scan's NTFS volume.
func (v *volInfo) linksByID(dir string) bool { return v.dedupe && v.onVolume(dir) }

// tracksLinks reports whether a scan tells noteLinks which nodes the
// files of the folder dir became.
func (v *volInfo) tracksLinks(dir string) bool { return v.refresh == nil && v.linksByID(dir) }

// noteLinks records, for the files of one folder just added to the tree,
// which node carries the data of each MFT record and which are further
// links of one.
func (v *volInfo) noteLinks(notes []linkNote) {
	if len(notes) == 0 {
		return
	}
	v.seenMu.Lock()
	defer v.seenMu.Unlock()
	for _, nt := range notes {
		page, rec := v.page(nt.ino)
		switch {
		case page.scan == nil:
		case nt.linked:
			v.dups = append(v.dups, linkDup{nt.ino, nt.n.ID})
		default:
			page.scan.carrier[rec] = nt.n.ID
		}
	}
}

// endScan calls fn with the file ID, carrier and node of each further link
// the scan found, and then lets go of what only the scan needed.
func (v *volInfo) endScan(fn func(ino uint64, carrier, link uint32)) {
	if v == nil || v.linkBits == nil {
		return
	}
	v.seenMu.Lock()
	defer v.seenMu.Unlock()
	for _, d := range v.dups {
		if page := v.seen[(d.ino&(1<<48-1))/seenPageBits]; page != nil && page.scan != nil {
			fn(d.ino, page.scan.carrier[(d.ino&(1<<48-1))%seenPageBits], d.node)
		}
	}
	v.dups = nil
	for _, page := range v.seen {
		page.scan = nil
	}
	v.scanDone = true
}

// markCounted records the MFT records an MFT scan counted (a bit per
// record), for live refreshes, which list folders.
func (v *volInfo) markCounted(counted []uint64) {
	if v == nil || v.linkBits == nil {
		return
	}
	v.seenMu.Lock()
	defer v.seenMu.Unlock()
	const words = seenPageBits / 64
	for w, bits := range counted {
		if bits == 0 {
			continue
		}
		page := v.seen[uint64(w/words)]
		if page == nil {
			page = new(seenPage)
			v.seen[uint64(w/words)] = page
		}
		page.bits[w%words] |= bits
	}
	v.scanDone = true
}

// refreshLinks works out, for each new file of a live refresh's listing of
// dir, whether it may be a further link of data the tree counts. A file
// whose MFT record no scan or refresh counted is new data (its record is
// marked now). For one whose record was counted (a link to it, or a new
// file in the record of a deleted one: NTFS reuses them at once) the file
// is asked for its link count; and if it has more than one link, not
// known yet, its other names are looked up in the tree for the carrier.
// addEntry then counts it (see hardLinks.see).
func (v *volInfo) refreshLinks(dir string, out []entry, skip func(i int) bool) {
	// first maps the records first counted by this listing to their
	// entries: a link of one in the same listing has its link count too.
	var first map[uint64]int
	for i := range out {
		e := &out[i]
		if e.dir || e.link || e.cloud || e.ino == 0 || skip != nil && skip(i) {
			continue
		}
		v.seenMu.Lock()
		page, rec := v.page(e.ino)
		word, bit := &page.bits[rec/64], uint64(1)<<(rec%64)
		counted := *word&bit != 0
		*word |= bit
		v.seenMu.Unlock()
		if !counted {
			if first == nil {
				first = map[uint64]int{}
			}
			first[e.ino] = i
			continue
		}
		path := filepath.Join(dir, e.name)
		e.nlink = uint64(linkCount(path))
		if j, ok := first[e.ino]; ok {
			out[j].nlink = e.nlink // so that addEntry sees it as the carrier
		}
		if e.nlink <= 1 || v.refresh.known(linkKey{0, e.ino}) {
			continue
		}
		for _, name := range otherNames(path, v.volRoot) {
			if c := v.refresh.find(name); c != nil {
				e.carrier = c
				break
			}
		}
	}
}

// otherNames returns the paths of the other hard links of the file at
// path, on the volume whose root is volRoot.
func otherNames(path, volRoot string) []string {
	p, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return nil
	}
	vr := strings.TrimSuffix(volRoot, `\`)
	var out []string
	buf := make([]uint16, windows.MAX_PATH)
	n := uint32(len(buf))
	h, _, callErr := procFindFirstFileName.Call(uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&buf[0])))
	if windows.Handle(h) == windows.InvalidHandle {
		if errors.Is(callErr, windows.ERROR_MORE_DATA) && n > uint32(len(buf)) && n < 1<<16 {
			buf = make([]uint16, n)
			h, _, _ = procFindFirstFileName.Call(uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&buf[0])))
		}
		if windows.Handle(h) == windows.InvalidHandle {
			return nil
		}
	}
	defer func() { _ = windows.FindClose(windows.Handle(h)) }()
	for range 1024 { // NTFS allows 1024 links
		name := vr + windows.UTF16ToString(buf[:min(int(n), len(buf))])
		if !strings.EqualFold(name, path) {
			out = append(out, name)
		}
		n = uint32(len(buf))
		ok, _, callErr := procFindNextFileName.Call(h, uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&buf[0])))
		if ok == 0 {
			if !errors.Is(callErr, windows.ERROR_MORE_DATA) || n >= 1<<16 {
				break
			}
			buf = make([]uint16, n)
			n = uint32(len(buf))
			if ok, _, _ := procFindNextFileName.Call(h, uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&buf[0]))); ok == 0 {
				break
			}
		}
	}
	return out
}

// firstLinks clears the allocation of every file in out (in the folder
// dir) whose MFT record was already counted, and marks the others counted.
//
// NTFS updates the sizes in the directory entry of the link a file was
// written through only: the other links list what the file had when they
// were last written through. So when a later link lists another allocation
// than the first, the file itself is asked: its size replaces the listed
// one, and if it allocates more than was counted for it, the difference is
// counted on this link. (Links that agree are not asked: on C:\Windows,
// asking each took as long as the listing.)
func (v *volInfo) firstLinks(dir string, out []entry, skip func(i int) bool) {
	var dups []int
	v.seenMu.Lock()
	for i := range out {
		e := &out[i]
		if e.dir || e.link || e.ino == 0 || skip != nil && skip(i) {
			continue
		}
		page, rec := v.page(e.ino)
		word, bit := &page.bits[rec/64], uint64(1)<<(rec%64)
		if *word&bit != 0 {
			if !e.cloud && allocUnits(e.alloc) != page.scan.alloc[rec] {
				dups = append(dups, i) // the entries disagree
			}
			e.alloc, e.linked = 0, true // a hard link to data already counted
			continue
		}
		*word |= bit
		page.scan.alloc[rec] = allocUnits(e.alloc)
	}
	v.seenMu.Unlock()
	if len(dups) == 0 {
		return
	}
	// Asked without holding seenMu: each is a call to the filesystem.
	info := make([]fileStandardInfo, len(dups))
	ok := make([]bool, len(dups))
	for j, i := range dups {
		info[j], ok[j] = standardInfo(filepath.Join(dir, out[i].name))
	}
	v.seenMu.Lock()
	defer v.seenMu.Unlock()
	for j, i := range dups {
		if !ok[j] || info[j].Directory {
			continue
		}
		e := &out[i]
		e.size = info[j].EndOfFile
		if units := allocUnits(info[j].AllocationSize); units != maxAllocUnits {
			page, rec := v.page(e.ino)
			if counted := page.scan.alloc[rec]; counted != maxAllocUnits && units > counted {
				e.alloc = int64(units-counted) * 8
				page.scan.alloc[rec] = units
			}
		}
	}
}

// page returns the seenPage of the MFT record in the file ID ino and the
// record's index in it. Caller holds seenMu.
func (v *volInfo) page(ino uint64) (*seenPage, uint64) {
	rec := ino & (1<<48 - 1) // the sequence number is in the top 16 bits
	page := v.seen[rec/seenPageBits]
	if page == nil {
		page = new(seenPage)
		if !v.scanDone {
			page.scan = new(seenScan)
		}
		v.seen[rec/seenPageBits] = page
	}
	return page, rec % seenPageBits
}

// maxAllocUnits stands for an allocation too large for a seenPage (32 GiB
// and more), which firstLinks does not correct.
const maxAllocUnits = 1<<32 - 1

func allocUnits(alloc int64) uint32 {
	return uint32(min(max(alloc, 0)/8, maxAllocUnits))
}

// fileStandardInfo is FILE_STANDARD_INFO.
type fileStandardInfo struct {
	AllocationSize int64
	EndOfFile      int64
	NumberOfLinks  uint32
	DeletePending  bool
	Directory      bool
}

// standardInfo asks a file for its size, allocation and number of links,
// which unlike its directory entries are always up to date. It opens the
// file for its attributes only, which does not recall a cloud file.
func standardInfo(path string) (fileStandardInfo, bool) {
	var info fileStandardInfo
	p, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return info, false
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return info, false
	}
	defer func() { _ = windows.CloseHandle(h) }()
	err = windows.GetFileInformationByHandleEx(h, windows.FileStandardInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	return info, err == nil
}

// onVolume reports whether path lies on the scanned volume. volRoot ends
// in a separator; the root of a volume mounted in a folder (C:\Mount\Vol)
// is on it too.
func (v *volInfo) onVolume(path string) bool {
	vr := strings.TrimSuffix(v.volRoot, `\`)
	if vr == "" || len(path) < len(vr) || !strings.EqualFold(path[:len(vr)], vr) {
		return false
	}
	return len(path) == len(vr) || path[len(vr)] == '\\'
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
		// Entries are aligned (to 8 bytes); an odd offset would misalign
		// the name read as UTF-16 below.
		if nameLen%2 != 0 || nameEnd > len(b) || (next != 0 && next < nameEnd) || next%2 != 0 {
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
