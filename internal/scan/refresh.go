package scan

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"moraina/internal/patterns"
)

// A live refresh patches a finished scan's tree when files change on disk,
// without scanning it again: the folders whose listing changed are listed
// again and compared with their children in the tree. Unchanged nodes keep
// their IDs (the UI holds them: selection, expanded folders); new files
// and folders get new IDs at the end of the arena, and new folders are
// scanned in full; nodes that are gone are marked removed like Remove
// does, so their IDs stay unknown; sizes and counts change along the path
// to the root. Each refresh bumps the content version.
//
// Only a finished scan is refreshed: not one that is running, was stopped
// before it finished (its tree is incomplete) or was read from a snapshot.
// A refresh runs under no lock while it lists, and takes Tree.mu only to
// patch one folder, so queries (which yield) and Remove go on meanwhile.

// refreshState serializes a scan's refreshes and counts its versions.
type refreshState struct {
	mu      sync.Mutex
	version atomic.Uint64
	volOnce sync.Once
	vol     *volInfo
}

// Dirty names a folder whose listing changed on disk.
type Dirty struct {
	Path string
	// Subtree: changes below Path were lost, so every folder in it is
	// listed again.
	Subtree bool
}

// RefreshResult tells what a Refresh changed.
type RefreshResult struct {
	// Version is the scan's content version after the refresh.
	Version uint64
	// Listed counts the folders listed, new ones included.
	Listed int
	// Changed lists nodes that are new or changed, and the folders above
	// them up to the root (left out), at most maxRefreshIDs.
	Changed []uint32
	// Removed lists nodes that are gone: the topmost of each removed
	// subtree, at most maxRefreshIDs.
	Removed []uint32
	// Moved maps removed nodes to the new nodes they became, for renames
	// given to RefreshRenamed (see rename.go), at most maxRefreshIDs.
	Moved []Moved
	// Elapsed is how long the refresh took.
	Elapsed time.Duration
}

// maxRefreshIDs caps RefreshResult.Changed and Removed: they are for
// highlighting rows, which is pointless for more.
const maxRefreshIDs = 2000

// ErrNotLive is returned by Refresh and Live for a scan that is not kept up
// to date: read from a snapshot, or stopped before it finished.
var ErrNotLive = errors.New("only a finished scan is refreshed")

// Version returns the content version: 0 after the scan, one more after
// every live refresh that changed something.
func (s *Scan) Version() uint64 { return s.refresh.version.Load() }

// liveCheck returns why the scan cannot be refreshed, or nil.
func (s *Scan) liveCheck() error {
	select {
	case <-s.idle:
	default:
		return ErrScanning
	}
	switch {
	case s.origin != nil, s.cancelled:
		return ErrNotLive
	case s.ctx.Err() != nil:
		return s.ctx.Err()
	}
	return nil
}

// refreshVol returns the volume information listings for refreshes use.
func (s *Scan) refreshVol() *volInfo {
	r := &s.refresh
	r.volOnce.Do(func() {
		if s.vol == nil {
			s.vol = newVolInfo(s.Tree.RootPath)
		}
		r.vol = refreshVolOf(s.vol, s)
	})
	return r.vol
}

// target is a folder a refresh lists again.
type target struct {
	n     *Node
	deep  bool
	depth int
}

// refresher holds the state of one Refresh.
type refresher struct {
	s       *Scan
	vol     *volInfo
	list    lister
	fresh   map[*Node]bool // folders created by this refresh, scanned in full
	changed map[uint32]bool
	removed []uint32
	listed  atomic.Int64
	// nows holds what changed files in the folder being patched say of
	// themselves (their link counts, for one), asked before the tree is
	// locked (prepare); for new files countLinks puts the link count in
	// the listing's entries. Set and read only under the tree's write lock
	// (apply).
	nows map[string]fileNow
}

// followed is what Scan.resolveFollow found out about a link.
type followed struct {
	target string
	id     fileID
	dev    uint64
	ok     bool
}

