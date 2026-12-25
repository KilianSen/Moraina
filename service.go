package main

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"moraina/internal/elevate"
	"moraina/internal/fileops"
	"moraina/internal/patterns"
	"moraina/internal/scan"
	"moraina/internal/settings"
	"moraina/internal/volumes"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// EventProgress is emitted several times a second while a scan runs, and
// once more when it ends.
const EventProgress = "scan:progress"

// rowLimit caps how many children of one directory the tree view lists.
const rowLimit = 2000

// DiskService is the API the frontend calls.
type DiskService struct {
	// mu guards the open scans (scans.go).
	mu    sync.Mutex
	scans map[int]*openScan
	// replaced maps the generation of a scan that is no longer open to
	// the one that replaced it in its tab, 0 if its tab was closed.
	replaced map[int]int
	// order is the open scans' generations in tab order.
	order []int
	// layout is every tab in order as the frontend last told
	// (SetTabLayout): a scan's generation, 0 for a tab without a scan;
	// layoutActive is the index of the tab shown. Guarded by mu.
	layout       []int
	layoutActive int
	generation   int
	// startPath is the folder to scan at startup (the command line's).
	startPath string
	// openPath is the saved scan to open at startup (the command line's).
	openPath string
	// startTabs are the tabs given on the command line when there are
	// several (an elevated instance's), activeTab the one to show.
	startTabs []LaunchTab
	activeTab int
	// launches holds what the OS or a second launch asked to show before
	// the frontend loaded (launches.go); nil in tests that do not need it.
	launches *launchQueue
	// snap holds the autosaves (snapshots.go).
	snap snapshots
	// sessionMine are the files this process last wrote to the session
	// file, or restored from it (session.go). Guarded by sessionMu.
	sessionMine []string

	// The settings (settings_service.go).
	prefs     *settings.Store
	prefsOnce sync.Once
	rules     ruleCache
	// settingsMu serializes applying changed settings.
	settingsMu sync.Mutex

	// trashing counts the Trash calls running: Moraina does not restart
	// to update meanwhile (busyReason).
	trashing atomic.Int32

	// crossCompare serializes comparisons between two open scans, which
	// read-lock both trees (snapshots.go).
	crossCompare sync.Mutex
}

// ScanInfo identifies a started scan. Node IDs belong to one generation.
type ScanInfo struct {
	Generation int    `json:"generation"`
	RootID     uint32 `json:"rootId"`
	RootPath   string `json:"rootPath"`
	// Snapshot is set for a saved scan that was opened (OpenScan).
	Snapshot *scan.Origin `json:"snapshot,omitempty"`
}

// ServiceShutdown stops the running scans when the app quits.
//
//nolint:unparam // the signature is fixed by application.ServiceShutdown
func (s *DiskService) ServiceShutdown() error {
	for _, t := range s.allScans() {
		t.cancel()
		t.sc.Cancel()
	}
	return nil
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

// StartScan starts scanning path: in a new tab (replace 0) or instead of
// the scan of generation replace (a rescan, or another folder in the same
// tab), which is then closed. If path cannot be scanned, the scan it would
// replace goes on. The path is checked without holding s.mu: on a dead
// network share that can take a minute, and every other call would wait
// for it.
func (s *DiskService) StartScan(path string, replace int) (ScanInfo, error) {
	if err := s.canOpen(replace); err != nil {
		return ScanInfo{}, err
	}
	gen := s.nextGeneration()
	sc, err := scan.Start(path, gen, s.scanOptions())
	if err != nil {
		return ScanInfo{}, err
	}
	t, err := s.install(sc, replace)
	if err != nil {
		return ScanInfo{}, err
	}
	s.scanStarted(sc)

	go s.reportProgress(t)
	return ScanInfo{Generation: sc.Generation, RootID: sc.Tree.Root.ID, RootPath: sc.Tree.RootPath}, nil
}

func (s *DiskService) reportProgress(t *openScan) {
	sc := t.sc
	app := application.Get()
	emit := func() {
		if app != nil {
			app.Event.Emit(EventProgress, sc.Progress())
		}
	}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-sc.Done():
			if t.closed() {
				return // replaced or closed: nobody shows it
			}
			emit()
			if !sc.Progress().Cancelled {
				// Done closes before the last listing calls returned;
				// saving and live refresh need the scan idle, which a
				// finished scan soon is.
				select {
				case <-sc.Idle():
				case <-t.ctx.Done():
					return
				}
			}
			if !t.closed() {
				s.scanFinished(t)
				s.startLive(t)
			}
			return
		case <-tick.C:
			emit()
		}
	}
}

