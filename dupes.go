package main

import (
	"cmp"
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"moraina/internal/configdir"
	"moraina/internal/dupes"
	"moraina/internal/elevate"
	"moraina/internal/scan"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Duplicate files: FindDuplicates compares the contents of the files of
// a scan (internal/dupes) and keeps the result for
// DuplicateGroups to page through. Nothing is ever deleted here: the
// frontend selects copies, and the usual move-to-trash flow (PrepareTrash,
// Trash) moves them, refusing to move every copy of a file.

// EventDuplicates is emitted several times a second while FindDuplicates
// runs, and once more when it ends.
const EventDuplicates = "dupes:progress"

func init() {
	application.RegisterEvent[DupProgress](EventDuplicates)
}

// DupOptions tune FindDuplicates.
type DupOptions struct {
	// MinSize leaves out smaller files; 0 uses the setting.
	MinSize int64 `json:"minSize"`
}

// DupProgress tells how far FindDuplicates is.
type DupProgress struct {
	Generation int    `json:"generation"`
	RootID     uint32 `json:"rootId"`
	// Candidates is how many files share their size with another one:
	// only they are read.
	Candidates int `json:"candidates"`
	// FilesHashed reads are done of FilesQueued known so far (files still
	// alike after the partial hash are read again, in full).
	FilesHashed int   `json:"filesHashed"`
	FilesQueued int   `json:"filesQueued"`
	BytesRead   int64 `json:"bytesRead"`
	// Groups found so far, and the space their extra copies take.
	Groups int   `json:"groups"`
	Wasted int64 `json:"wasted"`
	Done   bool  `json:"done"`
}

// DupSummary describes a finished (or stopped) search for duplicates.
type DupSummary struct {
	Generation int    `json:"generation"`
	RootID     uint32 `json:"rootId"`
	MinSize    int64  `json:"minSize"`
	Candidates int    `json:"candidates"`
	Groups     int    `json:"groups"`
	// Wasted is the space the extra copies take (logical size).
	Wasted    int64 `json:"wasted"`
	BytesRead int64 `json:"bytesRead"`
	// Files skipped: changed since the scan, unreadable, cloud placeholders.
	Changed    int `json:"changed"`
	Unreadable int `json:"unreadable"`
	Offline    int `json:"offline"`
	// Links is how many hard links were folded into their file's entry.
	Links     int   `json:"links"`
	ElapsedMs int64 `json:"elapsedMs"`
	// Cancelled: stopped before the end; the groups are those found so far.
	Cancelled bool `json:"cancelled"`
}

// DupFile is one copy in a group.
type DupFile struct {
	ID    uint32 `json:"id"`
	Path  string `json:"path"`
	MTime int64  `json:"mtime"`
	Alloc int64  `json:"alloc"`
	// Links counts other names of this same file (hard links) in the scan.
	Links int `json:"links,omitempty"`
	// Clone numbers the copies of the group that share all their data
	// blocks (APFS clones, Btrfs/XFS reflinks, ReFS block clones): removing
	// one frees nothing while another of the set stays. 0 for none.
	Clone int `json:"clone,omitempty"`
	// MayShare marks a copy that shares blocks with a file outside the
	// group or only partly: removing it may free nothing.
	MayShare bool `json:"mayShare,omitempty"`
}

// DupGroup is a set of files with the same contents.
type DupGroup struct {
	// Key identifies the group within one result.
	Key   int   `json:"key"`
	Size  int64 `json:"size"`
	Count int   `json:"count"`
	// Wasted is what removing all copies but one would free, in the
	// requested mode. Clones of each other count once, copies that may
	// share their blocks not at all.
	Wasted int64     `json:"wasted"`
	Files  []DupFile `json:"files"`
}

// DupPage is a page of the groups, most wasted space first.
type DupPage struct {
	Groups []DupGroup `json:"groups"`
	// Total groups, files in them and wasted space, after removing what
	// was moved to the trash since.
	Total   int        `json:"total"`
	Files   int        `json:"files"`
	Wasted  int64      `json:"wasted"`
	Summary DupSummary `json:"summary"`
}

// duplicates is an open scan's search for duplicates.
type duplicates struct {
	mu     sync.Mutex
	seq    uint64
	cancel context.CancelFunc
	result *dupResult
}

// dupCache keeps the hashes of files read, for every scan: a rescan or
// another tab of the same folder reads only what changed.
var dupCache = sync.OnceValue(newDupCache)

// dupCacheFile is the file in the config folder the hashes are kept in
// between sessions.
const dupCacheFile = "duplicates-cache.bin"

// newDupCache returns the cache kept in the config folder. Moraina running
// as administrator keeps hashes for the session only: the file is in the
// user's profile, where programs without administrator rights could write
// hashes that make two different files look alike.
func newDupCache() *dupes.Cache {
	if elevate.IsElevated() {
		return dupes.NewCache()
	}
	path, err := configdir.File(dupCacheFile)
	if err != nil {
		return dupes.NewCache()
	}
	return dupes.OpenCache(path)
}

type dupResult struct {
	summary DupSummary
	groups  []dupes.Group
}

var (
	errDupScanning = errors.New("wait for the scan to finish before looking for duplicates")
	errNoDupes     = errors.New("no duplicates were looked for in this scan yet")
	errDupStarted  = errors.New("another search for duplicates was started")
)

// FindDuplicates looks for files with the same contents below rootID in
// the scan of the given generation, emitting EventDuplicates as it goes,
// and keeps the result for DuplicateGroups. A search of the same scan
// still running is stopped first. Stopped by CancelDuplicates (or a new
// search), it keeps the groups found so far and returns with Cancelled
// set. Closing the scan stops it too.
func (s *DiskService) FindDuplicates(ctx context.Context, generation int, rootID uint32, opts DupOptions) (DupSummary, error) {
	t, err := s.tabFor(generation)
	if err != nil {
		return DupSummary{}, err
	}
	sc := t.sc
	if err := checkLocal(sc); err != nil {
		return DupSummary{}, err
	}
	if !idle(sc) {
		return DupSummary{}, errDupScanning
	}
	if !sc.Tree.Exists(rootID) {
		return DupSummary{}, scan.ErrUnknownNode
	}
	minSize := opts.MinSize
	if minSize <= 0 {
		minSize = s.store().Get().Duplicates.MinSize
	}

	d := &t.dupes
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	d.mu.Lock()
	if d.cancel != nil {
		d.cancel()
	}
	d.seq++
	my := d.seq
	d.cancel = cancel
	d.mu.Unlock()
	cache := dupCache()

	// Closing the scan makes the result useless: stop reading for it.
	stop := context.AfterFunc(t.ctx, cancel)
	defer stop()

	start := time.Now()
	files := sc.Tree.DupCandidates(rootID, minSize)
	app := application.Get()
	emit := func(p dupes.Progress) {
		if app != nil {
			app.Event.Emit(EventDuplicates, DupProgress{
				Generation: generation, RootID: rootID, Candidates: len(files),
				FilesHashed: p.FilesHashed, FilesQueued: p.FilesQueued, BytesRead: p.BytesRead,
				Groups: p.Groups, Wasted: p.Wasted, Done: p.Done,
			})
		}
	}
	res, err := dupes.Find(ctx, files, dupes.Options{Cache: cache, Progress: emit, Interval: 250 * time.Millisecond})
	// Kept for the next session (a moment's work: the file is at most a
	// few megabytes, and only written if something was hashed).
	if err := cache.Save(); err != nil {
		log.Printf("duplicates cache not saved: %v", err)
	}
	cancelled := err != nil
	if cancelled && !errors.Is(err, context.Canceled) {
		return DupSummary{}, err
	}
	sum := DupSummary{
		Generation: generation, RootID: rootID, MinSize: minSize, Candidates: len(files),
		Groups: len(res.Groups), Wasted: res.Progress.Wasted, BytesRead: res.Progress.BytesRead,
		Changed: res.Changed, Unreadable: res.Unreadable, Offline: res.Offline, Links: res.Links,
		ElapsedMs: time.Since(start).Milliseconds(), Cancelled: cancelled,
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	if d.seq != my {
		return sum, errDupStarted
	}
	d.cancel = nil
	d.result = &dupResult{summary: sum, groups: res.Groups}
	return sum, nil
}

// CancelDuplicates stops the running search for duplicates of the scan of
// generation.
func (s *DiskService) CancelDuplicates(generation int) {
	t, err := s.tabFor(generation)
	if err != nil {
		return
	}
	d := &t.dupes
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cancel != nil {
		d.cancel()
	}
}

// resultFor returns the last result if it belongs to the given generation.
func (d *duplicates) resultFor(generation int) *dupResult {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.result == nil || d.result.summary.Generation != generation {
		return nil
	}
	return d.result
}

// DuplicateGroups returns limit groups from offset of the last search's
// result, most wasted space first in mode ("size" or "alloc"). Copies
// moved to the trash since are left out, and so are groups left with one.
func (s *DiskService) DuplicateGroups(generation, offset, limit int, mode string) (DupPage, error) {
	t, err := s.tabFor(generation)
	if err != nil {
		return DupPage{}, err
	}
	sc := t.sc
	r := t.dupes.resultFor(generation)
	if r == nil {
		return DupPage{}, errNoDupes
	}
	groups := liveGroups(sc.Tree, r.groups, scan.ParseMode(mode))
	page := DupPage{Groups: []DupGroup{}, Total: len(groups), Summary: r.summary}
	for _, g := range groups {
		page.Files += g.Count
		page.Wasted += g.Wasted
	}
	offset = min(max(offset, 0), len(groups))
	end := min(offset+min(max(limit, 1), 1000), len(groups))
	page.Groups = append(page.Groups, groups[offset:end]...)
	return page, nil
}

// liveGroups describes the groups as they are now in the tree. A copy whose
// every name was removed, or that changed since the search (live refresh keeps its node
// but updates its size or time), is left out: it may no longer be a copy.
// So is a group left with fewer than two.
func liveGroups(t *scan.Tree, groups []dupes.Group, m scan.Mode) []DupGroup {
	out := make([]DupGroup, 0, len(groups))
	for key, g := range groups {
		dg := DupGroup{Key: key, Size: g.Size}
		for _, mem := range g.Files {
			// The copy is shown under its first name still there: one of
			// its hard links if the name found first was removed.
			var f DupFile
			found := false
			for _, n := range append([]scan.DupFile{mem.File}, mem.Links...) {
				switch {
				case !unchanged(t, n):
				case !found:
					f = DupFile{ID: n.ID, Path: n.Path, MTime: n.MTime, Alloc: n.Alloc, Clone: mem.Clone, MayShare: mem.MayShare}
					found = true
				default:
					f.Links++
					// The scanner counts a file's allocation at one of its names.
					f.Alloc = max(f.Alloc, n.Alloc)
				}
			}
			if !found {
				continue
			}
			dg.Files = append(dg.Files, f)
		}
		dg.Count = len(dg.Files)
		if dg.Count < 2 {
			continue
		}
		// All clones of each other: nothing to free, but still listed
		// (shown as clones).
		dg.Wasted = reclaimable(dg, m)
		slices.SortFunc(dg.Files, func(a, b DupFile) int { return strings.Compare(a.Path, b.Path) })
		out = append(out, dg)
	}
	slices.SortStableFunc(out, func(a, b DupGroup) int {
		if c := cmp.Compare(b.Wasted, a.Wasted); c != 0 {
			return c
		}
		return cmp.Compare(b.Size, a.Size)
	})
	return out
}

// reclaimable is what removing all copies of dg but one would free in
// mode m: its size or the space allocated, clone sets counted once and
// copies that may share their blocks not at all.
func reclaimable(dg DupGroup, m scan.Mode) int64 {
	sets := make([]int, len(dg.Files))
	may := make([]bool, len(dg.Files))
	space := make([]int64, len(dg.Files))
	for i, f := range dg.Files {
		sets[i], may[i], space[i] = f.Clone, f.MayShare, dg.Size
		if m == scan.ModeAlloc {
			space[i] = f.Alloc
		}
	}
	return dupes.Reclaimable(sets, may, space)
}

// allCopiesRefusal is why an item is not moved to the trash when the items
// listed hold every copy of a file the last search for duplicates found.
const allCopiesRefusal = "every copy of this file is chosen (found by Duplicates); keep at least one"

// staleCopiesRefusal is why an item is not moved to the trash when the
// copies that would stay changed since the search, so may no longer be
// copies.
const staleCopiesRefusal = "the other copies of this file (found by Duplicates) changed since the search, " +
	"so they may no longer be copies; search again before moving it to the trash"

// unchanged reports whether f is still in the tree as the search found it:
// same size and modification time. Live refresh keeps the node of a file
// that was edited, with its new size and time.
func unchanged(t *scan.Tree, f scan.DupFile) bool {
	it, ok := t.Node(f.ID)
	return ok && !it.IsDir && it.Size == f.Size && it.MTime == f.MTime
}

// allCopies returns the listed IDs that would leave no copy of a file of
// the last duplicates result for sc, with the reason to refuse them: a
// copy (or hard link to one) of a group is listed itself, at least two of
// the group's copies are still in the tree, and no copy that is unchanged
// since the search stays (every unchanged copy is listed or inside a
// listed folder). Moving a folder that happens to hold all copies is not
// refused; choosing the copies one by one, as the Duplicates tab does, is.
// The state of the tree is that of now: a copy kept that was edited since
// keeps nothing.
func (s *DiskService) allCopies(sc *scan.Scan, ids []uint32) map[uint32]string {
	t, err := s.tabFor(sc.Generation)
	if err != nil {
		return nil
	}
	r := t.dupes.resultFor(sc.Generation)
	if r == nil || len(ids) == 0 {
		return nil
	}
	listed := make(map[uint32]bool, len(ids))
	for _, id := range ids {
		listed[id] = true
	}
	var out map[uint32]string
	for _, g := range r.groups {
		why := takesAll(sc.Tree, g, listed)
		if why == "" {
			continue
		}
		for _, f := range namesOf(g) {
			if listed[f.ID] && unchanged(sc.Tree, f) {
				if out == nil {
					out = map[uint32]string{}
				}
				out[f.ID] = why
			}
		}
	}
	return out
}

// namesOf returns every name of every copy in g: the copies and their
// hard links.
func namesOf(g dupes.Group) []scan.DupFile {
	var out []scan.DupFile
	for _, m := range g.Files {
		out = append(append(out, m.File), m.Links...)
	}
	return out
}

// takesAll returns why listed must not be moved for g (see allCopies), or
// "" if it may.
func takesAll(t *scan.Tree, g dupes.Group, listed map[uint32]bool) string {
	if !slices.ContainsFunc(namesOf(g), func(f scan.DupFile) bool { return listed[f.ID] }) {
		return "" // nothing of g is listed itself: the cheap, common case
	}
	covered := func(id uint32) bool {
		return listed[id] || slices.ContainsFunc(t.Ancestors(id), func(a uint32) bool { return listed[a] })
	}
	existing, kept := 0, 0
	direct, changedKept := false, false
	for _, m := range g.Files {
		var exists, valid, stays, isListed bool
		for _, f := range append([]scan.DupFile{m.File}, m.Links...) {
			if !t.Exists(f.ID) {
				continue
			}
			exists = true
			valid = valid || unchanged(t, f)
			stays = stays || !covered(f.ID)
			isListed = isListed || listed[f.ID]
		}
		switch {
		case !exists:
			continue
		case valid:
			direct = direct || isListed
			if stays {
				kept++
			}
		case stays:
			changedKept = true
		}
		existing++
	}
	switch {
	case !direct || existing < 2 || kept > 0:
		return ""
	case changedKept:
		return staleCopiesRefusal
	}
	return allCopiesRefusal
}
