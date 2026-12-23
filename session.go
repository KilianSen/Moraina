package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"diskvis/internal/configdir"
	"diskvis/internal/settings"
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
func (s *DiskService) saveSession() {
	if !s.store().Get().Snapshots.RestoreTabs {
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
	data, err := json.Marshal(s.sessionFiles())
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
		_ = settings.WriteAtomic(path, data)
	}
}

// lastSession returns the saved scans of the tabs that were open when
// DiskVis last quit, those that can still be read.
func lastSession() []string {
	path, err := sessionFile()
	if err != nil {
		return nil
	}
	sessionMu.Lock()
	data, err := os.ReadFile(path) //nolint:gosec // our own file in the config dir
	sessionMu.Unlock()
	if err != nil {
		return nil
	}
	var files []string
	if json.Unmarshal(data, &files) != nil {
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
