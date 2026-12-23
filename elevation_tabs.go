package main

import (
	"runtime"
	"strconv"

	"diskvis/internal/elevate"
)

// RescanElevatedTabs starts DiskVis again as administrator to scan the
// folder of the scan of generation again, and quits this instance once the
// new one has started, like RescanElevated. The other tabs go along, in
// their order: each one that has a saved scan (opened from one, or
// autosaved) reopens from it, the others are scanned again; the rescanned
// tab is shown.
func (s *DiskService) RescanElevatedTabs(generation int) error {
	args, err := s.elevatedTabArgs(generation)
	if err != nil {
		return err
	}
	return s.relaunchElevated(args)
}

// elevatedTabArgs is the command line that reopens the open tabs in an
// elevated instance, with the scan of generation scanned again.
func (s *DiskService) elevatedTabArgs(generation int) ([]string, error) {
	s.mu.Lock()
	list := make([]*openScan, 0, len(s.order))
	for _, g := range s.order {
		if t := s.scans[g]; t != nil {
			list = append(list, t)
		}
	}
	s.mu.Unlock()
	var args []string
	active := -1
	for i, t := range list {
		sc := t.sc
		switch file := s.ownFile(sc); {
		case sc.Generation == generation:
			active = i
			args = append(args, "--scan", sc.Tree.RootPath)
		case file != "":
			args = append(args, "--open", file)
		default:
			args = append(args, "--scan", sc.Tree.RootPath)
		}
	}
	if active < 0 {
		return nil, errNoScan
	}
	if len(list) > 1 {
		args = append(args, "--active", strconv.Itoa(active))
	}
	return args, nil
}

// startupTabs is Startup for a command line that gave several tabs.
func (s *DiskService) startupTabs() StartupInfo {
	return StartupInfo{
		Session:     []string{},
		Tabs:        s.startTabs,
		ActiveTab:   max(s.activeTab, 0),
		Elevated:    elevate.IsElevated(),
		Elevation:   elevate.Offered(),
		AdminUser:   elevate.AdminUser(),
		ForeignUser: elevate.ForeignUser(),
		Platform:    runtime.GOOS,
	}
}
