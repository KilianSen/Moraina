package configdir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Guard prepares the config folder dir, and its subfolders subdirs, for a
// process running as administrator: dir is in the user's profile, where
// their programs (which do not run as administrator) could replace a
// folder with a link, so that the administrator's process writes and
// deletes where they could not. Guard refuses if a folder on the way from
// the user's home folder down (from the root of the volume for a folder
// elsewhere) is a link (a symbolic link, a junction or another reparse
// point) that is not the system's own (trustedLink: /var on macOS),
// creates the folders, and on Windows keeps them open so that they cannot
// be renamed or replaced while Moraina runs. If it fails, the folder must
// not be used.
func Guard(dir string, subdirs ...string) error {
	dir = filepath.Clean(dir)
	all := make([]string, 0, 1+len(subdirs))
	all = append(all, dir)
	for _, s := range subdirs {
		all = append(all, filepath.Join(dir, s))
	}
	for _, p := range all {
		if err := noLinks(p); err != nil {
			return err
		}
	}
	for _, p := range all {
		if err := os.MkdirAll(p, 0o700); err != nil {
			return err
		}
		if err := hold(p); err != nil {
			return fmt.Errorf("config folder %s: %w", p, err)
		}
	}
	return nil
}

// errLink refuses a folder that is a link.
var errLink = errors.New("a link where the config folder should be")

// errNotExist is isLink's error for a path that does not exist.
var errNotExist = os.ErrNotExist

// trustedLink reports whether the link at path is the system's own, one no
// user (no process without administrator rights) could have made or can
// replace: on macOS /var, /tmp and /etc lead to /private. Tests replace it.
var trustedLink = systemLink

// noLinks checks the existing components of path below the user's home
// folder (below the volume if path is elsewhere): none may be a link, but
// for the system's own (trustedLink).
func noLinks(path string) error {
	home, _ := os.UserHomeDir()
	start := filepath.VolumeName(path) + string(filepath.Separator)
	if home != "" && within(path, home) {
		start = filepath.Clean(home)
	}
	rel, err := filepath.Rel(start, path)
	if err != nil {
		return err
	}
	p := start
	for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
		if part == "." || part == "" {
			continue
		}
		p = filepath.Join(p, part)
		link, err := isLink(p)
		if errors.Is(err, os.ErrNotExist) {
			return nil // the rest is created by Guard
		}
		if err != nil {
			return err
		}
		if link && !trustedLink(p) {
			return fmt.Errorf("%s: %w", p, errLink)
		}
	}
	return nil
}

// within reports whether path is dir or below it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