// Refresh lists the dirty folders again and patches the tree to match the
// disk. Folders that are not in the tree are found through their nearest
// ancestor that is; changes below links, mount points, excluded and
// cloud-only folders are ignored, as the scan did not read them. It
// returns ErrScanning while the scan runs, ErrNotLive for a scan that is
// not refreshed, and the context's error once the scan was cancelled
// (replaced by another).
func (s *Scan) Refresh(dirty []Dirty) (RefreshResult, error) {
	return s.RefreshRenamed(dirty, nil)
}

// RefreshRenamed is Refresh, told also of the renames the change
// notification reported as such: RefreshResult.Moved says which new
// nodes the renamed ones became. The folders the renames changed must be
// among dirty.
func (s *Scan) RefreshRenamed(dirty []Dirty, renames []Rename) (RefreshResult, error) {
	if err := s.liveCheck(); err != nil {
		return RefreshResult{}, err
	}
	start := time.Now()
	s.refresh.mu.Lock()
	defer s.refresh.mu.Unlock()
	r := &refresher{s: s, vol: s.refreshVol(), list: s.opts.list, fresh: map[*Node]bool{}, changed: map[uint32]bool{}}
	if r.list == nil {
		r.list = listDir
	}
	before := s.Tree.beforeRenames(renames)
	s.hard.startProbe()
	r.run(s.Tree.targets(longNames(dirty)))
	r.probeLinks(s.hard.endProbe())
	res := RefreshResult{Listed: int(r.listed.Load()), Removed: r.removed, Version: s.refresh.version.Load()}
	res.Moved = s.Tree.afterRenames(before)
	for id := range r.changed {
		res.Changed = append(res.Changed, id)
	}
	slices.Sort(res.Changed)
	if len(res.Changed) > 0 || len(res.Removed) > 0 {
		res.Version = s.refresh.version.Add(1)
		s.syncTotals()
	}
	res.Elapsed = time.Since(start)
	if err := s.ctx.Err(); err != nil {
		return res, err
	}
	return res, nil
}

// syncTotals makes the scan's counters (Progress) the root's totals again.
func (s *Scan) syncTotals() {
	root := s.Tree.Root
	s.files.Store(root.files.Load())
	s.dirs.Store(root.dirs.Load())
	s.bytes.Store(root.size.Load())
	s.alloc.Store(root.alloc.Load())
}

// run lists the target folders again, several at a time as the scan does
// (a watcher overflow lists the whole tree again), and the folders below
// the deep ones. Each folder is patched under the tree's write lock on its
// own, so the order does not matter: apply checks every node it patches
// again under the lock.
func (r *refresher) run(targets []target) {
	s := r.s
	q := &targetQueue{}
	q.cond = sync.NewCond(&q.mu)
	q.push(targets)
	var wg sync.WaitGroup
	for range min(max(s.opts.Workers, 1), 8) {
		wg.Go(func() {
			for {
				t, ok := q.pop()
				if !ok {
					return
				}
				if s.ctx.Err() == nil && !r.skip(t.n) {
					kept, parent := r.dir(t.n)
					if t.deep {
						sub := make([]target, 0, len(kept))
						for _, c := range kept {
							sub = append(sub, target{c, true, t.depth + 1})
						}
						q.push(sub)
					}
					if parent != nil {
						// It is gone: its folder's listing shows that.
						q.push([]target{{n: parent}})
					}
				}
				q.finish()
			}
		})
	}
	wg.Wait()
}

// targetQueue is the work queue of run: last in, first out (depth first
// keeps it small), and finished when empty with no worker busy.
type targetQueue struct {
	mu     sync.Mutex
	cond   *sync.Cond
	items  []target
	active int
}

// push adds targets, the first to be taken first.
func (q *targetQueue) push(ts []target) {
	if len(ts) == 0 {
		return
	}
	q.mu.Lock()
	for _, t := range slices.Backward(ts) {
		q.items = append(q.items, t)
	}
	q.mu.Unlock()
	q.cond.Broadcast()
}

