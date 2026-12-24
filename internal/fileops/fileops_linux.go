package fileops

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"diskvis/internal/appenv"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

// reveal asks the file manager over D-Bus to select the item (Nautilus,
// Dolphin, Nemo, Caja, Thunar and others implement FileManager1); without
// one it opens the containing folder.
func reveal(path string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := showItems(ctx, path); err == nil {
		return nil
	}
	return start("reveal", path, "xdg-open", filepath.Dir(path))
}

func showItems(ctx context.Context, path string) error {
	conn, err := dbus.ConnectSessionBus(dbus.WithContext(ctx))
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	uri := (&url.URL{Scheme: "file", Path: path}).String()
	return conn.Object("org.freedesktop.FileManager1", "/org/freedesktop/FileManager1").
		CallWithContext(ctx, "org.freedesktop.FileManager1.ShowItems", 0, []string{uri}, "").Err
}

func open(path string) error {
	return start("open", path, "xdg-open", path)
}

// start starts a command without waiting for it: xdg-open may stay around
// as long as the application it launched. It gets the session's
// environment, not the one an AppImage set up for DiskVis.
func start(op, path, name string, args ...string) error {
	cmd := exec.CommandContext(context.Background(), name, args...) //nolint:gosec // G204: a fixed program; the path is one argument, never parsed by a shell
	cmd.Env = appenv.ForChild()
	if err := cmd.Start(); err != nil {
		return &fs.PathError{Op: op, Path: path, Err: err}
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// refuseTmpfs refuses items on a tmpfs (tests turn it off for their
// temporary folders).
var refuseTmpfs = true

// canTrash refuses items on a file system that lives in memory (tmpfs,
// ramfs): their trash is on the same file system, emptied at restart, so
// they could not be restored afterwards. Otherwise trash finds a trash
// directory on the item's own filesystem or fails without touching it.
//
// The item is renamed within its folder's file system, so that is the one
// checked: statfs on the item itself would follow a symbolic link (failing
// on a dangling one, hanging on one into a dead network mount, refusing
// one into a tmpfs).
func canTrash(path string, _ Expect) error {
	if !refuseTmpfs {
		return nil
	}
	var st unix.Statfs_t
	if err := unix.Statfs(filepath.Dir(path), &st); err != nil {
		return &fs.PathError{Op: opTrash, Path: path, Err: err}
	}
	if st.Type == unix.TMPFS_MAGIC || uint32(st.Type) == unix.RAMFS_MAGIC {
		return &fs.PathError{Op: opTrash, Path: path, Err: errors.New(
			"it is on a file system in memory (tmpfs), which is emptied at restart, so it could not be restored from the trash; delete it in the file manager instead")}
	}
	return nil
}

// trash implements the freedesktop.org Trash specification, which the
// desktop environments' trash (and "Restore") use: the item is renamed into
// a trash directory on its own filesystem, next to a .trashinfo file that
// records where it came from. It is never copied, so nothing is deleted.
func trash(path string, _ uintptr) error {
	if err := trashItem(path, time.Now()); err != nil {
		return &fs.PathError{Op: "move to Trash", Path: path, Err: unwrapPathError(err)}
	}
	return nil
}

// trashItem moves path to the home trash if it is on the same filesystem,
// else to the trash at the top of path's filesystem.
func trashItem(path string, now time.Time) error {
	dev, err := devOfPath(path)
	if err != nil {
		return err
	}
	if home, err := homeTrash(); err == nil && makeHomeTrash(home) == nil {
		if hdev, err := devOfPath(home); err == nil && hdev == dev {
			err := moveToTrash(path, home, "", now)
			// EXDEV: a bind mount shares the device of the filesystem it
			// shows, but rename cannot cross it. Try the topdir trash.
			if !errors.Is(err, unix.EXDEV) {
				return err
			}
		}
	}
	dir, top, err := topdirTrash(path, dev)
	if err != nil {
		return err
	}
	return moveToTrash(path, dir, top, now)
}

// topdirTrash picks the trash directory at the top of path's filesystem.
// The recorded path is relative to top.
func topdirTrash(path string, dev uint64) (dir, top string, err error) {
	top, err = mountPoint(path, dev)
	if err != nil {
		return "", "", err
	}
	uid := strconv.Itoa(os.Getuid())
	// An administrator-created $topdir/.Trash is only trusted if it is a
	// real directory with the sticky bit set (others cannot remove our files).
	if fi, err := os.Lstat(filepath.Join(top, ".Trash")); err == nil && fi.IsDir() && fi.Mode()&fs.ModeSticky != 0 {
		dir := filepath.Join(top, ".Trash", uid)
		if err := makeTrashDir(dir); err == nil {
			return dir, top, nil
		}
	}
	dir = filepath.Join(top, ".Trash-"+uid)
	if err := makeTrashDir(dir); err != nil {
		return "", "", fmt.Errorf("no usable trash directory on this filesystem: %w", err)
	}
	return dir, top, nil
}

func homeTrash() (string, error) {
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" || !filepath.IsAbs(data) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		data = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(data, "Trash"), nil
}

// makeHomeTrash creates the home trash, and the data directory it lives
// in if needed (that one is the user's own and may be a symlink).
func makeHomeTrash(dir string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}
	return makeTrashDir(dir)
}

// makeTrashDir creates dir with its files and info subdirectories, or
// checks the ones that exist, so the files cannot be sent somewhere else
// or be removed by another user.
func makeTrashDir(dir string) error {
	for _, d := range []string{dir, filepath.Join(dir, "files"), filepath.Join(dir, "info")} {
		if err := ensureDir(d); err != nil {
			return err
		}
	}
	return nil
}

// ensureDir creates dir private to the user (0700), or checks that the
// existing one is a real directory (not a symlink), owned by the user and
// not writable by others. On a file system without POSIX modes (FAT,
// exFAT, NTFS mounted with umask=000, as shared and dual-boot drives often
// are) every folder looks writable by everyone and chmod does nothing: the
// owner is checked there, as the file managers (GIO) do.
func ensureDir(dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	var st unix.Stat_t
	if err := unix.Lstat(dir, &st); err != nil {
		return &fs.PathError{Op: "stat", Path: dir, Err: err}
	}
	switch {
	case st.Mode&unix.S_IFMT != unix.S_IFDIR:
		return fmt.Errorf("%s is not a directory", dir)
	case int(st.Uid) != os.Getuid():
		return fmt.Errorf("%s belongs to another user", dir)
	case st.Mode&0o022 != 0 && !ignoresModes(dir):
		return fmt.Errorf("%s is writable by other users", dir)
	}
	return nil
}

// File system magic numbers (statfs f_type) of file systems that may not
// keep POSIX modes. FUSE covers ntfs-3g and exfat-fuse (fuseblk), but also
// file systems that do keep them (sshfs): ignoresModes tries chmod first.
const (
	msdosMagic = 0x4d44     // vfat, msdos
	exfatMagic = 0x2011bab0 // exfat
	ntfsMagic  = 0x5346544e // ntfs (read-only legacy driver)
	ntfs3Magic = 0x7366746e // ntfs3
	fuseMagic  = 0x65735546 // FUSE, fuseblk
)

// modelessFS reports whether a file system of type t may not keep POSIX
// modes.
func modelessFS(t int64) bool {
	switch t {
	case msdosMagic, exfatMagic, ntfsMagic, ntfs3Magic, fuseMagic:
		return true
	}
	return false
}

// ignoresModes reports whether the user's directory dir is on a file
// system that cannot hold POSIX modes: one that may not keep them, where
// making dir private (chmod 0700) does not take. A test replaces it.
var ignoresModes = func(dir string) bool {
	var sfs unix.Statfs_t
	if err := unix.Statfs(dir, &sfs); err != nil || !modelessFS(int64(sfs.Type)) { //nolint:unconvert // Type is int32 on some architectures
		return false
	}
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer func() { _ = unix.Close(fd) }()
	_ = unix.Fchmod(fd, 0o700)
	var st unix.Stat_t
	return unix.Fstat(fd, &st) == nil && st.Mode&0o022 != 0
}

// devOfPath returns the device of path (not following a symbolic link). A
// test replaces it to fake mount points.
var devOfPath = devOf

func devOf(path string) (uint64, error) {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return 0, &fs.PathError{Op: "stat", Path: path, Err: err}
	}
	return st.Dev, nil
}

