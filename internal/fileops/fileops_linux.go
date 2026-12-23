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
	"time"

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
// as long as the application it launched.
func start(op, path, name string, args ...string) error {
	cmd := exec.CommandContext(context.Background(), name, args...) //nolint:gosec // G204: a fixed program; the path is one argument, never parsed by a shell
	if err := cmd.Start(); err != nil {
		return &fs.PathError{Op: op, Path: path, Err: err}
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// trash implements the freedesktop.org Trash specification, which the
// desktop environments' trash (and "Restore") use: the item is renamed into
// a trash directory on its own filesystem, next to a .trashinfo file that
// records where it came from. It is never copied, so nothing is deleted.
func trash(path string) error {
	dir, relTo, err := trashDirFor(path)
	if err == nil {
		err = moveToTrash(path, dir, relTo, time.Now())
	}
	if err != nil {
		return &fs.PathError{Op: "move to Trash", Path: path, Err: unwrapPathError(err)}
	}
	return nil
}

// trashDirFor picks the trash directory for path: the home trash if path is
// on the same filesystem, else one at the top of path's filesystem. relTo is
// the directory the recorded path is relative to ("" for an absolute path,
// as the spec wants for the home trash).
func trashDirFor(path string) (dir, relTo string, err error) {
	dev, err := devOf(path)
	if err != nil {
		return "", "", err
	}
	home, err := homeTrash()
	if err != nil {
		return "", "", err
	}
	if err := makeTrashDir(home); err == nil {
		if hdev, err := devOf(home); err == nil && hdev == dev {
			return home, "", nil
		}
	}

	top, err := mountPoint(path, dev)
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

// makeTrashDir creates dir with its files and info subdirectories, private
// to the user, and checks that dir is not a symlink (which could send the
// files somewhere else).
func makeTrashDir(dir string) error {
	for _, d := range []string{filepath.Join(dir, "files"), filepath.Join(dir, "info")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	return nil
}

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
		pdev, err := devOf(parent)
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
// renames path into dir/files under that name.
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
		name := base
		if i > 1 {
			name = base + "." + strconv.Itoa(i)
		}
		infoPath := filepath.Join(dir, "info", name+".trashinfo")
		dest := filepath.Join(dir, "files", name)
		f, err := os.OpenFile(infoPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: the path is built from the trash directory and the item's name
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		if _, err := os.Lstat(dest); err == nil {
			// A leftover without its info file: keep it, use another name.
			_ = f.Close()
			_ = os.Remove(infoPath)
			continue
		}
		_, werr := f.WriteString(info)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr == nil {
			werr = os.Rename(path, dest)
		}
		if werr != nil {
			_ = os.Remove(infoPath)
			return werr
		}
		return nil
	}
	return errors.New("too many items with this name in the trash")
}
