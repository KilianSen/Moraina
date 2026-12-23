package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"diskvis/internal/configdir"
	"diskvis/internal/elevate"
	"diskvis/internal/fileops"
	"diskvis/internal/scan"
	"diskvis/internal/snapshot"
)

// Which saved scans are trusted to name files on this computer, so that
// Reveal, Open and Move to trash may act on their paths. A scan made
// elsewhere, or a crafted file, must not be: its paths could name any file
// here.

// madeHere reports whether the snapshot with meta, read from file, was
// made by this installation on this computer. A snapshot records the
// installation's random ID (snapshot.InstallID); only one with this
// installation's ID is. Files from before that ID existed are trusted only
// if they name this computer's host and system, their root is not a
// network path, and they are autosaves or were listed among the recent
// scans before this version first ran (legacyTrusted); a file opened since
// is not, as anyone can write a host name into one.
func madeHere(meta *snapshot.Meta, file string) bool {
	if meta.OS != runtime.GOOS {
		return false
	}
	if meta.InstallID != "" {
		id := snapshot.InstallID()
		return id != "" && meta.InstallID == id
	}
	if !snapshot.IsLocal(meta.Host) || snapshot.IsUNC(meta.RootPath) || file == "" {
		return false
	}
	if dir, err := autosaveDir(); err == nil && sameRoot(filepath.Dir(file), dir) {
		return true
	}
	return legacyTrusted(file)
}

// legacyFile lists the saved scans that were among the recent scans when
// this version first ran: written by DiskVis before snapshots recorded an
// installation ID.
const legacyFile = "legacy-scans.json"

// legacyMu guards the legacy list.
var legacyMu sync.Mutex

// legacyTrusted reports whether file is in the legacy list, which is made
// from the recent scans the first time it is needed.
func legacyTrusted(file string) bool {
	return slices.ContainsFunc(legacyList(), func(p string) bool { return sameRoot(p, file) })
}

// legacyList returns the legacy list, creating it from the recent scans if
// there is none yet.
func legacyList() []string {
	legacyMu.Lock()
	defer legacyMu.Unlock()
	path, err := configdir.File(legacyFile)
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(path) //nolint:gosec // our own file in the config dir
	if err == nil {
		var list []string
		_ = json.Unmarshal(data, &list)
		return list
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	recentMu.Lock()
	list := readRecent()
	recentMu.Unlock()
	if list == nil {
		list = []string{}
	}
	data, _ = json.Marshal(list)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
		_ = os.WriteFile(path, data, 0o600)
	}
	return list
}

// originOf describes where a scan read from file with meta comes from.
func originOf(file string, meta *snapshot.Meta) *scan.Origin {
	return &scan.Origin{
		File: file, TakenAt: meta.TakenAt, Host: meta.Host, OS: meta.OS,
		Remote: !madeHere(meta, file), InstallID: meta.InstallID, Volume: meta.Volume,
	}
}

// checkSavedFolder makes the extra checks for moving a folder of a saved
// scan to the trash: the folder may have been replaced by another one with
// the same name since. It must still be on the volume it was on (when the
// snapshot recorded it), and most of its items must still be there under
// the same names. Live scans are kept up to date and need neither.
func checkSavedFolder(sc *scan.Scan, id uint32, path string) error {
	o := sc.Origin()
	if o == nil {
		return nil
	}
	if o.Volume != "" {
		if v, err := fileops.VolumeID(path); err != nil || v != o.Volume {
			return errors.New("it is no longer on the drive it was on when the scan was saved; rescan before moving it to the trash")
		}
	}
	recorded := sc.Tree.ChildNames(id)
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	fold := snapshot.FoldCase(runtime.GOOS)
	key := func(s string) string {
		if fold {
			return strings.ToLower(s)
		}
		return s
	}
	onDisk := make(map[string]bool, len(entries))
	for _, e := range entries {
		onDisk[key(e.Name())] = true
	}
	common := 0
	for _, n := range recorded {
		if onDisk[key(n)] {
			common++
		}
	}
	if larger := max(len(recorded), len(entries)); common*2 < larger {
		return fmt.Errorf("the folder no longer looks as it did when the scan was saved (%d of %d items match); "+
			"rescan before moving it to the trash", common, larger)
	}
	return nil
}

// The elevated instance learns from its command line which user launched
// it, and uses that user's config folder (settings, protected paths, saved
// scans). Only an elevated instance honours them: a normal one always is
// the launching user.
func init() {
	if !elevate.IsElevated() {
		return
	}
	user, dir := elevate.ParseHandoff(os.Args[1:])
	elevate.SetLaunchingUser(user)
	if dir != "" && filepath.IsAbs(dir) && os.Getenv(configdir.EnvOverride) == "" {
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() { //nolint:gosec // G703: the launching instance's own config folder, honoured only when elevated
			_ = os.Setenv(configdir.EnvOverride, dir)
		}
	}
}

// elevationHandoff are the arguments RescanElevated passes to the elevated
// instance about this user.
func elevationHandoff() []string {
	dir, _ := configdir.Dir()
	return elevate.HandoffArgs(dir)
}
