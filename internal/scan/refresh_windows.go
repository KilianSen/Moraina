package scan

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// refreshVolOf returns volume information for listing folders of the scan
// s again: the same listing class and the records counted, which tell
// new files that are hard links of data counted already apart from new
// data (see refreshLinks).
func refreshVolOf(v *volInfo, s *Scan) *volInfo {
	r := &volInfo{dedupe: v.dedupe, volRoot: v.volRoot, linkBits: v.linkBits}
	r.class.Store(v.class.Load())
	if r.dedupe {
		r.refresh = &refreshLinks{known: s.hard.known, find: s.Tree.carrierAt}
	}
	return r
}

// isNotDir reports whether err says a path is not a folder.
func isNotDir(err error) bool { return errors.Is(err, windows.ERROR_DIRECTORY) }

// fileNow is what a file says of itself, as opposed to its directory
// entry: its size, allocation, time (unix seconds) and link count.
type fileNow struct {
	size, alloc, mtime int64
	nlink              uint32
}

// fileNowOf asks the file at path for its size, allocation, time and link
// count, opening it for its attributes only (no cloud file is recalled).
func fileNowOf(path string) (fileNow, bool) {
	p, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return fileNow{}, false
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return fileNow{}, false
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var std fileStandardInfo
	var basic struct {
		creation, access, write, change int64
		attrs, _                        uint32
	}
	if windows.GetFileInformationByHandleEx(h, windows.FileStandardInfo, (*byte)(unsafe.Pointer(&std)), uint32(unsafe.Sizeof(std))) != nil ||
		windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic))) != nil ||
		std.Directory {
		return fileNow{}, false
	}
	return fileNow{std.EndOfFile, std.AllocationSize, filetimeToUnix(basic.write), std.NumberOfLinks}, true
}

// linkCount returns the number of hard links of the file at path, 0 if it
// cannot be asked.
func linkCount(path string) uint32 {
	info, ok := standardInfo(path)
	if !ok {
		return 0
	}
	return info.NumberOfLinks
}

// known reports whether the file key is known as linked with a carrier
// in the tree.
func (h *hardLinks) known(key linkKey) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	g := h.byKey[key]
	return g != nil && g.carrier != nil && alive(g.carrier)
}

// carrierAt returns the file node at path if it carries data (not a
// further hard link, a cloud file or one allocating nothing), or nil.
func (t *Tree) carrierAt(path string) *Node {
	id, ok := t.Lookup(path)
	if !ok {
		return nil
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	n := t.lookup(id)
	if n == nil || n.IsDir() || n.has(flagLinked|flagLink|flagCloud) || n.alloc.Load() == 0 {
		return nil
	}
	return n
}

// longNames returns dirty with short (8.3) names in its paths replaced by
// the long ones: a change notification names a file by the name it was
// opened by, and a program working through a short path (C:\PROGRA~1\…,
// installers) makes paths whose folders are no names in the tree.
func longNames(dirty []Dirty) []Dirty {
	var out []Dirty
	for i, d := range dirty {
		if !strings.Contains(d.Path, "~") {
			continue
		}
		long := longName(d.Path)
		if long == d.Path {
			continue
		}
		if out == nil {
			out = slices.Clone(dirty)
		}
		out[i].Path = long
	}
	if out == nil {
		return dirty
	}
	return out
}

// longRootPath returns root with its short names made long, root itself
// if it has none (or no longer exists).
func longRootPath(root string) string {
	if !strings.Contains(root, "~") {
		return root
	}
	return longName(filepath.Clean(root))
}

// longName returns path with its short names made long, as far as it
// exists: the part that no longer does (a file deleted meanwhile) is kept.
func longName(path string) string {
	rest := ""
	for p := path; ; {
		if long, ok := getLongPathName(p); ok {
			return filepath.Join(long, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return path
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

func getLongPathName(path string) (string, bool) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", false
	}
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetLongPathName(p, &buf[0], uint32(len(buf)))
		switch {
		case err != nil || n == 0:
			return "", false
		case int(n) > len(buf):
			buf = make([]uint16, n)
		default:
			return windows.UTF16ToString(buf[:n]), true
		}
	}
}
