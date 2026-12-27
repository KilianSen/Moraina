package configdir

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/sys/windows"
)

// held are the folders Guard keeps open until the process exits.
var held struct {
	mu       sync.Mutex
	releases []func()
}

// isLink reports whether path is a reparse point (a symbolic link, a
// junction, a mount point, ...).
func isLink(path string) (bool, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, err
	}
	attrs, err := windows.GetFileAttributes(p)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
		return false, errNotExist
	}
	if err != nil {
		return false, err
	}
	return attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0, nil
}

// systemLink trusts no link: Windows' own links (C:\Documents and
// Settings, junctions in the profile) are never on the way to the config
// folder.
func systemLink(string) bool { return false }

// hold opens the folder at path, not following a link, without letting
// anyone delete or rename it (or, so, any folder above it), checks that it
// is a folder, not a link, and is at path (no folder above it was a link
// when it was opened). It stays open until release is called.
func hold(path string) (release func(), err error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	// Read access (listing): a handle with attribute access only would not
	// take part in sharing, and the folder could be renamed or deleted.
	h, err := windows.CreateFile(p, windows.FILE_LIST_DIRECTORY|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		_ = windows.CloseHandle(h)
		return nil, err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		_ = windows.CloseHandle(h)
		return nil, errLink
	}
	if final, err := finalPath(h); err != nil || !strings.EqualFold(final, longPath(filepath.Clean(path))) {
		_ = windows.CloseHandle(h)
		return nil, errLink
	}
	return func() { _ = windows.CloseHandle(h) }, nil
}

// keep keeps the folders Guard opened open until Release.
func keep(releases []func()) {
	held.mu.Lock()
	held.releases = append(held.releases, releases...)
	held.mu.Unlock()
}

// longPath returns path with 8.3 short names spelled out, path itself if
// that fails.
func longPath(path string) string {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return path
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetLongPathName(p, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) > len(buf) {
		return path
	}
	return windows.UTF16ToString(buf[:n])
}

// volumeNameDOS asks GetFinalPathNameByHandle for a drive-letter path
// (VOLUME_NAME_DOS, with FILE_NAME_NORMALIZED: 0).
const volumeNameDOS = 0x0

// finalPath returns the path the open folder h really is at.
func finalPath(h windows.Handle) (string, error) {
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), volumeNameDOS)
	if err != nil {
		return "", err
	}
	if int(n) > len(buf) {
		return "", windows.ERROR_INSUFFICIENT_BUFFER
	}
	s := windows.UTF16ToString(buf[:n])
	if rest, ok := strings.CutPrefix(s, `\\?\UNC\`); ok {
		return `\\` + rest, nil
	}
	return strings.TrimPrefix(s, `\\?\`), nil
}

// Release closes the folders Guard keeps open: for tests, which delete
// them.
func Release() {
	held.mu.Lock()
	defer held.mu.Unlock()
	for _, release := range held.releases {
		release()
	}
	held.releases = nil
}