// mountPoint returns the top directory of the filesystem path is on.
func mountPoint(path string, dev uint64) (string, error) {
	dir := filepath.Dir(path)
	for {
		parent := filepath.Dir(dir)
		if parent == dir {
			return dir, nil
		}
		pdev, err := devOfPath(parent)
		if err != nil {
			return "", err
		}
		if pdev != dev {
			return dir, nil
		}
		dir = parent
	}
}

// moveToTrash reserves a name in dir by creating its .trashinfo file
// exclusively (so two programs trashing at once cannot collide), then
// moves path into dir/files under that name without replacing anything.
func moveToTrash(path, dir, relTo string, now time.Time) error {
	recorded := path
	if relTo != "" {
		rel, err := filepath.Rel(relTo, path)
		if err != nil {
			return err
		}
		recorded = rel
	}
	info := fmt.Sprintf("[Trash Info]\nPath=%s\nDeletionDate=%s\n",
		(&url.URL{Path: recorded}).EscapedPath(), now.Format("2006-01-02T15:04:05"))

	base := filepath.Base(path)
	for i := 1; i <= 1000; i++ {
		name := trashName(base, i)
		infoPath := filepath.Join(dir, "info", name+".trashinfo")
		dest := filepath.Join(dir, "files", name)
		f, err := os.OpenFile(infoPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, 0o600) //nolint:gosec // G304: the path is built from the trash directory and the item's name
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		_, werr := f.WriteString(info)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr == nil {
			werr = renameIntoTrash(path, dest)
		}
		if werr != nil {
			_ = os.Remove(infoPath)
			if errors.Is(werr, fs.ErrExist) {
				continue // a leftover without its info file: keep it, use another name
			}
			return werr
		}
		return nil
	}
	return errors.New("too many items with this name in the trash")
}