func (q *targetQueue) pop() (target, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.items) == 0 && q.active > 0 {
		q.cond.Wait()
	}
	if len(q.items) == 0 {
		q.cond.Broadcast()
		return target{}, false
	}
	t := q.items[len(q.items)-1]
	q.items = q.items[:len(q.items)-1]
	q.active++
	return t, true
}

func (q *targetQueue) finish() {
	q.mu.Lock()
	q.active--
	if q.active == 0 && len(q.items) == 0 {
		q.cond.Broadcast()
	}
	q.mu.Unlock()
}

// skip reports whether n needs no listing: removed meanwhile, or inside a
// folder this refresh created and scanned in full.
func (r *refresher) skip(n *Node) bool {
	t := r.s.Tree
	t.mu.RLock()
	defer t.mu.RUnlock()
	if t.lookup(n.ID) == nil {
		return true
	}
	for p := n; p != nil; p = p.Parent {
		if r.fresh[p] {
			return true
		}
	}
	return false
}

// targets resolves dirty paths to the folders to list, shallowest first,
// without duplicates and without folders inside one listed in full.
func (t *Tree) targets(dirty []Dirty) []target {
	byNode := map[*Node]*target{}
	t.mu.RLock()
	for _, d := range dirty {
		n, exact, ok := t.liveDir(d.Path)
		if !ok {
			continue
		}
		tg := byNode[n]
		if tg == nil {
			depth := 0
			for p := n.Parent; p != nil; p = p.Parent {
				depth++
			}
			tg = &target{n: n, depth: depth}
			byNode[n] = tg
		}
		tg.deep = tg.deep || d.Subtree && exact
	}
	t.mu.RUnlock()
	out := make([]target, 0, len(byNode))
	for _, tg := range byNode {
		covered := false
		for p := tg.n.Parent; p != nil && !covered; p = p.Parent {
			if a := byNode[p]; a != nil && a.deep {
				covered = true
			}
		}
		if !covered {
			out = append(out, *tg)
		}
	}
	slices.SortFunc(out, func(a, b target) int {
		return cmp.Or(cmp.Compare(a.depth, b.depth), cmp.Compare(a.n.ID, b.n.ID))
	})
	return out
}

// liveDir returns the folder of the tree to list again for a change in the
// listing of the folder path: the folder itself (exact) if the tree has
// it, else the ancestor whose listing will show the change (it created
// the folder, or replaced a file by it). ok is false for a path outside
// the root or below something the scan did not read. Caller holds t.mu.
func (t *Tree) liveDir(path string) (n *Node, exact, ok bool) {
	rel, ok := t.relPath(path)
	if !ok {
		return nil, false, false
	}
	n = t.Root
	if rel == "." {
		return n, true, true
	}
	for name := range strings.SplitSeq(rel, string(filepath.Separator)) {
		c := childNamed(n, name)
		switch {
		case c == nil:
			return n, false, true // new: the listing of n shows it
		case c.has(flagLink | flagMount | flagExcluded | flagCloud | flagFollowed | flagMeta):
			return nil, false, false // not read by the scan, or not listed again
		case !c.IsDir():
			return n, false, true // a file that became a folder
		}
		n = c
	}
	return n, true, true
}

// coveredAbove reports whether a cleanup rule matched n or a folder above
// it: nothing below such a match is matched again. Caller holds t.mu.
func coveredAbove(n *Node) bool {
	for p := n.Parent; p != nil; p = p.Parent {
		if p.tag() != 0 {
			return true
		}
	}
	return false
}

