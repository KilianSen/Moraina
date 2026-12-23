//go:build !windows && !darwin && !linux

package fileops

import (
	"errors"
	"io/fs"
)

func reveal(path string) error {
	return &fs.PathError{Op: "reveal", Path: path, Err: errors.ErrUnsupported}
}

func open(path string) error {
	return &fs.PathError{Op: "open", Path: path, Err: errors.ErrUnsupported}
}

func trash(path string) error {
	return &fs.PathError{Op: "move to trash", Path: path, Err: errors.ErrUnsupported}
}
