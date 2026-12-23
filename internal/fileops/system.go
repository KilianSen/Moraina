package fileops

import (
	"errors"
	"fmt"
	"path/filepath"
)

// ErrSystemFolder is returned for a system or profile folder itself (or a
// folder holding one): DiskVis never moves those to the trash, whatever
// the settings say. What is inside them can be, unless it is protected too.
var ErrSystemFolder = errors.New("is a system or profile folder; DiskVis never moves it to the trash")

// CheckSystem refuses path if it is a built-in protected location: the
// root of a drive or file system, a system folder (Windows, Program Files,
// /usr, /System…), the folder of user profiles or any profile in it, or
// one of the current user's known folders (home, Desktop, Documents,
// Downloads, AppData…) — or if it contains one of them.
func CheckSystem(path string) error {
	clean := filepath.Clean(path)
	if filepath.Dir(clean) == clean {
		return fmt.Errorf("%s %w", clean, ErrSystemFolder)
	}
	for _, d := range systemFolders() {
		if d == "" || !filepath.IsAbs(d) {
			continue
		}
		d = filepath.Clean(d)
		switch {
		case sameName(clean, d):
			return fmt.Errorf("%s %w", clean, ErrSystemFolder)
		case within(d, clean):
			return fmt.Errorf("it contains %s, which %w", d, ErrSystemFolder)
		}
	}
	// Every profile (other users', Public, Default) is protected as itself.
	for _, d := range profileParents() {
		if d != "" && filepath.IsAbs(d) && sameName(filepath.Dir(clean), filepath.Clean(d)) {
			return fmt.Errorf("%s %w", clean, ErrSystemFolder)
		}
	}
	return nil
}
