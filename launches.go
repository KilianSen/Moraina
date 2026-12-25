package main

import (
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// launchQueue holds the tabs asked for before the frontend has loaded: a
// saved scan Finder opens with Moraina (macOS delivers it as an event, not
// on the command line, and at a cold start before the window has loaded)
// or a second launch's folder. An EventLaunch emitted then would be lost;
// Startup takes them instead.
type launchQueue struct {
	mu      sync.Mutex
	loaded  bool
	pending []LaunchTab
}

// hold queues t if the frontend has not loaded yet, and reports whether it
// did; if not, the caller emits it. A nil queue holds nothing.
func (q *launchQueue) hold(t LaunchTab) bool {
	if q == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.loaded {
		return false
	}
	q.pending = append(q.pending, t)
	return true
}

// take marks the frontend loaded and returns what was queued.
func (q *launchQueue) take() []LaunchTab {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.loaded = true
	p := q.pending
	q.pending = nil
	return p
}

// launchRequests are the folders to scan and saved scans to open that a
// command line asks for, one request each, in order.
func launchRequests(l launchArgs) []LaunchRequest {
	var reqs []LaunchRequest
	for _, t := range l.tabs {
		if r, ok := launchRequest(t); ok {
			reqs = append(reqs, r)
		}
	}
	return reqs
}

// launchRequest is the EventLaunch for a tab; ok is false for an empty one.
func launchRequest(t LaunchTab) (LaunchRequest, bool) {
	switch t.Kind {
	case tabScan:
		return LaunchRequest{ScanPath: t.Path}, true
	case tabOpen:
		return LaunchRequest{OpenPath: t.Path}, true
	}
	return LaunchRequest{}, false
}

// launchTab is the tab for an EventLaunch.
func launchTab(r LaunchRequest) LaunchTab {
	if r.OpenPath != "" {
		return LaunchTab{Kind: tabOpen, Path: r.OpenPath}
	}
	return LaunchTab{Kind: tabScan, Path: r.ScanPath}
}

// deliver shows r in the window: at once if the frontend has loaded, else
// with the tabs it opens at start (Startup).
func (s *IntegrationService) deliver(r LaunchRequest) {
	if !s.launches.hold(launchTab(r)) {
		s.emitLaunch(r)
	}
}

// openedWithFile handles the OS asking Moraina to open a file: on macOS,
// Finder opening a saved scan with it (a double-click, "Open With", a drop
// on the Dock icon), also while Moraina runs. Windows and Linux pass the
// file on the command line instead (parseArgs, secondInstance).
func (s *IntegrationService) openedWithFile(path string) {
	if path == "" {
		return
	}
	reqs := launchRequests(parseArgs([]string{"--", path}))
	if len(reqs) == 0 {
		return
	}
	s.showWindow()
	for _, r := range reqs {
		s.deliver(r)
	}
}

// onOpenedWithFile is the handler for Wails' ApplicationOpenedWithFile.
func (s *IntegrationService) onOpenedWithFile(e *application.ApplicationEvent) {
	s.openedWithFile(e.Context().Filename())
}

// addLaunched adds the tabs asked for before the frontend loaded (see
// launchQueue) after the command line's, and shows the first of them.
func (s *DiskService) addLaunched(extra []LaunchTab) {
	if len(extra) == 0 {
		return
	}
	tabs := append(append([]LaunchTab{}, s.startTabs...), extra...)
	s.startTabs = tabs
	if len(tabs) > 1 {
		s.activeTab = len(tabs) - len(extra)
		return
	}
	switch t := tabs[0]; t.Kind {
	case tabOpen:
		s.openPath = t.Path
	case tabScan:
		s.startPath = t.Path
	}
}