// CancelScan stops the scan of generation, keeping what was read so far.
func (s *DiskService) CancelScan(generation int) {
	if sc, err := s.scanFor(generation); err == nil {
		sc.Cancel()
	}
}

// Progress returns the state of the scan of generation.
func (s *DiskService) Progress(generation int) (scan.Progress, error) {
	sc, err := s.scanFor(generation)
	if err != nil {
		return scan.Progress{}, err
	}
	return sc.Progress(), nil
}

// Rows returns the visible rows of the tree view for the given expanded
// directories. mode is "size" or "alloc".
func (s *DiskService) Rows(generation int, expanded []uint32, mode string) ([]scan.Item, error) {
	return s.RowsBy(generation, expanded, mode, "")
}

// RowsBy is Rows with the children of each folder sorted by key: "dirs"
// (most folders), "avgSize" (largest average file size), "saved" (most
// space saved on disk), or anything else for the size.
func (s *DiskService) RowsBy(generation int, expanded []uint32, mode, key string) ([]scan.Item, error) {
	sc, err := s.scanFor(generation)
	if err != nil {
		return nil, err
	}
	set := make(map[uint32]bool, len(expanded))
	for _, id := range expanded {
		set[id] = true
	}
	return sc.Tree.RowsBy(set, scan.ParseMode(mode), rowLimit, scan.ParseSortKey(key)), nil
}

// Node returns one node.
func (s *DiskService) Node(generation int, id uint32) (scan.Item, error) {
	sc, err := s.scanFor(generation)
	if err != nil {
		return scan.Item{}, err
	}
	it, ok := sc.Tree.Node(id)
	if !ok {
		return scan.Item{}, errors.New("unknown node")
	}
	return it, nil
}

// Path returns the absolute path of a node.
func (s *DiskService) Path(generation int, id uint32) (string, error) {
	return s.path(generation, id)
}

// Ancestors returns the IDs from the root down to the node's parent.
func (s *DiskService) Ancestors(generation int, id uint32) ([]uint32, error) {
	sc, err := s.scanFor(generation)
	if err != nil {
		return nil, err
	}
	return sc.Tree.Ancestors(id), nil
}

// Breadcrumbs returns the path from the scan root to id.
func (s *DiskService) Breadcrumbs(generation int, id uint32) ([]scan.Crumb, error) {
	sc, err := s.scanFor(generation)
	if err != nil {
		return nil, err
	}
	return sc.Tree.Breadcrumbs(id), nil
}

// Treemap returns the treemap data for the subtree under id.
func (s *DiskService) Treemap(generation int, id uint32, mode string) (*scan.TMNode, error) {
	sc, err := s.scanFor(generation)
	if err != nil {
		return nil, err
	}
	return sc.Tree.Treemap(id, scan.ParseMode(mode)), nil
}

// TopFiles returns the largest files under id.
func (s *DiskService) TopFiles(generation int, id uint32, limit int, mode string) ([]scan.FileItem, error) {
	sc, err := s.scanFor(generation)
	if err != nil {
		return nil, err
	}
	return sc.Tree.TopFiles(id, min(max(limit, 1), 10000), scan.ParseMode(mode)), nil
}

// Extensions groups the files under id by extension.
func (s *DiskService) Extensions(generation int, id uint32, mode string) ([]scan.ExtStat, error) {
	sc, err := s.scanFor(generation)
	if err != nil {
		return nil, err
	}
	return sc.Tree.Extensions(id, scan.ParseMode(mode)), nil
}