// dir lists the folder n again and patches its children. New folders are
// scanned in full. It returns the folders among the children that it
// kept, for a refresh of the whole subtree, and n's parent if n turned out
// to be gone (or no folder any more), which must be listed again then.
func (r *refresher) dir(n *Node) (kept []*Node, parent *Node) {
	s, t := r.s, r.s.Tree
	path := t.path(n)
	dev := s.rootDev
	if n.Parent != nil {
		fi, err := os.Lstat(path)
		if err == nil && !fi.IsDir() {
			err = errNotDir
		}
		if err != nil {
			if gone(err) {
				return nil, n.Parent
			}
			return nil, nil
		}
		dev = devOf(fi)
	}
	var subs []item
	for attempt := 0; ; attempt++ {
		seq := t.removals.Load()
		entries, err := r.list(path, r.vol)
		r.listed.Add(1)
		if err != nil && gone(err) {
			return nil, n.Parent
		}
		t.mu.RLock()
		covered := coveredAbove(n)
		t.mu.RUnlock()
		tags, cov := s.match(item{node: n, path: path, dev: dev, covered: covered}, entries)
		follows, nows := r.prepare(n, item{node: n, path: path, dev: dev, covered: cov}, entries)

		t.lockW()
		if t.lookup(n.ID) == nil {
			t.unlockW()
			return nil, nil
		}
		// Remove ran since the listing: what it removed may still be in
		// the listing (moved to the trash a moment later) and would come
		// back as new. List again.
		if t.removals.Load() != seq && attempt < 3 {
			t.unlockW()
			continue
		}
		r.nows = nows
		subs, kept = r.apply(n, item{node: n, path: path, dev: dev, covered: cov}, entries, err, tags, follows)
		r.nows = nil
		t.unlockW()
		break
	}
	r.scanNew(subs)
	return kept, nil
}

// prepare makes the system calls that patching the folder n with its
// listing entries may need, before the tree is locked for writing (a slow
// file system would stall every view meanwhile): the link counts of
// changed files that need one and their sizes and times as the files
// themselves say (returned for r.nows, see below), and where new links lead
// with FollowLinks (returned, by name). Nothing is claimed here: apply claims a target for
// the followed link it really adds (the folder may be gone by then, or be
// listed again), so every attempt asks afresh. What it finds out is a
// hint for apply: if the folder changed meanwhile, apply asks again for
// what it lacks.
//
// Where the listing has no link counts (Windows) its sizes and times come
// from the files' directory entries, which NTFS updates only through the
// name a file is written by, and late for open files: what the tree has
// may be right where they are not (from the MFT; a further hard link
// corrected by the scan, see firstLinks). So a changed file of an MFT scan,
// or one counted as a further link, is asked, and its entry corrected.
func (r *refresher) prepare(n *Node, it item, entries []entry) (follows map[string]followed, nows map[string]fileNow) {
	s, t := r.s, r.s.Tree
	type old struct {
		size, mtime int64
		target      string
		flags       uint32
	}
	exact := s.mft.active.Load()
	var olds map[string]old
	t.mu.RLock()
	for _, c := range n.children {
		f := c.flags.Load()
		if f&(flagLink|flagFollowed) != 0 || f&flagDir == 0 && (exact || f&flagLinked != 0 || c.alloc.Load() == 0) {
			if olds == nil {
				olds = map[string]old{}
			}
			olds[c.Name] = old{c.size.Load(), c.MTime(), t.linkTargets[c.ID], f}
		}
	}
	t.mu.RUnlock()
	var exHere map[string]bool
	if s.opts.Exclude != nil {
		exHere = s.opts.Exclude.inDir(it.path)
	}
	for i := range entries {
		e := &entries[i]
		o, had := olds[e.name]
		switch {
		case !e.dir && !e.link && had && o.flags&(flagDir|flagLink|flagFollowed) == 0 &&
			e.nlink == 0 && !e.cloud && (e.size != o.size || e.mtime != o.mtime || o.flags&flagCloud != 0):
			if now, ok := askFile(filepath.Join(it.path, e.name), e); ok {
				if nows == nil {
					nows = map[string]fileNow{}
				}
				nows[e.name] = now
			}
		case e.link && s.opts.FollowLinks && (!had || o.flags&flagFollowed != 0 && o.target != e.target) &&
			(s.opts.Exclude == nil || !s.opts.Exclude.match(exHere, e.name)):
			if follows == nil {
				follows = map[string]followed{}
			}
			follows[e.name] = s.resolveFollow(it, e.name)
		}
	}
	r.newLinks(n, it.path, entries, exHere)
	return follows, nows
}

