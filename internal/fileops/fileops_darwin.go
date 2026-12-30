package fileops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

func reveal(path string) error {
	return run("reveal", path, "/usr/bin/open", "-R", path)
}

func open(path string) error {
	return run("open", path, "/usr/bin/open", path)
}

// trashScript asks Finder to move a file to the Trash, which keeps "Put
// Back" working. The path comes in as an argument, so it needs no escaping.
const trashScript = `on run argv
	set f to POSIX file (item 1 of argv)
	tell application "Finder" to delete f
end run`

// canTrash refuses what Finder would not move to a Trash: on a network
// volume (or any volume that is not local) or a read-only one, Finder
// offers to delete the item immediately instead, in a dialog that may sit
// behind Moraina. The root of a volume is refused too: Finder would eject
// it.
//
// The volume is the one of the item's folder: statfs on the item would
// follow a symbolic link. Only a folder can be a mount point, and for one
// its own volume is asked.
func canTrash(path string, _ Expect) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return &fs.PathError{Op: opTrash, Path: path, Err: err}
	}
	var st unix.Statfs_t
	if fi.IsDir() {
		if err := unix.Statfs(path, &st); err != nil {
			return &fs.PathError{Op: opTrash, Path: path, Err: err}
		}
		if mnt := unix.ByteSliceToString(st.Mntonname[:]); sameName(mnt, realPath(path)) || sameName(mnt, filepath.Clean(path)) {
			return &fs.PathError{Op: opTrash, Path: path, Err: errors.New(
				"it is the root of a volume; eject it in Finder instead")}
		}
	}
	if err := unix.Statfs(filepath.Dir(path), &st); err != nil {
		return &fs.PathError{Op: opTrash, Path: path, Err: err}
	}
	switch {
	case st.Flags&unix.MNT_LOCAL == 0:
		return &fs.PathError{Op: opTrash, Path: path, Err: errors.New(
			"it is not on a local volume, which has no Trash; delete it in Finder instead")}
	case st.Flags&unix.MNT_RDONLY != 0:
		return &fs.PathError{Op: opTrash, Path: path, Err: errors.New("the volume is read-only")}
	}
	return nil
}

// trash asks Finder to move the item, which keeps "Put Back" working
// (NSFileManager's trashItemAtURL does not record where an item came from).
//
// Finder is driven with Apple Events, which macOS lets Moraina send only
// after the user allowed it (Privacy & Security › Automation; the prompt
// shows the Info.plist's NSAppleEventsUsageDescription). If the user
// declined, or macOS cannot ask, the item goes to the Trash through
// NSFileManager instead: still in the Trash and recoverable by dragging
// it out, only without "Put Back".
//
// A symbolic link always goes through NSFileManager, which moves the link
// itself: Finder never answers an Apple Event to delete one (tested on
// macOS 27: links to files, folders and nothing all time out after two
// minutes, the link left in place).
func trash(path string, _ uintptr) error {
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		if err := fileManagerTrash(path); err != nil {
			return &fs.PathError{Op: "move to Trash", Path: path, Err: err}
		}
		return stillThere(path)
	}
	err := run("move to Trash", path, "/usr/bin/osascript", "-e", trashScript, path)
	if err != nil && finderRefused(err) {
		if ferr := fileManagerTrash(path); ferr != nil {
			return &fs.PathError{Op: "move to Trash", Path: path, Err: fmt.Errorf(
				"macOS did not let Moraina control Finder, and moving it to the Trash directly failed too (%w). "+
					"To let Finder do it, allow Moraina to control Finder in System Settings › Privacy & Security › Automation; "+
					"if Moraina is not listed there, run “tccutil reset AppleEvents com.kiliansen.moraina” in Terminal "+
					"so that macOS asks again", ferr)}
		}
		err = nil
	}
	if err != nil {
		return err
	}
	return stillThere(path)
}

// stillThere refuses to report success for an item that did not go.
func stillThere(path string) error {
	if _, err := os.Lstat(path); err == nil {
		return &fs.PathError{Op: "move to Trash", Path: path, Err: errors.New("it is still there after it was moved to the Trash")}
	}
	return nil
}

// finderRefused reports whether osascript failed because macOS did not
// allow Moraina to send Apple Events to Finder: errAEEventNotPermitted
// (-1743, the user declined or the app may not ask) or
// errAEEventWouldRequireUserConsent (-1744, consent is needed but cannot
// be asked for now).
func finderRefused(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "(-1743)") || strings.Contains(msg, "(-1744)")
}

// protectedDirs are never moved to the Trash, nor anything inside them.
func protectedDirs() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	return []string{filepath.Join(home, ".Trash")}
}

// protectedName reports whether a path component is a Trash or a system
// folder that macOS keeps at the top of volumes.
func protectedName(name string) bool {
	for _, p := range []string{".Trash", ".Trashes", ".Spotlight-V100", ".fseventsd", ".DocumentRevisions-V100"} {
		if strings.EqualFold(name, p) {
			return true
		}
	}
	return false
}

// sameName compares names the way APFS and HFS+ usually do: ignoring case.
func sameName(a, b string) bool { return strings.EqualFold(a, b) }

// run runs a command and turns a failure into an error carrying its output.
func run(op, path, name string, args ...string) error {
	cmd := exec.CommandContext(context.Background(), name, args...) //nolint:gosec // G204: fixed system programs; the path is one argument, never parsed by a shell
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			err = fmt.Errorf("%s: %w", msg, err)
		}
		return &fs.PathError{Op: op, Path: path, Err: err}
	}
	return nil
}
