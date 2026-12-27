package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"moraina/internal/configdir"
	"moraina/internal/fsutil"
	"moraina/internal/settings"
)

// The session: the open tabs, remembered by the saved scan each one can be
// reopened from (the file it was opened from, or the one it was autosaved
// to), so that the next start can reopen them (Snapshots.RestoreTabs). A
// tab with no such file (still scanning, stopped, autosave off) is left
// out: restoring never scans.

// sessionName is the session file in the config folder.
const sessionName = "session.json"

// sessionMu serializes writing the session file.
var sessionMu sync.Mutex

func sessionFile() (string, error) {
	dir, err := configdir.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, sessionName), nil
}

// sessionFiles returns the saved scans of the open tabs, in tab order.
func (s *DiskService) sessionFiles() []string {
	s.mu.Lock()
	list := make([]*openScan, 0, len(s.order))
	for _, g := range s.order {
		if t := s.scans[g]; t != nil {
			list = append(list, t)
		}
	}
	s.mu.Unlock()
	files := []string{}
	for _, t := range list {
		if f := s.ownFile(t.sc); f != "" {
			files = append(files, f)
		}
	}
	return files
}

// saveSession writes the open tabs' saved scans to the session file, if
// the settings say to restore them. Errors are ignored: the session is a
// convenience.
//
// Another Moraina may run on the same config folder (one as
// administrator): each keeps the other's tabs in the file. The file is
// read again under a lock, the tabs this process wrote before (or
// restored) are replaced by its tabs now, and the rest are kept.
func (s *DiskService) saveSession() {
	// A server build writes nothing to the config folder.
	if serverMode || !s.store().Get().Snapshots.RestoreTabs {
		return
	}
	path, err := sessionFile()
	if err != nil {
		return
	}
	// The tabs are read under sessionMu: two saves at once (a tab closed
	// while another's autosave finishes) then write in the order they
	// read, so the newer state is the one that stays.
	sessionMu.Lock()
	defer sessionMu.Unlock()
	now := s.sessionFiles()
	release := fsutil.Lock(path)
	defer release()
	files := mergeSession(readSession(path), s.sessionMine, now)
	data, err := json.Marshal(files)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
		if settings.WriteAtomic(path, data) == nil {
			s.sessionMine = now
		}
	}
}

// claimSession records files, read from the session file to be reopened,
// as this process's tabs: closing one removes it from the file.
func (s *DiskService) claimSession(files []string) {
	sessionMu.Lock()
	defer sessionMu.Unlock()
	for _, f := range files {
		if !slices.ContainsFunc(s.sessionMine, func(m string) bool { return sameRoot(m, f) }) {
			s.sessionMine = append(s.sessionMine, f)
		}
	}
}

// mergeSession returns the session file's list disk with the tabs this
// process had before replaced by those it has now: its tabs first, then
// the other processes'.
func mergeSession(disk, before, now []string) []string {
	out := slices.Clone(now)
	has := func(list []string, f string) bool {
		return slices.ContainsFunc(list, func(m string) bool { return sameRoot(m, f) })
	}
	for _, f := range disk {
		if !has(before, f) && !has(out, f) {
			out = append(out, f)
		}
	}
	return out
}

// readSession reads the list in the session file, nil if there is none.
func readSession(path string) []string {
	data, err := os.ReadFile(path) //nolint:gosec // our own file in the config dir
	if err != nil {
		return nil
	}
	var files []string
	if json.Unmarshal(data, &files) != nil {
		return nil
	}
	return files
}

// lastSession returns the saved scans of the tabs that were open when
// Moraina last quit, those that can still be read.
func lastSession() []string {
	path, err := sessionFile()
	if err != nil {
		return nil
	}
	sessionMu.Lock()
	files := readSession(path)
	sessionMu.Unlock()
	if files == nil {
		return nil
	}
	out := []string{}
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil && fi.Mode().IsRegular() {
			out = append(out, f)
		}
	}
	return out
}