// askFile asks the file at path what it says of itself (fileNowOf) and
// corrects its listing entry e with that.
func askFile(path string, e *entry) (fileNow, bool) {
	now, ok := fileNowOf(path)
	if !ok {
		return now, false
	}
	e.size, e.mtime = now.size, now.mtime
	if now.alloc > 0 || e.alloc == 0 {
		e.alloc = now.alloc // not for a WOF-compressed file, which allocates nothing of its own
	}
	return now, true
}

// newLinks works out which new files among the listing entries of the
// folder n, at path, may be hard links of files counted already, where the
// listing has no link counts (Windows; see volInfo.countLinks). exHere is
// what the excluder matches in the folder.
func (r *refresher) newLinks(n *Node, path string, entries []entry, exHere map[string]bool) {
	if !r.vol.linksByID(path) {
		return
	}
	t := r.s.Tree
	files := map[string]bool{}
	t.mu.RLock()
	for _, c := range n.children {
		if c.flags.Load()&(flagDir|flagLink) == 0 {
			files[c.Name] = true
		}
	}
	t.mu.RUnlock()
	ex := r.s.opts.Exclude
	r.vol.countLinks(path, entries, func(i int) bool {
		return files[entries[i].name] || ex != nil && ex.match(exHere, entries[i].name)
	})
}

// gone reports whether a listing failed because the folder is not there
// (any more), or is no folder.
func gone(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, errNotDir) || isNotDir(err)
}

// patch collects how one folder's children changed.
type patch struct {
	size, alloc, files, dirs int64
	changed                  bool
}

func (p *patch) drop(n *Node) {
	f, d := n.counts()
	p.size -= n.size.Load()
	p.alloc -= n.alloc.Load()
	p.files -= f
	p.dirs -= d
}

// listing is what apply works out from one folder's listing.
type listing struct {
	it     item
	tags   []patterns.Tag
	exHere map[string]bool
	byName map[string]*Node // children not (yet) found in the listing
	p      patch
	d      dirResult // what the new entries add, as the scanner counts it
	kids   []*Node   // the new children
	added  []*Node   // the new nodes among them
	kept   []*Node   // the folders kept, for a refresh of a subtree
}

// apply patches the children of n to match the listing entries of it.
// listErr is the listing's error: after one, children missing from the
// listing are kept, as it may be incomplete. NTFS metafiles, which no
// listing shows, are always kept. It returns the new folders
// to scan and the existing folders it kept. Caller holds t.mu for writing.
func (r *refresher) apply(n *Node, it item, entries []entry, listErr error, tags []patterns.Tag, follows map[string]followed) (subs []item, kept []*Node) {
	l := &listing{it: it, tags: tags, byName: make(map[string]*Node, len(n.children)), kids: make([]*Node, 0, len(entries))}
	l.d.follows = follows
	for _, c := range n.children {
		l.byName[c.Name] = c
	}
	if ex := r.s.opts.Exclude; ex != nil {
		l.exHere = ex.inDir(it.path)
	}
	// The entries of children there are first: a file of a new name that
	// is a hard link of one of them (on Unix, where the link count tells)
	// finds it known as linked.
	var fresh []int
	for i := range entries {
		if l.byName[entries[i].name] == nil {
			fresh = append(fresh, i)
			continue
		}
		r.entry(l, i, &entries[i])
	}
	for _, i := range fresh {
		r.entry(l, i, &entries[i])
	}
	for _, c := range l.byName {
		// A listing never shows NTFS metafiles: they stay.
		if listErr == nil && !c.has(flagMeta) {
			r.drop(&l.p, c)
		} else {
			l.kids = append(l.kids, c)
		}
	}
	r.listError(n, it.path, listErr, &l.p)
	r.commit(n, l)
	return l.d.sub, l.kept
}

