package main

import (
	"errors"
	"sync"
	"time"

	"diskvis/internal/fileops"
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

// errSuperseded is returned by a StartScan overtaken by a later one.
var errSuperseded = errors.New("another scan was started")

// StartScan starts scanning path and then cancels the scan it replaces. If
// path cannot be scanned, the running scan goes on. The path is checked
// without holding s.mu: on a dead network share that can take a minute,
// and every other call would wait for it.
func (s *DiskService) StartScan(path string) (ScanInfo, error) {
	s.mu.Lock()
	s.generation++
	gen := s.generation
	s.mu.Unlock()

	sc, err := scan.Start(path, gen, scan.Options{OneFileSystem: true})
	if err != nil {
		return ScanInfo{}, err
	}
	s.mu.Lock()
	if s.scan != nil && s.scan.Generation > gen {
		// A later StartScan finished first. (One that failed does not
		// count: this scan then still replaces the running one.)
		s.mu.Unlock()
		sc.Cancel()
		return ScanInfo{}, errSuperseded
	}
	old := s.scan
	s.scan = sc
	s.mu.Unlock()
	if old != nil {
		old.Cancel()
	}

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

// File actions: reveal, open, copy path and move to trash.

// TrashResult tells what happened to one of the items passed to Trash.
type TrashResult struct {
	ID    uint32 `json:"id"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// path returns the absolute path of a node of the current scan.
func (s *DiskService) path(id uint32) (string, error) {
	sc := s.current()
	if sc == nil {
		return "", errNoScan
	}
	if p := sc.Tree.Path(id); p != "" {
		return p, nil
	}
	return "", scan.ErrUnknownNode
}

// Reveal shows the node selected in Explorer, Finder or the file manager.
func (s *DiskService) Reveal(id uint32) error {
	p, err := s.path(id)
	if err != nil {
		return err
	}
	return fileops.Reveal(p)
}

// Open opens the node with its default application.
func (s *DiskService) Open(id uint32) error {
	p, err := s.path(id)
	if err != nil {
		return err
	}
	return fileops.Open(p)
}

// CopyPath puts the node's absolute path on the clipboard.
func (s *DiskService) CopyPath(id uint32) error {
	p, err := s.path(id)
	if err != nil {
		return err
	}
	if !application.Get().Clipboard.SetText(p) {
		return errors.New("could not copy to the clipboard")
	}
	return nil
}

// Trash moves the nodes to the Recycle Bin / Trash and removes them from
// the tree. Each item gets its own result; an item inside another one in
// the list shares that one's result. Refused while a scan is running.
func (s *DiskService) Trash(ids []uint32) []TrashResult {
	sc := s.current()
	results := make([]TrashResult, len(ids))
	fail := func(err error) []TrashResult {
		for i, id := range ids {
			results[i] = TrashResult{ID: id, Error: err.Error()}
		}
		return results
	}
	if sc == nil {
		return fail(errNoScan)
	}
	select {
	case <-sc.Done():
	default:
		return fail(scan.ErrScanning)
	}

	// The root is refused, so it covers nothing.
	set := make(map[uint32]bool, len(ids))
	for _, id := range ids {
		set[id] = id != sc.Tree.Root.ID
	}
	done := make(map[uint32]TrashResult, len(ids))
	covered := map[uint32]uint32{} // item -> the listed ancestor it goes with
	for _, id := range ids {
		for _, a := range sc.Tree.Ancestors(id) {
			if set[a] {
				covered[id] = a
				break
			}
		}
	}
	for i, id := range ids {
		if _, ok := covered[id]; ok {
			continue
		}
		r, ok := done[id]
		if !ok {
			r = TrashResult{ID: id, OK: true}
			if err := trashNode(sc, id); err != nil {
				r = TrashResult{ID: id, Error: err.Error()}
			}
			done[id] = r
		}
		results[i] = r
	}
	for i, id := range ids {
		if a, ok := covered[id]; ok {
			results[i] = done[a]
			results[i].ID = id
		}
	}
	return results
}

func trashNode(sc *scan.Scan, id uint32) error {
	it, ok := sc.Tree.Node(id)
	switch {
	case !ok:
		return scan.ErrUnknownNode
	case id == sc.Tree.Root.ID:
		return scan.ErrRemoveRoot
	case it.Mount:
		return errors.New("a mount point (another filesystem) cannot be moved to the trash")
	}
	if err := fileops.Trash(sc.Tree.Path(id)); err != nil {
		return err
	}
	return sc.Remove(id)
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
