package main

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"diskvis/internal/scan"
)

// Open scans: the window shows each scan in a tab of its own. A scan is
// known by its generation, which no other scan of this run shares, so node
// IDs (reused by every scan) never reach the wrong tree: every call about a
// scan's nodes names the generation they came from. Everything that
// belongs to one scan (live refresh, the comparison, the running search,
// the search for duplicates, the cached insights) lives in its openScan and
// goes away with it.

// maxScans caps the open scans. Memory is the real limit (a scan of a few
// million files takes hundreds of MB; the frontend shows each tab's share
// and warns), so the cap only stops runaway tab opening.
const maxScans = 16

// openScan is one open scan (a tab) and its state.
type openScan struct {
	sc *scan.Scan
	// ctx is cancelled when the scan is closed or replaced: work for it
	// (a search, finding duplicates) stops.
	ctx    context.Context
	cancel context.CancelFunc

	live     liveState
	search   searches
	dupes    duplicates
	insights insightCache
	cmp      comparison
	dmap     diskMapState
}

// comparison is an open scan's comparison with a baseline (snapshots.go).
type comparison struct {
	mu   sync.Mutex
	diff *scan.Diff
	info CompareInfo
}

func newOpenScan(sc *scan.Scan) *openScan {
	ctx, cancel := context.WithCancel(context.Background())
	return &openScan{sc: sc, ctx: ctx, cancel: cancel}
}

// closed reports whether the scan was closed or replaced.
func (t *openScan) closed() bool { return t.ctx.Err() != nil }

var (
	errNoScan = errors.New("no scan")
	// errStale is returned when the frontend acts on IDs of a scan that
	// was replaced by a newer one (a rescan).
	errStale = errors.New("the folder was rescanned since this item was shown; try again")
	// errClosed is returned for a scan whose tab was closed.
	errClosed = errors.New("this scan was closed")
	// errSuperseded is returned by a StartScan or OpenScan overtaken by a
	// later one for the same tab.
	errSuperseded = errors.New("another scan was started")
	// errTooManyScans refuses another tab.
	errTooManyScans = fmt.Errorf("at most %d scans can be open at once; close a tab first", maxScans)
)

// nextGeneration hands out the generation of a new scan.
func (s *DiskService) nextGeneration() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.generation++
	return s.generation
}

// canOpen fails if a new tab would exceed maxScans (replace 0) or the tab
// to replace is gone. Checked before the (possibly slow) start of a scan;
// install checks again.
func (s *DiskService) canOpen(replace int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if replace == 0 {
		if len(s.scans) >= maxScans {
			return errTooManyScans
		}
		return nil
	}
	_, err := s.resolveLocked(replace, s.generation+1)
	return err
}

// resolveLocked follows replace to the open scan that now stands in its
// tab: a tab rescanned twice in quick succession was replaced by the first
// rescan before the second one is installed. It fails if the tab was closed
// or already holds a scan newer than gen. Caller holds s.mu.
func (s *DiskService) resolveLocked(replace, gen int) (int, error) {
	for {
		if _, ok := s.scans[replace]; ok {
			return replace, nil
		}
		next, ok := s.replaced[replace]
		switch {
		case !ok || next == 0:
			return 0, errClosed
		case next > gen:
			return 0, errSuperseded
		}
		replace = next
	}
}

// install makes sc an open scan: in a new tab (replace 0) or instead of the
// scan of generation replace, which is closed. A scan whose tab meanwhile
// got a newer scan, or was closed, is refused (and cancelled).
func (s *DiskService) install(sc *scan.Scan, replace int) (*openScan, error) {
	t := newOpenScan(sc)
	s.mu.Lock()
	if s.scans == nil {
		s.scans = map[int]*openScan{}
		s.replaced = map[int]int{}
	}
	var old *openScan
	if replace != 0 {
		target, err := s.resolveLocked(replace, sc.Generation)
		if err != nil {
			s.mu.Unlock()
			sc.Cancel()
			t.cancel()
			return nil, err
		}
		old = s.scans[target]
		delete(s.scans, target)
		s.replaced[target] = sc.Generation
		if i := slices.Index(s.order, target); i >= 0 {
			s.order[i] = sc.Generation
		}
	} else if len(s.scans) >= maxScans {
		s.mu.Unlock()
		sc.Cancel()
		t.cancel()
		return nil, errTooManyScans
	}
	s.scans[sc.Generation] = t
	if old == nil {
		s.order = append(s.order, sc.Generation)
	}
	s.mu.Unlock()
	if old != nil {
		s.closeScan(old)
	}
	s.saveSession()
	return t, nil
}