// listError keeps the flags of the folder n, at path, and the scan's counts
// of folders that could not be read up to date with the error its listing
// gave (nil if none). Caller holds t.mu for writing.
func (r *refresher) listError(n *Node, path string, err error, p *patch) {
	s := r.s
	denied := err != nil && IsPermission(err)
	switch {
	case err == nil:
		if n.has(flagErr) {
			s.readable(n, path)
			p.changed = true
		}
		return
	case n.has(flagDenied) && !denied:
		s.readable(n, path) // another error now: counted again below
	}
	if !n.has(flagErr) {
		n.setFlag(flagErr)
		s.errs.Add(1)
		p.changed = true
	}
	if denied && !n.has(flagDenied) {
		n.setFlag(flagDenied)
		s.addDenied(path)
	}
}

// entry matches the listing entry i with the child of the same name: it is
// kept and brought up to date, or replaced, or added if there is none.
func (r *refresher) entry(l *listing, i int, e *entry) {
	ex := r.s.opts.Exclude
	excluded := ex != nil && ex.match(l.exHere, e.name)
	if excluded && (!e.dir || e.link) {
		return // left out; a node of that name is removed
	}
	if c := l.byName[e.name]; c != nil {
		delete(l.byName, e.name)
		if c.has(flagMeta) {
			l.kids = append(l.kids, c) // what the MFT says stands
			return
		}
		if r.update(&l.p, c, e, l.it, excluded) {
			l.kids = append(l.kids, c)
			if c.flags.Load()&(flagDir|flagLink|flagMount|flagExcluded|flagCloud|flagFollowed) == flagDir {
				l.kept = append(l.kept, c)
			}
			return
		}
		r.drop(&l.p, c) // something else has its name now
	}
	n := newNode(e.name, l.it.node, e.mtime)
	if e.hidden {
		n.setFlag(flagHidden)
	}
	if excluded {
		n.setFlag(flagDir | flagExcluded)
	} else {
		if l.tags != nil && !e.link {
			n.setTag(l.tags[i])
		}
		r.s.addEntry(&l.d, l.it, l.it.covered, n, e)
	}
	l.kids = append(l.kids, n)
	l.added = append(l.added, n)
}

// commit gives the new nodes their IDs, publishes the children of n and
// adds the change of its totals to it and the folders above it. Caller
// holds t.mu for writing.
func (r *refresher) commit(n *Node, l *listing) {
	t := r.s.Tree
	base := uint32(len(t.nodes))
	for i, k := range l.added {
		k.ID = base + uint32(i)
	}
	t.nodes = append(t.nodes, l.added...)
	n.children = l.kids
	if len(l.d.links) > 0 && t.linkTargets == nil {
		t.linkTargets = map[uint32]string{}
	}
	for _, lt := range l.d.links {
		t.linkTargets[lt.node.ID] = lt.target
	}
	p, d := &l.p, &l.d
	p.size += d.size
	p.alloc += d.alloc
	p.files += d.nfiles
	p.dirs += int64(len(d.sub)) + d.ncloud
	for q := n; q != nil; q = q.Parent {
		q.size.Add(p.size)
		q.alloc.Add(p.alloc)
		q.files.Add(p.files)
		q.dirs.Add(p.dirs)
	}
	for _, k := range l.added {
		r.mark(k)
	}
	if p.changed || len(l.added) > 0 || p.size != 0 || p.alloc != 0 || p.files != 0 || p.dirs != 0 {
		r.mark(n)
	}
	for _, sub := range d.sub {
		r.fresh[sub.node] = true
	}
}

// drop removes the child c from the tree's totals and marks it removed;
// the caller leaves it out of its parent's children.
func (r *refresher) drop(p *patch, c *Node) {
	p.drop(c)
	c.setFlag(flagRemoved)
	r.s.Tree.forget(c, func(n *Node) {
		if took := r.s.forgotten(n); took != nil {
			r.mark(took)
		}
	})
	if len(r.removed) < maxRefreshIDs {
		r.removed = append(r.removed, c.ID)
	}
}

