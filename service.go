package main

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"

	"diskvis/internal/fileops"
	"diskvis/internal/patterns"
	"diskvis/internal/scan"
	"diskvis/internal/settings"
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
	// startPath is the folder to scan at startup (the command line's).
	startPath string
	// openPath is the saved scan to open at startup (the command line's).
	openPath string
	// snap holds saved scans and the comparison (snapshots.go).
	snap snapshots

	// The settings (settings_service.go).
	prefs     *settings.Store
	prefsOnce sync.Once
	rules     ruleCache

	// live keeps the finished scan up to date (live.go).
	live liveState

	// insights caches the cleanup heuristics (insights.go).
	insights insightCache

	// dupes holds the search for duplicate files (dupes.go).
	dupes duplicates
}

// ScanInfo identifies a started scan. Node IDs belong to one generation.
type ScanInfo struct {
	Generation int    `json:"generation"`
	RootID     uint32 `json:"rootId"`
	RootPath   string `json:"rootPath"`
	// Snapshot is set for a saved scan that was opened (OpenScan).
	Snapshot *scan.Origin `json:"snapshot,omitempty"`
}

var errNoScan = errors.New("no scan")

// ServiceShutdown stops a running scan when the app quits.
//
//nolint:unparam // the signature is fixed by application.ServiceShutdown
func (s *DiskService) ServiceShutdown() error {
	if sc := s.current(); sc != nil {
		sc.Cancel()
	}
	s.CancelDuplicates()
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

	sc, err := scan.Start(path, gen, s.scanOptions())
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
	s.scanStarted(sc)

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
			s.scanFinished(sc)
			s.startLive(sc)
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

// File actions: reveal, open, copy path and move to trash. They take the
// generation of the scan the IDs came from: IDs are reused by every scan,
// so an ID from an older one would name a different item.

// errStale is returned when the frontend acts on IDs of an older scan.
var errStale = errors.New("the folder was rescanned since this item was shown; try again")

// scanFor returns the current scan if it is the given generation.
func (s *DiskService) scanFor(generation int) (*scan.Scan, error) {
	sc := s.current()
	switch {
	case sc == nil:
		return nil, errNoScan
	case sc.Generation != generation:
		return nil, errStale
	}
	return sc, nil
}

// path returns the absolute path of a node of the given scan generation.
func (s *DiskService) path(generation int, id uint32) (string, error) {
	sc, err := s.scanFor(generation)
	if err != nil {
		return "", err
	}
	if p := sc.Tree.Path(id); p != "" {
		return p, nil
	}
	return "", scan.ErrUnknownNode
}

// Reveal shows the node selected in Explorer, Finder or the file manager.
func (s *DiskService) Reveal(generation int, id uint32) error {
	p, err := s.localPath(generation, id)
	if err != nil {
		return err
	}
	return fileops.Reveal(p)
}

// Open opens the node with its default application.
func (s *DiskService) Open(generation int, id uint32) error {
	p, err := s.localPath(generation, id)
	if err != nil {
		return err
	}
	return fileops.Open(p)
}

// CopyPath puts the node's absolute path on the clipboard.
func (s *DiskService) CopyPath(generation int, id uint32) error {
	p, err := s.path(generation, id)
	if err != nil {
		return err
	}
	if !application.Get().Clipboard.SetText(p) {
		return errors.New("could not copy to the clipboard")
	}
	return nil
}

// TrashCandidate describes an item the user is asked to confirm moving to
// the trash.
type TrashCandidate struct {
	Item scan.Item `json:"item"`
	Path string    `json:"path"`
	// Unscanned: the scan was stopped before all of the item was read, so
	// its size and file count are too small.
	Unscanned bool `json:"unscanned"`
	// Unreadable: some folders in it could not be read, so its size and
	// file count may be too small.
	Unreadable bool `json:"unreadable"`
	// Refused says why the item cannot be moved to the trash; "" if it can.
	Refused string `json:"refused,omitempty"`
	// Snapshot is when the saved scan the item comes from was made (unix
	// ms), 0 for a live scan: the folder may have changed since.
	Snapshot int64 `json:"snapshot,omitempty"`
}

// PrepareTrash describes the nodes for the confirmation dialog, with
// everything Trash would check now. Refused while a scan is running.
func (s *DiskService) PrepareTrash(generation int, ids []uint32) ([]TrashCandidate, error) {
	sc, err := s.scanFor(generation)
	if err != nil {
		return nil, err
	}
	if !idle(sc) {
		return nil, scan.ErrScanning
	}
	out := make([]TrashCandidate, 0, len(ids))
	allCopies := s.allCopies(sc, ids)
	for _, id := range ids {
		it, ok := sc.Tree.Node(id)
		if !ok {
			return nil, scan.ErrUnknownNode
		}
		c := TrashCandidate{Item: it, Path: sc.Tree.Path(id), Snapshot: takenAtOf(sc)}
		info, _ := sc.Tree.Subtree(id)
		c.Unscanned, c.Unreadable = info.Unscanned, info.Unreadable
		if err := s.checkProtected(c.Path); err != nil {
			c.Refused = err.Error()
		} else if allCopies[id] {
			c.Refused = allCopiesRefusal
		} else if err := canTrashNode(sc, id); err != nil {
			c.Refused = err.Error()
		}
		out = append(out, c)
	}
	return out, nil
}

// Contents returns what "empty this folder" moves to the trash: the
// children of each directory in ids, and files as themselves. The frontend
// passes the result to PrepareTrash for rules whose folder must stay
// (temp folders, the Recycle Bin), so every child still gets the usual
// checks and confirmation.
func (s *DiskService) Contents(generation int, ids []uint32) ([]uint32, error) {
	sc, err := s.scanFor(generation)
	if err != nil {
		return nil, err
	}
	out, ok := sc.Tree.Contents(ids)
	if !ok {
		return nil, scan.ErrUnknownNode
	}
	return out, nil
}

// TrashResult tells what happened to one of the items passed to Trash.
type TrashResult struct {
	ID    uint32 `json:"id"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// idle reports whether all of the scan's workers have returned. After a
// cancel Done is closed at once, but a worker stuck in a slow directory may
// still add to the tree; nothing may be removed until it has returned.
func idle(sc *scan.Scan) bool {
	select {
	case <-sc.Idle():
		return true
	default:
		return false
	}
}

// Trash moves the nodes to the Recycle Bin / Trash and removes them from
// the tree. Each item gets its own result; an item inside another one in
// the list shares that one's result. Refused while a scan is running or
// stopping, and for IDs of another scan generation.
func (s *DiskService) Trash(generation int, ids []uint32) []TrashResult {
	results := make([]TrashResult, len(ids))
	fail := func(err error) []TrashResult {
		for i, id := range ids {
			results[i] = TrashResult{ID: id, Error: err.Error()}
		}
		return results
	}
	sc, err := s.scanFor(generation)
	if err != nil {
		return fail(err)
	}
	if !idle(sc) {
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
	owner := ownerWindow()
	allCopies := s.allCopies(sc, ids)
	for i, id := range ids {
		if _, ok := covered[id]; ok {
			continue
		}
		r, ok := done[id]
		if !ok {
			r = TrashResult{ID: id, OK: true}
			if err := s.checkProtected(sc.Tree.Path(id)); err != nil {
				r = TrashResult{ID: id, Error: err.Error()}
			} else if allCopies[id] {
				r = TrashResult{ID: id, Error: allCopiesRefusal}
			} else if err := trashNode(sc, id, owner); err != nil {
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

// expect describes a node the way fileops checks it against the disk.
func expect(it scan.Item) fileops.Expect {
	switch {
	case it.Link:
		return fileops.Expect{Kind: fileops.KindLink}
	case it.IsDir:
		return fileops.Expect{Kind: fileops.KindDir}
	}
	return fileops.Expect{Kind: fileops.KindFile, Size: it.Size, MTime: it.MTime}
}

// checkNode refuses the root and nodes that are or hold a mount point:
// moving them would move the mounted drive's contents with them.
func checkNode(sc *scan.Scan, id uint32) (scan.Item, error) {
	it, ok := sc.Tree.Node(id)
	if err := checkLocal(sc); err != nil {
		return it, err
	}
	switch {
	case !ok:
		return it, scan.ErrUnknownNode
	case id == sc.Tree.Root.ID:
		return it, scan.ErrRemoveRoot
	}
	info, _ := sc.Tree.Subtree(id)
	switch {
	case it.Mount || info.Mount == id:
		return it, errors.New("a mount point (another drive or network share) cannot be moved to the trash")
	case info.Mount != 0:
		return it, fmt.Errorf("it contains a mount point (another drive or network share) at %s; "+
			"moving it would move that drive's contents too", sc.Tree.Path(info.Mount))
	}
	return it, nil
}

// canTrashNode makes every check Trash makes, without moving anything.
func canTrashNode(sc *scan.Scan, id uint32) error {
	it, err := checkNode(sc, id)
	if err != nil {
		return err
	}
	return fileops.CanTrash(sc.Tree.Path(id), expect(it))
}

func trashNode(sc *scan.Scan, id uint32, owner uintptr) error {
	it, err := checkNode(sc, id)
	if err != nil {
		return err
	}
	// fileops.Trash checks again that the item is still what the scan saw.
	if err := fileops.Trash(sc.Tree.Path(id), expect(it), owner); err != nil {
		return err
	}
	return sc.Remove(id)
}

// ownerWindow returns the native handle of the app's window, which owns
// any prompt the system shows while moving to the trash (Windows asks
// before deleting what cannot be recycled). 0 if there is none.
func ownerWindow() uintptr {
	app := application.Get()
	if app == nil || runtime.GOOS != "windows" {
		return 0
	}
	w := app.Window.Current()
	if w == nil {
		if all := app.Window.GetAll(); len(all) > 0 {
			w = all[0]
		}
	}
	if w == nil {
		return 0
	}
	return uintptr(w.NativeWindow())
}

// Cleanup groups the cleanup-rule matches under id by rule, largest first.
func (s *DiskService) Cleanup(id uint32, mode string) ([]scan.CleanupGroup, error) {
	sc := s.current()
	if sc == nil {
		return nil, errNoScan
	}
	return sc.Tree.CleanupWith(id, scan.ParseMode(mode), time.Now(), s.cleanupOptions(sc)), nil
}

// Rules lists the cleanup rules of the current scan (those of the next one
// if there is none); Item.Tag t refers to Rules()[t-1].
func (s *DiskService) Rules() []patterns.Rule {
	if sc := s.current(); sc != nil {
		return sc.Tree.Rules()
	}
	return s.ruleSet(true).Matcher.Rules()
}