// maxName is the longest file name most Linux filesystems allow, in bytes.
const maxName = 255

// trashName is the name of the i-th attempt to store base in the trash. It
// is cut so that it and its .trashinfo name fit in maxName; the info file
// records the full original path, so the item is restored under its name.
func trashName(base string, i int) string {
	suffix := ""
	if i > 1 {
		suffix = "." + strconv.Itoa(i)
	}
	if limit := maxName - len(".trashinfo") - len(suffix); len(base) > limit {
		cut := limit
		for k := 0; k < utf8.UTFMax-1 && cut > 0 && !utf8.RuneStart(base[cut]); k++ {
			cut-- // do not split a UTF-8 sequence
		}
		base = base[:cut]
	}
	return base + suffix
}

// renameIntoTrash moves an item into a trash directory (renameNoReplace).
// A test replaces it to fake a bind mount (EXDEV).
var renameIntoTrash = renameNoReplace

// renameNoReplace renames src to dst, failing with an error matching
// fs.ErrExist if dst exists, atomically where the filesystem allows.
func renameNoReplace(src, dst string) error {
	err := unix.Renameat2(unix.AT_FDCWD, src, unix.AT_FDCWD, dst, unix.RENAME_NOREPLACE)
	if !errors.Is(err, unix.EINVAL) && !errors.Is(err, unix.ENOSYS) && !errors.Is(err, unix.EOPNOTSUPP) {
		return err // done, or a real failure (EEXIST matches fs.ErrExist)
	}
	// The filesystem does not support RENAME_NOREPLACE. A file (or symlink)
	// can be moved without replacing anything by linking it, which fails
	// if dst exists, and then unlinking the original.
	var st unix.Stat_t
	if err := unix.Lstat(src, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		err := unix.Link(src, dst)
		if err == nil {
			if err := unix.Unlink(src); err != nil {
				_ = unix.Unlink(dst)
				return err
			}
			return nil
		}
		if errors.Is(err, unix.EEXIST) || !errors.Is(err, unix.EPERM) && !errors.Is(err, unix.EOPNOTSUPP) {
			return err
		}
	}
	// A directory, or a filesystem without hard links: check, then rename.
	// Only this user writes to the trash directory (see ensureDir), so
	// nothing else should create dst in between.
	if _, err := os.Lstat(dst); err == nil {
		return fs.ErrExist
	}
	return os.Rename(src, dst)
}

// protectedDirs are never moved to the trash, nor anything inside them:
// the home trash where XDG_DATA_HOME puts it and where it usually is
// (~/.local/share/Trash, which the cleanup rules know).
func protectedDirs() []string {
	trash, _ := homeTrash()
	out := []string{trash}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		out = append(out, filepath.Join(home, ".local", "share", "Trash"))
	}
	return out
}

// protectedName reports whether a path component is a trash directory at
// the top of a filesystem ($topdir/.Trash or $topdir/.Trash-$uid).
func protectedName(name string) bool {
	return name == ".Trash" || strings.HasPrefix(name, ".Trash-")
}

func sameName(a, b string) bool { return a == b }