// mark records n and the folders above it, the root left out, as changed.
func (r *refresher) mark(n *Node) {
	for q := n; q != nil && q.Parent != nil; q = q.Parent {
		if r.changed[q.ID] || len(r.changed) >= maxRefreshIDs {
			return
		}
		r.changed[q.ID] = true
	}
}

// update brings the existing child c up to date with its listing entry e
// and reports whether it stays; false means e is something else now (a
// file became a folder, a folder a link…) and c must be replaced. Caller
// holds t.mu for writing.
func (r *refresher) update(p *patch, c *Node, e *entry, it item, excluded bool) bool {
	f := c.flags.Load()
	var same bool
	switch {
	case f&flagExcluded != 0 || excluded:
		same = f&flagExcluded != 0 && excluded && e.dir && !e.link
	case f&(flagLink|flagFollowed) != 0:
		same = r.updateLink(c, e, it)
	case f&flagDir == 0:
		same = !e.dir && !e.link
		if same {
			r.updateFile(p, c, e, it.path)
		}
	default:
		same = r.sameDir(f, e, it)
	}
	if !same {
		return false
	}
	if f&flagDir != 0 {
		c.mtime.Store(e.mtime) // a folder's own time: not worth a highlight
	}
	if e.hidden != (f&flagHidden != 0) {
		if e.hidden {
			c.setFlag(flagHidden)
		} else {
			c.flags.And(^flagHidden)
		}
		r.mark(c)
	}
	return true
}

// updateLink brings the link c up to date with e, or reports false if e
// is no link (and no firmlinked folder) any more, or is a followed link
// that points elsewhere now: its subtree is the old target's (drop
// releases that target, before the new node claims one).
func (r *refresher) updateLink(c *Node, e *entry, it item) bool {
	t := r.s.Tree
	if _, firm := r.s.firmlinks[filepath.Join(it.path, e.name)]; !e.link && !firm {
		return false
	}
	if c.has(flagFollowed) && e.target != t.linkTargets[c.ID] {
		return false
	}
	if e.link && e.target != "" && t.linkTargets[c.ID] != e.target {
		if t.linkTargets == nil {
			t.linkTargets = map[uint32]string{}
		}
		t.linkTargets[c.ID] = e.target
		r.mark(c)
	}
	return true
}

// sameDir reports whether the folder entry e is what the scanner made of
// the folder with flags f: read, cloud-only or a mount point.
func (r *refresher) sameDir(f uint32, e *entry, it item) bool {
	s := r.s
	if !e.dir || e.link {
		return false
	}
	path := filepath.Join(it.path, e.name)
	if _, firm := s.firmlinks[path]; firm {
		return true // shown as a mount point or link where its data is counted
	}
	cloud := e.cloud && !s.opts.ReadCloud
	if cloud != (f&flagCloud != 0) {
		return false
	}
	if cloud {
		return true
	}
	dev := e.dev
	if dev == 0 {
		dev = it.dev
	}
	return s.stopAt(it.dev, dev, path) == (f&flagMount != 0)
}

