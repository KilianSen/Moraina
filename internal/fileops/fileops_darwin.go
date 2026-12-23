package fileops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strings"
)

func reveal(path string) error {
	return run("reveal", path, "open", "-R", path)
}

func open(path string) error {
	return run("open", path, "open", path)
}

// trashScript asks Finder to move a file to the Trash, which keeps "Put
// Back" working. The path comes in as an argument, so it needs no escaping.
const trashScript = `on run argv
	set f to POSIX file (item 1 of argv)
	tell application "Finder" to delete f
end run`

func trash(path string) error {
	// Finder may resolve a symlink and trash its target instead; refuse
	// rather than risk that.
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		return &fs.PathError{Op: "move to Trash", Path: path, Err: errors.New("symbolic links cannot be moved to the Trash from DiskVis")}
	}
	err := run("move to Trash", path, "osascript", "-e", trashScript, path)
	if err != nil && strings.Contains(err.Error(), "-1743") {
		return &fs.PathError{Op: "move to Trash", Path: path, Err: errors.New(
			"DiskVis is not allowed to control Finder; allow it in System Settings › Privacy & Security › Automation")}
	}
	return err
}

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
