package main

import (
	"errors"
	"sync"
	"time"

	"diskvis/internal/patterns"
	"diskvis/internal/scan"
	"diskvis/internal/volumes"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// EventProgress is emitted several times a second while a scan runs, and
// once more when it ends.
const EventProgress = "scan:progress"

// rowLimit caps how many children of one directory the tree view lists.
const rowLimit = 2000

// DiskService is the API the frontend calls.
type DiskService struct {
	mu         sync.Mutex
	scan       *scan.Scan
	generation int
}

// ScanInfo identifies a started scan. Node IDs belong to one generation.
type ScanInfo struct {
	Generation int    `json:"generation"`
	RootID     uint32 `json:"rootId"`
	RootPath   string `json:"rootPath"`
}

var errNoScan = errors.New("no scan")

// ServiceShutdown stops a running scan when the app quits.
//
//nolint:unparam // the signature is fixed by application.ServiceShutdown
func (s *DiskService) ServiceShutdown() error {
	if sc := s.current(); sc != nil {
		sc.Cancel()
	}
	return nil
}

func (s *DiskService) current() *scan.Scan {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scan
}

// Volumes lists the drives or mount points that can be scanned.
func (s *DiskService) Volumes() []volumes.Volume {
	return volumes.List()
}

// PickFolder shows a folder chooser and returns the chosen path, or "".
func (s *DiskService) PickFolder() (string, error) {
	return application.Get().Dialog.OpenFile().
		SetTitle("Choose a folder to scan").
		CanChooseFiles(false).
		CanChooseDirectories(true).
		CanCreateDirectories(false).
		PromptForSingleSelection()
}

// StartScan cancels any running scan and starts scanning path.
func (s *DiskService) StartScan(path string) (ScanInfo, error) {
	s.mu.Lock()
	if s.scan != nil {
		s.scan.Cancel()
	}
	s.generation++
	sc, err := scan.Start(path, s.generation, scan.Options{OneFileSystem: true})
	if err != nil {
		s.mu.Unlock()
		return ScanInfo{}, err
	}
	s.scan = sc
	s.mu.Unlock()

	go s.reportProgress(sc)
	return ScanInfo{Generation: sc.Generation, RootID: sc.Tree.Root.ID, RootPath: sc.Tree.RootPath}, nil
}

func (s *DiskService) reportProgress(sc *scan.Scan) {
	app := application.Get()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-sc.Done():
			app.Event.Emit(EventProgress, sc.Progress())
			return
		case <-tick.C:
			app.Event.Emit(EventProgress, sc.Progress())
		}
	}
}

// CancelScan stops the running scan, keeping what was read so far.
func (s *DiskService) CancelScan() {
	if sc := s.current(); sc != nil {
		sc.Cancel()
	}
}

// Progress returns the state of the current scan.
func (s *DiskService) Progress() (scan.Progress, error) {
	sc := s.current()
	if sc == nil {
		return scan.Progress{}, errNoScan
	}
	return sc.Progress(), nil
}

// Rows returns the visible rows of the tree view for the given expanded
// directories. mode is "size" or "alloc".
func (s *DiskService) Rows(expanded []uint32, mode string) ([]scan.Item, error) {
	sc := s.current()
	if sc == nil {
		return nil, errNoScan
	}
	set := make(map[uint32]bool, len(expanded))
	for _, id := range expanded {
		set[id] = true
	}
	return sc.Tree.Rows(set, scan.ParseMode(mode), rowLimit), nil
}

// Node returns one node.
func (s *DiskService) Node(id uint32) (scan.Item, error) {
	sc := s.current()
	if sc == nil {
		return scan.Item{}, errNoScan
	}
	it, ok := sc.Tree.Node(id)
	if !ok {
		return scan.Item{}, errors.New("unknown node")
	}
	return it, nil
}

// Path returns the absolute path of a node.
func (s *DiskService) Path(id uint32) string {
	if sc := s.current(); sc != nil {
		return sc.Tree.Path(id)
	}
	return ""
}

// Ancestors returns the IDs from the root down to the node's parent.
func (s *DiskService) Ancestors(id uint32) []uint32 {
	if sc := s.current(); sc != nil {
		return sc.Tree.Ancestors(id)
	}
	return nil
}

// Breadcrumbs returns the path from the scan root to id.
func (s *DiskService) Breadcrumbs(id uint32) []scan.Crumb {
	if sc := s.current(); sc != nil {
		return sc.Tree.Breadcrumbs(id)
	}
	return nil
}

// Treemap returns the treemap data for the subtree under id.
func (s *DiskService) Treemap(id uint32, mode string) (*scan.TMNode, error) {
	sc := s.current()
	if sc == nil {
		return nil, errNoScan
	}
	return sc.Tree.Treemap(id, scan.ParseMode(mode)), nil
}

// TopFiles returns the largest files under id.
func (s *DiskService) TopFiles(id uint32, limit int, mode string) ([]scan.FileItem, error) {
	sc := s.current()
	if sc == nil {
		return nil, errNoScan
	}
	return sc.Tree.TopFiles(id, min(max(limit, 1), 10000), scan.ParseMode(mode)), nil
}

// Extensions groups the files under id by extension.
func (s *DiskService) Extensions(id uint32, mode string) ([]scan.ExtStat, error) {
	sc := s.current()
	if sc == nil {
		return nil, errNoScan
	}
	return sc.Tree.Extensions(id, scan.ParseMode(mode)), nil
}

// Cleanup groups the cleanup-rule matches under id by rule, largest first.
func (s *DiskService) Cleanup(id uint32, mode string) ([]scan.CleanupGroup, error) {
	sc := s.current()
	if sc == nil {
		return nil, errNoScan
	}
	return sc.Tree.Cleanup(id, scan.ParseMode(mode), time.Now()), nil
}

// Rules lists the cleanup rules; Item.Tag t refers to Rules()[t-1].
func (s *DiskService) Rules() []patterns.Rule {
	return patterns.Default().Rules()
}
