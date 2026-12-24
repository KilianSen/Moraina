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

// ErrInsideSystem is returned, in a DiskVis running as administrator, for
// anything inside a folder of the operating system (Windows, Program
// Files…). Without administrator rights the folders' permissions refuse
// it; as administrator one confirmation would recycle, say, the Windows
// Installer cache, and Windows could no longer repair, patch or uninstall
// programs.
var ErrInsideSystem = errors.New("is a part of Windows or of an installed program; while DiskVis runs as administrator " +
	"it never moves anything there to the trash. Use Disk Cleanup or the program's uninstaller instead")

// checkSystemContents refuses path if it lies in one of dirs, or is one.
func checkSystemContents(path string, dirs []string) error {
	clean := filepath.Clean(path)
	for _, d := range dirs {
		if d == "" || !filepath.IsAbs(d) {
			continue
		}
		if d = filepath.Clean(d); within(clean, d) {
			return fmt.Errorf("it is in %s, which %w", d, ErrInsideSystem)
		}
	}
	return nil
}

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
