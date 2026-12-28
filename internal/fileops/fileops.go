// Package fileops acts on files for the user: it shows them in the system
// file manager, opens them with their default application, and moves them
// to the Recycle Bin / Trash. Nothing in it deletes a file permanently.
package fileops

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"moraina/internal/fsutil"
)

// Reveal shows path selected in the system file manager.
func Reveal(path string) error {
	if err := check("reveal", path); err != nil {
		return err
	}
	return reveal(path)
}

// Open opens path with its default application (a folder in the file manager).
func Open(path string) error {
	if err := check("open", path); err != nil {
		return err
	}
	return open(path)
}

// Kind is what a path is on disk, as a scan saw it.
type Kind uint8

const (
	// KindFile is a regular file (or anything that is neither a directory
	// nor a link).
	KindFile Kind = iota
	// KindDir is a directory.
	KindDir
	// KindLink is a symbolic link, junction or other name-surrogate reparse
	// point; it is never followed.
	KindLink
)

func (k Kind) String() string {
	switch k {
	case KindDir:
		return "folder"
	case KindLink:
		return "link"
	default:
		return "file"
	}
}

// Expect describes the item the caller wants to act on, as it was when it
// was scanned. Trash refuses if the path no longer matches it, so an item
// that was replaced since the scan is never moved.
type Expect struct {
	Kind Kind
	// Size and MTime (unix seconds) are compared for files only: a
	// directory's own times change whenever an entry in it does.
	Size  int64
	MTime int64
	// Longest is, for a folder, the length of the longest path in it as
	// the scan saw it (Windows refuses folders whose contents the Recycle
	// Bin cannot hold); 0 if unknown.
	Longest int
}

var (
	// ErrChanged is returned when the item on disk no longer matches the scan.
	ErrChanged = errors.New("changed since the scan — rescan first")
	// ErrProtected is returned for items inside a trash or system folder.
	ErrProtected = errors.New("items in the trash or in system folders cannot be moved to the trash")
)

const opTrash = "move to trash"

// CanTrash runs every check Trash makes before moving path, without moving
// it: path is absolute and exists, is not inside a trash or system folder,
// can be moved to the trash on its volume, and still matches want. A system
// or profile folder itself (CheckSystem) is refused too, and, in a process
// running as administrator (root), anything inside the operating system's
// folders (but the contents of Windows\Temp) or another user's profile.
func CanTrash(path string, want Expect) error {
	if err := check(opTrash, path); err != nil {
		return err
	}
	// Checked as given and as the file system sees it: through a link (a
	// junction to C:\, a symbolic link to /usr), an 8.3 short name in its
	// folders or a subst or network drive, path may be a system or trash
	// folder under another name.
	rules := currentElevatedRules()
	for _, p := range spellings(path) {
		if err := CheckSystem(p); err != nil {
			return err
		}
		if err := rules.check(p); err != nil {
			return &fs.PathError{Op: opTrash, Path: path, Err: err}
		}
		if part := protectedPart(p); part != "" {
			return &fs.PathError{Op: opTrash, Path: path, Err: fmt.Errorf("%w (%s)", ErrProtected, part)}
		}
	}
	if err := canTrash(path, want); err != nil {
		return err
	}
	if err := verify(path, want); err != nil {
		return &fs.PathError{Op: opTrash, Path: path, Err: err}
	}
	return nil
}

// Trash moves path to the Recycle Bin / Trash, from where the user can
// restore it, after the checks of CanTrash. It never falls back to deleting
// permanently. owner is the native window that owns any prompt the system
// shows (an HWND on Windows, ignored elsewhere); 0 for none.
func Trash(path string, want Expect, owner uintptr) error {
	if err := CanTrash(path, want); err != nil {
		return err
	}
	return trash(path, owner)
}

// spellings returns path as given and as the file system sees it
// (realPath), with a drive letter that stands for another place (a subst
// or network drive, fsutil.DriveAlias) replaced by that place, and, on
// macOS, a path on the data volume's mount point by its firmlinked name
// (firmlinkAlias: /System/Volumes/Data/Users/me is /Users/me), each once:
// rules about paths must hold for every name of an item.
func spellings(path string) []string {
	out := uniq(path, realPath(path))
	for _, p := range out {
		if a := firmlinkAlias(filepath.Clean(p)); a != "" && !slices.ContainsFunc(out, func(s string) bool {
			return sameName(filepath.Clean(s), a)
		}) {
			out = append(out, a)
		}
	}
	if a := fsutil.DriveAlias(filepath.Clean(path)); a != "" && !slices.ContainsFunc(out, func(s string) bool {
		return sameName(filepath.Clean(s), a)
	}) {
		out = append(out, a)
	}
	return out
}

// uniq returns a, and b if it is another name.
func uniq(a, b string) []string {
	if sameName(filepath.Clean(a), b) {
		return []string{a}
	}
	return []string{a, b}
}

// check rejects relative paths (the actions below must never depend on the
// working directory) and paths that no longer exist.
func check(op, path string) error {
	if !filepath.IsAbs(path) {
		return &fs.PathError{Op: op, Path: path, Err: fmt.Errorf("not an absolute path: %w", fs.ErrInvalid)}
	}
	if _, err := os.Lstat(path); err != nil {
		return &fs.PathError{Op: op, Path: path, Err: unwrapPathError(err)}
	}
	return nil
}

// verify compares what is at path now with want.
func verify(path string, want Expect) error {
	got, err := identify(path)
	if err != nil {
		return unwrapPathError(err)
	}
	if got.Kind == KindFile && want.Kind == KindFile && (got.Size != want.Size || got.MTime != want.MTime) {
		// What a folder listing says can lag behind the file (see
		// identifyFile); ask the file before calling it changed.
		if f, err := identifyFile(path); err == nil && f.Kind == KindFile {
			got = f
		}
	}
	switch {
	case got.Kind != want.Kind:
		return fmt.Errorf("%w (it was a %s and is now a %s)", ErrChanged, want.Kind, got.Kind)
	case want.Kind != KindFile:
		return nil
	case got.Size != want.Size:
		return fmt.Errorf("%w (its size changed)", ErrChanged)
	case got.MTime != want.MTime:
		return fmt.Errorf("%w (it was modified)", ErrChanged)
	}
	return nil
}

// protectedPart returns the trash or system folder path is in (or is), or "".
func protectedPart(path string) string {
	clean := filepath.Clean(path)
	for _, dir := range protectedDirs() {
		if dir != "" && within(clean, filepath.Clean(dir)) {
			return dir
		}
	}
	for part := range strings.SplitSeq(strings.TrimPrefix(clean, filepath.VolumeName(clean)), string(filepath.Separator)) {
		if part != "" && protectedName(part) {
			return part
		}
	}
	return ""
}

// within reports whether path is dir or inside it, ignoring case where the
// file system usually does.
func within(path, dir string) bool {
	if len(path) < len(dir) || !sameName(path[:len(dir)], dir) {
		return false
	}
	return len(path) == len(dir) || path[len(dir)] == filepath.Separator || strings.HasSuffix(dir, string(filepath.Separator))
}

// unwrapPathError strips the *fs.PathError from err, so the caller can wrap
// it with its own operation without repeating the path.
func unwrapPathError(err error) error {
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Err
	}
	return err
}