// updateFile brings the file c, in the folder dir, up to date with its
// listing entry e.
func (r *refresher) updateFile(p *patch, c *Node, e *entry, dir string) {
	oldSize, oldAlloc := c.size.Load(), c.alloc.Load()
	size, alloc := e.size, e.alloc
	switch {
	case size == oldSize && e.mtime == c.MTime():
		// Unchanged: keep what the scan counted, which knows about hard
		// links (counted once) and may come from the MFT, unless only the
		// allocation changed: a cloud file freed or downloaded, a file
		// compressed or made sparse. A node allocating nothing may be a
		// further hard link, which stays at nothing.
		alloc = oldAlloc
		switch {
		case c.has(flagLinked):
			// A further hard link takes over the data if its carrier left
			// the tree.
			if r.takeOver(c, e, dir) {
				alloc = e.alloc
			}
		case oldAlloc != 0 && e.nlink > 1 && !r.s.hard.see(linkKey{e.dev, e.ino}, c, nil):
			// Linked since the scan to a file counted in full meanwhile.
			alloc = 0
			c.setFlag(flagLinked)
		case oldAlloc != 0 && e.alloc != oldAlloc,
			e.cloud != c.has(flagCloud) && (oldAlloc != 0 || e.cloud || !r.isLink(e, dir)):
			alloc = e.alloc
			setNoData(c, e)
		}
	case oldAlloc == 0 && r.isLink(e, dir):
		// A hard link whose data is counted elsewhere. The Windows
		// listing has no link count: the file is asked, only for files
		// that were counted as such a link (or as allocating nothing).
		alloc = 0
		if c.has(flagLinked) && r.takeOver(c, e, dir) {
			alloc = e.alloc
		}
	default:
		c.flags.And(^flagLinked)
		setNoData(c, e)
	}
	if cloud := e.cloud; cloud != c.has(flagCloud) {
		if cloud {
			c.setFlag(flagCloud)
		} else {
			c.flags.And(^flagCloud)
		}
		r.mark(c)
	}
	if size == oldSize && alloc == oldAlloc && e.mtime == c.MTime() {
		return
	}
	c.size.Store(size)
	c.alloc.Store(alloc)
	c.mtime.Store(e.mtime)
	p.size += size - oldSize
	p.alloc += alloc - oldAlloc
	r.mark(c)
}

// takeOver tells the tree's hard links that the further link c is listed
// again with the entry e, and reports whether c now carries the file's
// data (its carrier left the tree): then it is no further link any more.
func (r *refresher) takeOver(c *Node, e *entry, dir string) bool {
	var key linkKey
	switch {
	case e.nlink > 1 && e.ino != 0:
		key = linkKey{e.dev, e.ino}
	case e.ino != 0 && r.vol.linksByID(dir):
		key = linkKey{0, e.ino}
	default:
		return false
	}
	if !r.s.hard.relisted(key, c) {
		return false
	}
	c.flags.And(^flagLinked)
	return true
}

// setNoData sets flagNoData on the file c as its listing entry e says.
func setNoData(c *Node, e *entry) {
	if e.alloc == 0 && e.size > 0 && !e.cloud && !e.linked {
		c.setFlag(flagNoData)
	} else {
		c.flags.And(^flagNoData)
	}
}

// isLink reports whether the file entry e in dir has more than one link.
func (r *refresher) isLink(e *entry, dir string) bool {
	return e.nlink > 1 || e.nlink == 0 && !e.cloud && r.linkCount(dir, e.name) > 1
}

// linkCount returns the link count of the file name in dir, as prepare
// found it out, or else from the file.
func (r *refresher) linkCount(dir, name string) uint32 {
	if now, ok := r.nows[name]; ok {
		return now.nlink
	}
	return linkCount(filepath.Join(dir, name))
}

// scanNew scans new folders in full, several at a time, the way the scan
// does: readDir adds each listing to the tree and its totals.
func (r *refresher) scanNew(subs []item) {
	if len(subs) == 0 {
		return
	}
	s := r.s
	q := &queue{items: subs}
	q.cond = sync.NewCond(&q.mu)
	workers := min(max(s.opts.Workers, 1), 8)
	var wg, listers sync.WaitGroup
	for range workers {
		wg.Go(func() {
			l := startLister(r.list, r.vol, s.stuckKey, &listers)
			defer l.close()
			for {
				it, ok := q.pop()
				if !ok {
					return
				}
				if s.ctx.Err() == nil {
					r.listed.Add(1)
					q.push(s.readDir(it, l))
				}
				q.finish()
			}
		})
	}
	wg.Wait()
}

// Nearest returns id if its node is in the tree, else the nearest folder
// above it that is (after a refresh or Remove took the node away), or the
// root for an unknown ID.
func (t *Tree) Nearest(id uint32) uint32 {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if int(id) >= len(t.nodes) {
		return t.Root.ID
	}
	for n := t.nodes[id]; n != nil; n = n.Parent {
		if t.lookup(n.ID) != nil {
			return n.ID
		}
	}
	return t.Root.ID
}
