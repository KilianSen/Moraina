package fileops

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// realPath returns path with its folder resolved as the file system sees
// it: links (junctions, symbolic links) and 8.3 short names in the folders
// replaced by their targets and long names, "/" by "\". The item itself is
// not followed: a link is acted on as the link. It returns the cleaned
// path if that fails.
func realPath(path string) string {
	clean := filepath.Clean(path)
	dir, base := filepath.Dir(clean), filepath.Base(clean)
	if dir == clean {
		return clean
	}
	if final := finalPath(dir); final != "" {
		dir = final
	}
	p := filepath.Join(dir, base)
	if long := longName(p); long != "" {
		p = long
	}
	return p
}

// fileNameNormalized is FILE_NAME_NORMALIZED (0) for GetFinalPathNameByHandle,
// and VOLUME_NAME_DOS (0): a path with a drive letter.
const (
	fileNameNormalized = 0
	volumeNameDOS      = 0
)

// realTarget returns path resolved as the file system sees it, the item
// itself followed too (for protected paths: protecting a link protects
// what it points to); realPath if that fails.
func realTarget(path string) string {
	if final := finalPath(filepath.Clean(path)); final != "" {
		return final
	}
	return realPath(path)
}

// finalPath returns the folder dir resolved through links, "" on error.
func finalPath(dir string) string {
	name, err := windows.UTF16PtrFromString(longPath(dir))
	if err != nil {
		return ""
	}
	h, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return ""
	}
	defer func() { _ = windows.CloseHandle(h) }()
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), fileNameNormalized|volumeNameDOS)
	if err != nil || n == 0 || int(n) >= len(buf) {
		return ""
	}
	return stripLong(windows.UTF16ToString(buf[:n]))
}

// stripLong removes the \\?\ prefix longPath adds.
func stripLong(s string) string {
	switch {
	case strings.HasPrefix(s, `\\?\UNC\`):
		return `\\` + s[len(`\\?\UNC\`):]
	case strings.HasPrefix(s, `\\?\`):
		return s[len(`\\?\`):]
	}
	return s
}

// longName returns the long form of an existing path, "" on error.
func longName(p string) string {
	name, err := windows.UTF16PtrFromString(longPath(p))
	if err != nil {
		return ""
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetLongPathName(name, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) >= len(buf) {
		return ""
	}
	return stripLong(windows.UTF16ToString(buf[:n]))
}

// longForm returns path cleaned, with every 8.3 short name in it expanded
// to the long name (C:\Users\RUNNER~1 is C:\Users\runneradmin): the
// longest existing part is expanded, the rest kept as written. Links are
// not followed. Paths compared by name (the elevated rules) go through it,
// so a short spelling of a folder is the folder.
func longForm(path string) string {
	clean := filepath.Clean(path)
	if !strings.Contains(clean, "~") {
		return clean // no component can be a short name
	}
	for dir, rest := clean, ""; ; {
		if long := longName(dir); long != "" {
			return filepath.Join(long, rest)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return clean
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = parent
	}
}
