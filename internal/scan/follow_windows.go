package scan

import (
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// resolveDir returns the final path of the directory at path, with every
// symbolic link and junction resolved (filepath.EvalSymlinks leaves
// junctions alone), and its volume serial number and file index.
func resolveDir(path string) (string, fileID, error) {
	p, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return "", fileID{}, err
	}
	h, err := windows.CreateFile(p, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", fileID{}, err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return "", fileID{}, err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return "", fileID{}, errNotDir
	}
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0) // VOLUME_NAME_DOS
		if err != nil {
			return "", fileID{}, err
		}
		if int(n) < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]uint16, n+1)
	}
	final := windows.UTF16ToString(buf)
	switch {
	case strings.HasPrefix(final, `\\?\UNC\`):
		final = `\\` + final[len(`\\?\UNC\`):]
	case strings.HasPrefix(final, `\\?\`):
		final = final[len(`\\?\`):]
	}
	id := fileID{uint64(info.VolumeSerialNumber), uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)}
	return final, id, nil
}

// cloudDir reports whether the folder at path (links resolved) is a cloud
// placeholder whose listing is not on this disk, as listDir tells them.
func cloudDir(path string) bool {
	p, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return false
	}
	attrs, err := windows.GetFileAttributes(p)
	return err == nil && attrs&windows.FILE_ATTRIBUTE_RECALL_ON_OPEN != 0
}

// attrHidden are the attributes that make Explorer hide an entry.
const attrHidden = windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM

// stdHidden reports whether a directory entry is hidden or a system file.
func stdHidden(_ string, fi os.FileInfo) bool {
	if d, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok {
		return d.FileAttributes&attrHidden != 0
	}
	return false
}

// stdCloud is false: the portable lister leaves Windows placeholders to
// listDir.
func stdCloud(os.FileInfo) bool { return false }

// isDotHidden is false on Windows, where attributes alone hide files.
func isDotHidden(string) bool { return false }
