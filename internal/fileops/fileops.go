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

// Trash moves path to the Recycle Bin / Trash, from where the user can
// restore it. It never falls back to deleting permanently.
func Trash(path string) error {
	if err := check("move to trash", path); err != nil {
		return err
	}
	return trash(path)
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

// unwrapPathError strips the *fs.PathError from err, so the caller can wrap
// it with its own operation without repeating the path.
func unwrapPathError(err error) error {
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Err
	}
	return err
}