// File actions: reveal, open, copy path and move to trash. Like every call
// about nodes they take the generation of the scan the IDs came from: IDs
// are reused by every scan, so an ID from another one would name a
// different item.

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
	if serverMode {
		return errServerMode
	}
	p, err := s.localPath(generation, id)
	if err != nil {
		return err
	}
	return fileops.Reveal(p)
}

// Open opens the node with its default application.
func (s *DiskService) Open(generation int, id uint32) error {
	if serverMode {
		return errServerMode
	}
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
	// file count may be too small; Denied: at least one for lack of
	// permission.
	Unreadable bool `json:"unreadable"`
	Denied     bool `json:"denied"`
	// Cloud: some folders in it were not read because their contents are
	// only in the cloud (reading them would download them); Excluded:
	// some are excluded from scans. Their contents are not counted.
	Cloud    bool `json:"cloud"`
	Excluded bool `json:"excluded"`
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
		c.Unscanned, c.Unreadable, c.Denied = info.Unscanned, info.Unreadable, info.Denied
		c.Cloud, c.Excluded = info.Cloud, info.Excluded
		if err := s.checkProtected(c.Path); err != nil {
			c.Refused = err.Error()
		} else if why := allCopies[id]; why != "" {
			c.Refused = why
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
	out, ok := sc.Tree.ContentsAt(ids, appNow())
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
	s.trashing.Add(1)
	defer s.trashing.Add(-1)
	results := make([]TrashResult, len(ids))
	fail := func(err error) []TrashResult {
		for i, id := range ids {
			results[i] = TrashResult{ID: id, Error: err.Error()}
		}
		return results
	}
	if serverMode {
		return fail(errServerMode)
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
			} else if why := allCopies[id]; why != "" {
				r = TrashResult{ID: id, Error: why}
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
	path, want, err := trashTarget(sc, id)
	if err != nil {
		return err
	}
	return fileops.CanTrash(path, want)
}

// trashTarget makes the checks of the tree before moving a node to the
// trash, and returns its path, checked to lie in the scanned folder, and
// what fileops must find there.
func trashTarget(sc *scan.Scan, id uint32) (string, fileops.Expect, error) {
	it, err := checkNode(sc, id)
	if err != nil {
		return "", fileops.Expect{}, err
	}
	if err := checkNoTrash(sc, id, it); err != nil {
		return "", fileops.Expect{}, err
	}
	if err := elevate.CheckTrash(); err != nil {
		return "", fileops.Expect{}, err
	}
	path, err := sc.Tree.LocalPath(id)
	if err != nil {
		return "", fileops.Expect{}, err
	}
	want := expect(it)
	if it.IsDir && !it.Link {
		if runtime.GOOS == "windows" {
			want.Longest = sc.Tree.LongestPath(id)
		}
		if err := checkSavedFolder(sc, id, path); err != nil {
			return "", fileops.Expect{}, err
		}
	}
	return path, want, nil
}

// trashFile moves a file to the trash; tests replace it.
var trashFile = fileops.Trash

func trashNode(sc *scan.Scan, id uint32, owner uintptr) error {
	path, want, err := trashTarget(sc, id)
	if err != nil {
		return err
	}
	// fileops.Trash checks again that the item is still what the scan saw.
	if err := trashFile(path, want, owner); err != nil {
		return err
	}
	// The item is in the trash. Live refresh may have dropped its node
	// first (it saw the item go): that is no failure.
	if err := sc.Remove(id); err != nil && !errors.Is(err, scan.ErrUnknownNode) {
		return err
	}
	return nil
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
func (s *DiskService) Cleanup(generation int, id uint32, mode string) ([]scan.CleanupGroup, error) {
	sc, err := s.scanFor(generation)
	if err != nil {
		return nil, err
	}
	return sc.Tree.CleanupWith(id, scan.ParseMode(mode), appNow(), s.cleanupOptions(sc)), nil
}

// Rules lists the cleanup rules the scan of generation was tagged with
// (those of the next scan for 0 or a scan that is not open); Item.Tag t
// refers to Rules(generation)[t-1].
func (s *DiskService) Rules(generation int) []patterns.Rule {
	if sc, err := s.scanFor(generation); err == nil {
		return sc.Tree.Rules()
	}
	return s.ruleSet(true).Matcher.Rules()
}
