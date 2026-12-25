package main

import (
	"math"
	"runtime"
	"slices"
	"strconv"

	"moraina/internal/elevate"
)

// tabArgsBudget bounds the length, in characters, of the tab arguments
// passed to a relaunched Moraina: a Windows command line holds at most
// 32767, and the executable's path and the hand-over arguments need room
// too. Tabs past it are left out, the shown one last.
const tabArgsBudget = 24000

// maxLayout caps how many tabs SetTabLayout keeps.
const maxLayout = 256

// RescanElevatedTabs starts Moraina again as administrator to scan the
// folder of the scan of generation again, and quits this instance once the
// new one has started, like RescanElevated. The other tabs go along, in
// their order: each one that has a saved scan (opened from one, or
// autosaved) reopens from it, the others are scanned again, and empty tabs
// stay empty; the rescanned tab is shown.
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
	args, found := s.tabArgs(generation, true)
	if !found {
		return nil, errNoScan
	}
	return args, nil
}

// elevatedScanArgs is the command line that reopens the open tabs in an
// elevated instance and scans path in the tab shown if it is empty, else
// in a new tab after the others; that tab is shown.
func (s *DiskService) elevatedScanArgs(path string) []string {
	tabs, _, shownSlot := s.reopenTabs(0, false)
	scan := LaunchTab{Kind: tabScan, Path: path}
	shown := shownSlot
	if shown >= 0 && tabs[shown].Kind == tabNew {
		tabs[shown] = scan
	} else {
		tabs = append(tabs, scan)
		shown = len(tabs) - 1
	}
	return launchTabArgs(tabs, shown, tabArgsBudget)
}

// tabArgs is the command line that reopens the open tabs, in their order:
// each one that has a saved scan (opened from one, or autosaved) reopens
// from it, the others are scanned again, empty tabs stay empty. The tab of
// the scan of active is shown first, and scanned again if rescan is set;
// found reports whether it is open.
func (s *DiskService) tabArgs(active int, rescan bool) (args []string, found bool) {
	tabs, shown, _ := s.reopenTabs(active, rescan)
	return launchTabArgs(tabs, shown, tabArgsBudget), shown >= 0
}

// reopenTabs lists the tabs that reopen the open ones (see tabArgs). shown
// is the index of the tab of the scan of active, -1 if it is not open;
// shownSlot the index of the tab the frontend last said it shows, -1 if
// not known.
func (s *DiskService) reopenTabs(active int, rescan bool) (tabs []LaunchTab, shown, shownSlot int) {
	s.mu.Lock()
	slots, shownSlot := s.tabSlotsLocked()
	s.mu.Unlock()
	shown = -1
	for _, t := range slots {
		if t == nil {
			tabs = append(tabs, LaunchTab{Kind: tabNew})
			continue
		}
		sc := t.sc
		if sc.Generation == active {
			shown = len(tabs)
		}
		switch file := s.ownFile(sc); {
		case sc.Generation == active && rescan:
			tabs = append(tabs, LaunchTab{Kind: tabScan, Path: sc.Tree.RootPath})
		case file != "":
			tabs = append(tabs, LaunchTab{Kind: tabOpen, Path: file})
		default:
			tabs = append(tabs, LaunchTab{Kind: tabScan, Path: sc.Tree.RootPath})
		}
	}
	return tabs, shown, shownSlot
}

// tabSlotsLocked (s.mu held) lists the open scans in tab order, with nil
// for each empty tab, as the frontend last told (SetTabLayout); a scan
// that replaced another in its tab takes its place, and scans the layout
// does not list yet follow at the end. shown is the index of the tab the
// frontend shows, -1 if not known.
func (s *DiskService) tabSlotsLocked() (slots []*openScan, shown int) {
	shown = -1
	seen := map[int]bool{}
	for i, g := range s.layout {
		if g == 0 {
			if i == s.layoutActive {
				shown = len(slots)
			}
			slots = append(slots, nil)
			continue
		}
		g, err := s.resolveLocked(g, math.MaxInt)
		if err != nil || seen[g] {
			continue // closed meanwhile
		}
		seen[g] = true
		if i == s.layoutActive {
			shown = len(slots)
		}
		slots = append(slots, s.scans[g])
	}
	for _, g := range s.order {
		if t := s.scans[g]; t != nil && !seen[g] {
			seen[g] = true
			slots = append(slots, t)
		}
	}
	return slots, shown
}

// SetTabLayout tells every tab in order, by the generation of its scan, 0
// for an empty tab, and the index of the tab shown: an elevated or updated
// Moraina reopens the empty tabs too, where they were. Tabs whose scan is
// starting are left out.
func (s *DiskService) SetTabLayout(tabs []int, active int) {
	if len(tabs) > maxLayout {
		tabs = tabs[:maxLayout]
	}
	if active < 0 || active >= len(tabs) {
		active = -1
	}
	s.mu.Lock()
	s.layout = slices.Clone(tabs)
	s.layoutActive = active
	s.mu.Unlock()
}

// launchTabArgs is the command line that opens tabs (parseArgs), with
// --active naming the tab shown (-1 for none) if there are several. Empty
// tabs alone are not worth a command line: then it is empty. While the
// arguments are longer than budget characters, the last tab other than the
// shown one is left out.
func launchTabArgs(tabs []LaunchTab, shown, budget int) []string {
	if !slices.ContainsFunc(tabs, func(t LaunchTab) bool { return t.Kind != tabNew }) {
		return nil
	}
	tabs = slices.Clone(tabs)
	for len(tabs) > 1 && tabArgsLen(tabs) > budget {
		drop := len(tabs) - 1
		if drop == shown {
			drop--
		}
		tabs = slices.Delete(tabs, drop, drop+1)
		if drop < shown {
			shown--
		}
	}
	var args []string
	for _, t := range tabs {
		if t.Kind == tabNew {
			args = append(args, "--new-tab")
		} else {
			args = append(args, "--"+t.Kind, t.Path)
		}
	}
	if len(tabs) > 1 && shown >= 0 {
		args = append(args, "--active", strconv.Itoa(shown))
	}
	return args
}

// tabArgsLen is about the length of the command line launchTabArgs makes
// for tabs: each argument with its quotes and a space, and --active.
func tabArgsLen(tabs []LaunchTab) int {
	n := len(" --active 9999")
	for _, t := range tabs {
		if t.Kind == tabNew {
			n += len(" --new-tab")
		} else {
			// A Windows command line may escape each character of a path.
			n += len(" --") + len(t.Kind) + len(` ""`) + 2*len(t.Path)
		}
	}
	return n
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
