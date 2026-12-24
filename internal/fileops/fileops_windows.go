package fileops

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func reveal(path string) error {
	// A drive or share root ends in a backslash, which explorer's command
	// line would read as escaping the closing quote; let the shell select it.
	if strings.HasSuffix(path, `\`) {
		return revealRoot(path)
	}
	winDir, err := windows.GetWindowsDirectory()
	if err != nil {
		return err
	}
	exe := filepath.Join(winDir, "explorer.exe")
	// explorer parses its command line itself and does not understand Go's
	// argument quoting ("/select,C:\a b" in quotes). Paths cannot contain
	// quotes on Windows, so quoting just the path is safe.
	args := `/select,"` + path + `"`
	if windows.GetCurrentProcessToken().IsElevated() {
		// Through the desktop's Explorer, as open does: an explorer.exe
		// started with the administrator's token usually hands the window
		// to the user's shell anyway, but that is Explorer's choice.
		if err := shellExecuteAsUser(exe, args, windows.SW_SHOWNORMAL); err == nil {
			return nil
		}
	}
	cmd := exec.CommandContext(context.Background(), exe) //nolint:gosec // G204: a fixed system program, the path is passed below
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `"` + exe + `" ` + args}
	if err := cmd.Start(); err != nil {
		return &fs.PathError{Op: "reveal", Path: path, Err: err}
	}
	// explorer's exit code means nothing (it is 1 even on success), so only
	// reap the process.
	go func() { _ = cmd.Wait() }()
	return nil
}

var (
	shell32                       = windows.NewLazySystemDLL("shell32.dll")
	procSHParseDisplayName        = shell32.NewProc("SHParseDisplayName")
	procSHOpenFolderAndSelectItem = shell32.NewProc("SHOpenFolderAndSelectItems")
)

// revealRoot opens the parent of path (This PC for a drive, the server for
// a share) with path selected, through the shell instead of a command line.
func revealRoot(path string) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return withCOM(func() error {
		var pidl unsafe.Pointer
		hr, _, _ := procSHParseDisplayName.Call(uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&pidl)), 0, 0)
		if int32(hr) < 0 {
			return &fs.PathError{Op: "reveal", Path: path, Err: syscall.Errno(uint32(hr))}
		}
		defer windows.CoTaskMemFree(pidl) // allocated by the shell with the COM allocator
		// With no child items the PIDL itself is selected in its parent.
		hr, _, _ = procSHOpenFolderAndSelectItem.Call(uintptr(pidl), 0, 0, 0)
		if int32(hr) < 0 {
			return &fs.PathError{Op: "reveal", Path: path, Err: syscall.Errno(uint32(hr))}
		}
		return nil
	})
}

func open(path string) error {
	if windows.GetCurrentProcessToken().IsElevated() {
		return openAsUser(path)
	}
	file, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return withCOM(func() error {
		// A nil verb runs the default action, as a double-click in Explorer does.
		if err := windows.ShellExecute(0, nil, file, nil, nil, windows.SW_SHOWNORMAL); err != nil {
			return &fs.PathError{Op: "open", Path: path, Err: err}
		}
		return nil
	})
}

var procSHFileOperationW = shell32.NewProc("SHFileOperationW")

// shFileOpStruct is SHFILEOPSTRUCTW with the natural alignment of 64-bit
// Windows (the 32-bit header packs it to 1 byte, which Wails does not target).
type shFileOpStruct struct {
	hwnd                  uintptr
	wFunc                 uint32
	pFrom                 *uint16
	pTo                   *uint16
	fFlags                uint16
	fAnyOperationsAborted int32
	hNameMappings         uintptr
	lpszProgressTitle     *uint16
}

const (
	foDelete           = 0x0003
	fofSilent          = 0x0004 // no progress dialog
	fofNoConfirmation  = 0x0010 // the app asked already
	fofAllowUndo       = 0x0040 // recycle instead of delete
	fofNoErrorUI       = 0x0400 // errors are returned, not shown
	fofWantNukeWarning = 0x4000 // but do ask before deleting permanently
)

// trash uses SHFileOperationW, which recycles the way Explorer does.
// FOF_NOCONFIRMATION alone would make it delete permanently, without asking,
// whatever cannot be recycled (a network share, a drive without a Recycle
// Bin, a file too large for it); FOF_WANTNUKEWARNING makes Windows ask the
// user first in that case, and "No" is reported as cancelled.
// owner (the app's window) owns that prompt, so it cannot end up behind it.
func trash(path string, owner uintptr) error {
	from, err := windows.UTF16FromString(path)
	if err != nil {
		return err
	}
	from = append(from, 0) // pFrom is a list ended by an empty string
	op := shFileOpStruct{
		hwnd:   owner,
		wFunc:  foDelete,
		pFrom:  &from[0],
		fFlags: fofAllowUndo | fofNoConfirmation | fofSilent | fofNoErrorUI | fofWantNukeWarning,
	}
	err = withCOM(func() error {
		r, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(&op)))
		runtime.KeepAlive(from)
		if r != 0 {
			return shellError(uint32(r))
		}
		if op.fAnyOperationsAborted != 0 {
			return windows.ERROR_CANCELLED
		}
		return nil
	})
	if err == nil {
		if _, serr := os.Lstat(path); serr == nil {
			err = errors.New("it is still there after moving it to the Recycle Bin")
		}
	}
	if err != nil {
		return &fs.PathError{Op: "move to Recycle Bin", Path: path, Err: err}
	}
	return nil
}

// canTrash refuses what the Recycle Bin call would mishandle (see
// recyclable), on the drive of the path as given and on the volume the
// item really is on: through a junction or a mounted folder, C:\link\file
// can lie on a network share or a removable drive, which has no Recycle
// Bin.
func canTrash(path string, want Expect) error {
	if err := recyclable(path, want.Longest); err != nil {
		return &fs.PathError{Op: opTrash, Path: path, Err: err}
	}
	if rp := realPath(path); !sameName(filepath.Clean(path), rp) {
		if err := recyclableDrive(rp); err != nil {
			return &fs.PathError{Op: opTrash, Path: path, Err: fmt.Errorf("it is really at %s: %w", rp, err)}
		}
	}
	if err := recyclableVolume(path); err != nil {
		return &fs.PathError{Op: opTrash, Path: path, Err: err}
	}
	return nil
}

// recyclableVolume refuses path if the volume its folder lies on, mount
// points and junctions followed, is not a fixed drive.
func recyclableVolume(path string) error {
	dir, err := windows.UTF16PtrFromString(filepath.Dir(filepath.Clean(path)))
	if err != nil {
		return err
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	if err := windows.GetVolumePathName(dir, &buf[0], uint32(len(buf))); err != nil {
		return fmt.Errorf("cannot tell which drive it is on (%w): %w", err, errNotRecyclable)
	}
	if t := windows.GetDriveType(&buf[0]); t != windows.DRIVE_FIXED {
		return fmt.Errorf("it is on %s, not a local fixed drive (type %d): %w", windows.UTF16ToString(buf), t, errNotRecyclable)
	}
	return nil
}

// tagNameSurrogate marks the reparse tags of links (symbolic links,
// junctions), which are acted on as themselves.
const tagNameSurrogate = 0x20000000

// filetimeUnixEpoch is the Unix epoch in FILETIME units: 100 ns
// intervals from 1601 to 1970.
const filetimeUnixEpoch = 116444736000000000

// identify describes what is at path the way the scanner's lister does:
// a reparse point with a name-surrogate tag (symlink, junction) is a link,
// other reparse points (OneDrive placeholders, deduplicated files) are
// ordinary files and directories.
func identify(path string) (Expect, error) {
	p, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return Expect{}, err
	}
	var fd windows.Win32finddata
	h, err := windows.FindFirstFile(p, &fd)
	if err != nil {
		return Expect{}, &fs.PathError{Op: "stat", Path: path, Err: err}
	}
	_ = windows.FindClose(h)
	switch {
	case fd.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 && fd.Reserved0&tagNameSurrogate != 0:
		return Expect{Kind: KindLink}, nil
	case fd.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0:
		return Expect{Kind: KindDir}, nil
	}
	mtime := int64(fd.LastWriteTime.HighDateTime)<<32 | int64(fd.LastWriteTime.LowDateTime)
	return Expect{
		Kind:  KindFile,
		Size:  int64(fd.FileSizeHigh)<<32 | int64(fd.FileSizeLow),
		MTime: (mtime - filetimeUnixEpoch) / 10_000_000,
	}, nil
}

// identifyFile describes the file at path as its own record has it, not
// its folder's entry, which identify reads: NTFS updates the copy of the
// size and times in a folder entry only for the name a file was written
// through, and only when that handle closes. A file with several hard
// links, or one being written, differs there from what an MFT scan read.
// The file is opened for its attributes only, the link itself and not
// what it points to, which recalls no cloud placeholder.
func identifyFile(path string) (Expect, error) {
	p, err := windows.UTF16PtrFromString(longPath(path))
	if err != nil {
		return Expect{}, err
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return Expect{}, &fs.PathError{Op: "stat", Path: path, Err: err}
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return Expect{}, &fs.PathError{Op: "stat", Path: path, Err: err}
	}
	switch {
	case info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0:
		return Expect{Kind: KindDir}, nil
	case info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0:
		var tag struct{ attributes, tag uint32 } // FILE_ATTRIBUTE_TAG_INFO
		if err := windows.GetFileInformationByHandleEx(h, windows.FileAttributeTagInfo,
			(*byte)(unsafe.Pointer(&tag)), uint32(unsafe.Sizeof(tag))); err != nil {
			return Expect{}, &fs.PathError{Op: "stat", Path: path, Err: err}
		}
		if tag.tag&tagNameSurrogate != 0 {
			return Expect{Kind: KindLink}, nil
		}
	}
	mtime := int64(info.LastWriteTime.HighDateTime)<<32 | int64(info.LastWriteTime.LowDateTime)
	return Expect{
		Kind:  KindFile,
		Size:  int64(info.FileSizeHigh)<<32 | int64(info.FileSizeLow),
		MTime: (mtime - filetimeUnixEpoch) / 10_000_000,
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

// protectedDirs: Windows keeps its trash and system data in the folders
// protectedName recognizes, at the top of every drive.
func protectedDirs() []string { return nil }

// protectedName reports whether a path component is the Recycle Bin or a
// system folder.
func protectedName(name string) bool {
	return strings.EqualFold(name, "$Recycle.Bin") || strings.EqualFold(name, "System Volume Information")
}

// sameName compares names the way NTFS does by default: ignoring case.
func sameName(a, b string) bool { return strings.EqualFold(a, b) }

// shellError maps a result of SHFileOperation to an error. Besides Win32
// error codes it returns its own DE_* codes from before Win32 (0x71-0xB7).
func shellError(code uint32) error {
	switch code {
	case 0x75: // DE_OPCANCELLED
		return windows.ERROR_CANCELLED
	case 0x78: // DE_ACCESSDENIEDSRC
		return windows.ERROR_ACCESS_DENIED
	case 0x79, 0x81: // DE_PATHTOODEEP, DE_FILENAMETOOLONG
		return windows.ERROR_FILENAME_EXCED_RANGE
	case 0x7C: // DE_INVALIDFILES
		return windows.ERROR_FILE_NOT_FOUND
	case 0x402: // an unknown error, usually a path longer than MAX_PATH
		return fmt.Errorf("the shell failed (error 0x%X); the path may be too long", code)
	}
	if code >= 0x71 && code <= 0xB7 {
		return fmt.Errorf("the shell failed (error 0x%X)", code)
	}
	return syscall.Errno(code)
}

// errNotRecyclable is returned for items SHFileOperationW cannot reliably
// move to the Recycle Bin: in those cases it either deletes permanently while
// reporting success, or acts on a different item.
var errNotRecyclable = errors.New("cannot be moved to the Recycle Bin safely; delete it in Explorer instead")

// recyclable refuses paths that SHFileOperationW would mishandle:
//   - paths of MAX_PATH or more, or folders holding one (longest is the
//     longest path in a folder, as the scan saw it): it deletes them
//     permanently, with no prompt, and reports success;
//   - names ending in "." or " " (reachable only through \\?\ paths, which
//     the scanner uses): Win32 normalization strips them, so a sibling
//     without the dot or space would be recycled instead;
//   - anything not on a local fixed drive: network shares and most removable
//     drives have no Recycle Bin, so the item would be deleted permanently;
//   - a drive made with subst: it reports itself as fixed, but has no
//     Recycle Bin of its own.
func recyclable(path string, longest int) error {
	path = filepath.Clean(path) // "/" as "\"
	if len(path) >= windows.MAX_PATH {
		return fmt.Errorf("path is too long (%d characters): %w", len(path), errNotRecyclable)
	}
	if longest >= windows.MAX_PATH {
		return fmt.Errorf("it holds a path too long for the Recycle Bin (%d characters): %w", longest, errNotRecyclable)
	}
	for part := range strings.SplitSeq(strings.TrimPrefix(path, filepath.VolumeName(path)), `\`) {
		if strings.HasSuffix(part, ".") && part != "." && part != ".." || strings.HasSuffix(part, " ") {
			return fmt.Errorf("name %q ends in a dot or space: %w", part, errNotRecyclable)
		}
	}
	return recyclableDrive(path)
}

// recyclableDrive refuses path unless its drive letter is a local fixed
// drive that is not a subst drive.
func recyclableDrive(path string) error {
	vol := filepath.VolumeName(path)
	if len(vol) != 2 || vol[1] != ':' {
		return fmt.Errorf("not on a local drive: %w", errNotRecyclable)
	}
	root, err := windows.UTF16PtrFromString(vol + `\`)
	if err != nil {
		return err
	}
	if t := windows.GetDriveType(root); t != windows.DRIVE_FIXED {
		return fmt.Errorf("not on a local fixed drive (type %d): %w", t, errNotRecyclable)
	}
	if target := dosDevice(vol); substTarget(target) {
		return fmt.Errorf("%s is a drive made with subst (for %s), which has no Recycle Bin: %w", vol, strings.TrimPrefix(target, `\??\`), errNotRecyclable)
	}
	return nil
}

// dosDevice returns what the drive vol ("X:") stands for, "" if unknown.
func dosDevice(vol string) string {
	name, err := windows.UTF16PtrFromString(vol)
	if err != nil {
		return ""
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.QueryDosDevice(name, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

// substTarget reports whether a drive's device target is a folder, as subst
// makes it (\??\C:\folder), rather than a device (\Device\HarddiskVolume3).
func substTarget(target string) bool {
	return strings.HasPrefix(target, `\??\`)
}

// withCOM runs fn on a thread with COM initialized for a single-threaded
// apartment, which the shell functions require.
func withCOM(fn func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE)
	// S_FALSE: already initialized on this thread, which still needs a
	// matching uninitialize. Any other failure (a thread in another
	// apartment) leaves COM usable, so go ahead without it.
	if err == nil || errors.Is(err, syscall.Errno(windows.S_FALSE)) {
		defer windows.CoUninitialize()
	}
	return fn()
}
