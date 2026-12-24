package fileops

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// ErrSystemFolder is returned for a system or profile folder itself (or a
// folder holding one): Moraina never moves those to the trash, whatever
// the settings say. What is inside them can be, unless it is protected too.
var ErrSystemFolder = errors.New("is a system or profile folder; Moraina never moves it to the trash")

// ErrInsideSystem is returned, in a Moraina running as administrator, for
// anything inside a folder of the operating system (Windows, Program
// Files…). Without administrator rights the folders' permissions refuse
// it; as administrator one confirmation would recycle, say, the Windows
// Installer cache, and Windows could no longer repair, patch or uninstall
// programs.
var ErrInsideSystem = errors.New("is a part of Windows or of an installed program; while Moraina runs as administrator " +
	"it never moves anything there to the trash. Use Disk Cleanup or the program's uninstaller instead")

// ErrOtherUser is returned, in a Moraina running as administrator (or
// root), for anything inside another user account's profile (home
// folder), Default, Public or All Users: without administrator rights the
// folders' permissions refuse it, and the files are not the user's to
// throw away (on Windows they would land in this user's Recycle Bin).
var ErrOtherUser = errors.New("belongs to another user account; Moraina never moves another user's files to the trash")

// elevatedRules are the extra rules of a Moraina running as administrator
// or root, where folder permissions no longer refuse. The zero value (a
// normal process) refuses nothing.
type elevatedRules struct {
	// system are folders of the operating system and installed programs:
	// they and everything inside them are refused (ErrInsideSystem)...
	system []string
	// ...except the contents of these folders inside them (Windows\Temp,
	// the classic cleanup target); the folders themselves stay refused.
	cleanable []string
	// profileParents are folders of user profiles (C:\Users, /home): in
	// each, every profile but own is another user's (ErrOtherUser).
	profileParents []string
	// own are the profile folders of the user Moraina acts for (the one
	// who launched the elevated instance, if known).
	own []string
	// others are other accounts' profile folders, wherever they are (from
	// Windows' profile list): they and their contents are refused.
	others []string
}

// normalized returns the rules with every folder in its long form
// (longForm), the form check compares paths in.
func (r elevatedRules) normalized() elevatedRules {
	long := func(dirs []string) []string {
		out := make([]string, 0, len(dirs))
		for _, d := range dirs {
			if d != "" && filepath.IsAbs(d) {
				out = append(out, longForm(d))
			}
		}
		return out
	}
	return elevatedRules{
		system:         long(r.system),
		cleanable:      long(r.cleanable),
		profileParents: long(r.profileParents),
		own:            long(r.own),
		others:         long(r.others),
	}
}

// check refuses path if the rules forbid moving it to the trash. path is
// compared in its long form, like the folders of normalized rules: an 8.3
// short name (C:\Users\RUNNER~1) is the folder it names, not another one.
func (r elevatedRules) check(path string) error {
	clean := longForm(path)
	if !r.isCleanable(clean) {
		for _, d := range r.system {
			if d == "" || !filepath.IsAbs(d) {
				continue
			}
			if d = filepath.Clean(d); within(clean, d) {
				return fmt.Errorf("it is in %s, which %w", d, ErrInsideSystem)
			}
		}
	}
	if p := r.otherProfile(clean); p != "" {
		return fmt.Errorf("it is in %s, which %w", p, ErrOtherUser)
	}
	return nil
}

// isCleanable reports whether clean lies strictly inside a cleanable folder.
func (r elevatedRules) isCleanable(clean string) bool {
	for _, d := range r.cleanable {
		if d == "" || !filepath.IsAbs(d) {
			continue
		}
		if d = filepath.Clean(d); within(clean, d) && !sameName(clean, d) {
			return true
		}
	}
	return false
}

// otherProfile returns the other user's profile folder clean is in (or
// is), "" if none.
func (r elevatedRules) otherProfile(clean string) string {
	isOwn := func(p string) bool {
		for _, o := range r.own {
			if o != "" && filepath.IsAbs(o) && sameName(p, filepath.Clean(o)) {
				return true
			}
		}
		return false
	}
	for _, parent := range r.profileParents {
		if parent == "" || !filepath.IsAbs(parent) {
			continue
		}
		parent = filepath.Clean(parent)
		if !within(clean, parent) || sameName(clean, parent) {
			continue
		}
		rest := strings.TrimLeft(clean[len(parent):], string(filepath.Separator))
		name, _, _ := strings.Cut(rest, string(filepath.Separator))
		if profile := filepath.Join(parent, name); !isOwn(profile) {
			return profile
		}
	}
	for _, o := range r.others {
		if o == "" || !filepath.IsAbs(o) {
			continue
		}
		if o = filepath.Clean(o); within(clean, o) && !isOwn(o) {
			return o
		}
	}
	return ""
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
