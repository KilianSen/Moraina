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

func canTrash(path string, _ Expect) error {
	return &fs.PathError{Op: opTrash, Path: path, Err: errors.ErrUnsupported}
}

func trash(path string, _ uintptr) error {
	return &fs.PathError{Op: opTrash, Path: path, Err: errors.ErrUnsupported}
}

func protectedDirs() []string   { return nil }
func protectedName(string) bool { return false }
func sameName(a, b string) bool { return a == b }

func systemFolders() []string  { return nil }
func profileParents() []string { return nil }

func currentElevatedRules() elevatedRules { return elevatedRules{} }

// VolumeID is not supported here.
func VolumeID(string) (string, error) { return "", errors.ErrUnsupported }