// freeAfter is the size of a closed tree (in nodes) above which the memory
// it took is handed back to the system at once. Without that the Go runtime
// returns it over minutes; for 1M nodes debug.FreeOSMemory takes about 15 ms
// and drops the process's private bytes by about 110 MB.
const freeAfter = 250_000

// closeScan stops everything of a scan that was removed from s.scans.
func (s *DiskService) closeScan(t *openScan) {
	t.cancel()
	t.sc.Cancel()
	s.stopLive(t)
	t.cmp.mu.Lock()
	t.cmp.diff = nil
	t.cmp.mu.Unlock()
	// The disk map holds the extents of every file: hundreds of MB for a
	// system drive. (t.cancel stopped an analysis that still runs.)
	t.dmap.mu.Lock()
	t.dmap.m = nil
	t.dmap.mu.Unlock()
	if p := t.sc.Progress(); p.Files+p.Dirs >= freeAfter {
		sc := t.sc
		go func() {
			// Wait for the workers (a stalled folder may hold one) and the
			// calls in flight to let go of the tree.
			select {
			case <-sc.Idle():
			case <-time.After(5 * time.Second):
			}
			time.Sleep(time.Second)
			debug.FreeOSMemory()
		}()
	}
}

// CloseScan closes the scan of generation (its tab was closed): the scan
// stops, and so do its live refresh, comparison, search for duplicates and
// running search; its memory is freed.
func (s *DiskService) CloseScan(generation int) {
	s.mu.Lock()
	t := s.scans[generation]
	if t != nil {
		delete(s.scans, generation)
		s.replaced[generation] = 0
		s.order = slices.DeleteFunc(s.order, func(g int) bool { return g == generation })
	}
	s.mu.Unlock()
	if t != nil {
		s.closeScan(t)
		s.saveSession()
	}
}

// OpenScanInfo describes an open scan for the tab strip.
type OpenScanInfo struct {
	Generation int    `json:"generation"`
	RootPath   string `json:"rootPath"`
	// Memory estimates the memory the scan takes, in bytes.
	Memory int64 `json:"memory"`
	// Snapshot is set for a saved scan that was opened.
	Snapshot *scan.Origin `json:"snapshot,omitempty"`
}

// OpenScans lists the open scans in the order they were opened.
func (s *DiskService) OpenScans() []OpenScanInfo {
	s.mu.Lock()
	list := make([]*openScan, 0, len(s.order))
	for _, g := range s.order {
		if t := s.scans[g]; t != nil {
			list = append(list, t)
		}
	}
	s.mu.Unlock()
	out := make([]OpenScanInfo, 0, len(list))
	for _, t := range list {
		p := t.sc.Progress()
		out = append(out, OpenScanInfo{Generation: t.sc.Generation, RootPath: t.sc.Tree.RootPath, Memory: p.Memory, Snapshot: p.Snapshot})
	}
	return out
}

// allScans returns the open scans.
func (s *DiskService) allScans() []*openScan {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*openScan, 0, len(s.scans))
	for _, t := range s.scans {
		out = append(out, t)
	}
	return out
}

// tabFor returns the open scan of generation.
func (s *DiskService) tabFor(generation int) (*openScan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.scans[generation]; t != nil {
		return t, nil
	}
	next, ok := s.replaced[generation]
	switch {
	case !ok:
		return nil, errNoScan
	case next == 0:
		return nil, errClosed
	}
	return nil, errStale
}

// scanFor returns the scan of generation if it is open.
func (s *DiskService) scanFor(generation int) (*scan.Scan, error) {
	t, err := s.tabFor(generation)
	if err != nil {
		return nil, err
	}
	return t.sc, nil
}

// SetTabOrder tells the order of the tabs, by generation, for restoring
// them at the next start (session.go).
func (s *DiskService) SetTabOrder(generations []int) {
	s.mu.Lock()
	order := make([]int, 0, len(generations))
	for _, g := range generations {
		if s.scans[g] != nil && !slices.Contains(order, g) {
			order = append(order, g)
		}
	}
	// Scans the frontend does not know of yet keep their place at the end.
	for _, g := range s.order {
		if !slices.Contains(order, g) && s.scans[g] != nil {
			order = append(order, g)
		}
	}
	s.order = order
	s.mu.Unlock()
	s.saveSession()
}
