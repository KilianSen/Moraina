package scan

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"moraina/internal/patterns"
)

// Options tune a scan.
type Options struct {
	// Workers is the number of directories read in parallel. 0 picks a default.
	Workers int
	// OneFileSystem stops the scan at mount points (Linux and macOS).
	OneFileSystem bool
	// StdLister uses the portable standard-library directory lister instead
	// of the platform one (for benchmarking).
	StdLister bool
	// Method picks how the tree is read: by listing folders, or (on
	// Windows, as administrator, on a local NTFS volume) from the master file
	// table. The default, MethodAuto, uses the MFT when it can. See mft.go.
	Method Method
	// Exclude skips the files and folders it matches; nil skips nothing.
	// Excluded folders are listed, marked, but not read or counted;
	// excluded files are left out.
	Exclude *Excluder
	// FollowLinks descends into symbolic links and junctions to folders
	// outside the scanned folder (see follower).
	FollowLinks bool
	// ReadCloud descends into folders whose listing is only in the cloud,
	// which downloads it; by default they are left unread.
	ReadCloud bool
	// Rules tags cleanup matches; nil uses patterns.Default().
	Rules *patterns.Matcher

	list lister // set by Start; tests replace it to simulate slow directories
}

type lister func(path string, v *volInfo) ([]entry, error)

// Progress is a snapshot of a running or finished scan.
type Progress struct {
	Generation int    `json:"generation"`
	RootPath   string `json:"rootPath"`
	Files      int64  `json:"files"`
	Dirs       int64  `json:"dirs"`
	Bytes      int64  `json:"bytes"`
	Alloc      int64  `json:"alloc"`
	Errors     int64  `json:"errors"`
	// Denied counts the folders of Errors that could not be read for lack
	// of permission (access denied), as opposed to I/O errors or folders
	// that vanished during the scan.
	Denied    int64  `json:"denied"`
	ElapsedMs int64  `json:"elapsedMs"`
	Done      bool   `json:"done"`
	Cancelled bool   `json:"cancelled"`
	Current   string `json:"current"`
	// Method is how the tree is read: "listing" (folder by folder) or "mft"
	// (from the NTFS master file table, much faster).
	Method string `json:"method"`
	// Snapshot is set for a scan read back from a saved snapshot.
	Snapshot *Origin `json:"snapshot,omitempty"`
	// Memory estimates the memory the tree takes, in bytes.
	Memory int64 `json:"memory"`
}

// BytesPerNode estimates the memory a node of the tree takes with its name
// and index entry, measured on a tree of 1M nodes (about 140 bytes).
const BytesPerNode = 140

// Scan is one scan of a directory tree.
type Scan struct {
	Tree       *Tree
	Generation int

	opts    Options
	vol     *volInfo
	rootDev uint64
	// dataDev and firmlinks make a scan of the macOS system volume include
	// the data volume exactly once; see macDataVolume.
	dataDev   uint64
	firmlinks map[string]string
	ctx       context.Context
	cancel    context.CancelFunc
	q         *queue

	files, dirs, bytes, alloc, errs, denied atomic.Int64
	current                                 atomic.Pointer[string]
	start                                   time.Time
	elapsed                                 atomic.Int64 // set when stopped, in ms
	stopOnce                                sync.Once
	cancelled                               bool          // cancelled before it finished; set before done is closed
	done                                    chan struct{} // finished or cancelled
	idle                                    chan struct{} // all workers and their listing calls returned

	// pseudo holds the mount points of kernel filesystems (proc, sysfs, …)
	// that are never descended into, even when crossing filesystems.
	pseudo map[string]bool
	// binds holds the mount points of bind mounts (Linux), which show a
	// part of a filesystem mounted elsewhere: never descended into, so
	// nothing is counted twice.
	binds map[string]bool

	hard hardLinks // files with several links; see links.go

	deniedMu    sync.Mutex
	deniedPaths []string // the first maxDeniedPaths folders denied

	mft      mftState     // see mft.go
	origin   *Origin      // set for a scan read back from a snapshot; see Loaded
	follower follower     // with FollowLinks
	refresh  refreshState // live refresh after the scan; see refresh.go
	stuckKey string       // the volume listing calls left behind are counted by; see stuck.go
}

// idleDelay, set by tests through SetIdleDelay, holds Idle back after Done
// as a slow lister returning late would.
var idleDelay atomic.Int64

// SetIdleDelay makes every listing scan close Idle d after Done. For tests
// only: callers of Live and Refresh must not assume Idle follows at once.
func SetIdleDelay(d time.Duration) { idleDelay.Store(int64(d)) }

// maxDeniedPaths is how many denied folders a scan remembers by path.
const maxDeniedPaths = 20

type item struct {
	node *Node
	path string
	dev  uint64 // the device the directory is on
	// covered is set inside a directory a cleanup rule matched: the
	// outermost match wins, so nothing below it is matched again.
	covered bool
}

// Start begins scanning root in the background.
func Start(root string, generation int, opts Options) (*Scan, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	// On Windows the volume is known from the path: refuse a share that
	// still holds too many calls of cancelled scans before opening it.
	key := stuckKey(abs, 0)
	if _, err := stuckBudget(key, abs, 1); err != nil {
		return nil, err
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", abs)
	}
	if opts.Workers <= 0 {
		opts.Workers = min(max(8, 2*runtime.NumCPU()), 64)
	}
	if key == "" {
		key = stuckKey(abs, devOf(fi))
	}
	if opts.Workers, err = stuckBudget(key, abs, opts.Workers); err != nil {
		return nil, err
	}
	testLister := opts.list != nil
	if opts.list == nil {
		opts.list = listDir
		if opts.StdLister {
			opts.list = listDirStd
		}
	}
	if opts.Rules == nil {
		opts.Rules = patterns.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Scan{
		Tree:       newTreeWith(abs, opts.Rules),
		Generation: generation,
		opts:       opts,
		vol:        newVolInfo(abs),
		ctx:        ctx,
		cancel:     cancel,
		start:      time.Now(),
		done:       make(chan struct{}),
		idle:       make(chan struct{}),
		stuckKey:   key,
	}
	s.Tree.Root.mtime.Store(fi.ModTime().Unix())
	s.rootDev = devOf(fi)
	var firmlinks map[string]string
	s.dataDev, firmlinks = macDataVolume(s.rootDev)
	s.firmlinks = firmlinksUnder(abs, firmlinks)
	if !opts.OneFileSystem {
		s.pseudo = pseudoMounts()
	}
	s.binds = bindMounts()
	s.q = newQueue(item{node: s.Tree.Root, path: abs, dev: s.rootDev})

	if ok, err := s.startMFT(abs, testLister); err != nil {
		cancel()
		return nil, err
	} else if ok {
		return s, nil
	}
	s.startListing()
	return s, nil
}

// startListing reads the tree folder by folder with the platform lister.
func (s *Scan) startListing() {
	// Each worker hands its listing calls to a goroutine of its own. When
	// the scan is cancelled while a call hangs (a dead network share), the
	// worker returns at once and only that goroutine stays blocked, holding
	// a path but not the tree, which can then be freed.
	workers, listers := new(sync.WaitGroup), new(sync.WaitGroup)
	for range s.opts.Workers {
		workers.Go(func() {
			l := startLister(s.opts.list, s.vol, s.stuckKey, listers)
			defer l.close()
			for {
				it, ok := s.q.pop()
				if !ok {
					return
				}
				if s.ctx.Err() == nil {
					s.scanDir(it, l)
				}
				s.q.finish()
			}
		})
	}
	idle := s.idle
	go func() {
		workers.Wait()
		s.endLinks()
		s.stop(false) // before Idle, so a scan that is idle is also done
		listers.Wait()
		if d := idleDelay.Load(); d > 0 {
			time.Sleep(time.Duration(d))
		}
		close(idle)
	}()
}

// firmlinksUnder keeps the firmlinks whose path lies inside the scan root:
// only their targets are counted elsewhere in this scan. Scanning a parent
// of the data volume such as /System must count the data behind the
// others where it is. The "" entry (skip the whole data volume, see
// macDataVolume) is kept only for a scan of "/".
func firmlinksUnder(root string, links map[string]string) map[string]string {
	out := map[string]string{}
	for target, source := range links {
		if source == "" && root == "/" || source != "" && inside(root, source) {
			out[target] = source
		}
	}
	return out
}

// inside reports whether path is root or lies below it.
func inside(root, path string) bool {
	if root == path {
		return true
	}
	if !strings.HasSuffix(root, string(filepath.Separator)) {
		root += string(filepath.Separator)
	}
	return strings.HasPrefix(path, root)
}

// stop records the elapsed time and closes Done, once. cancelled says
// whether it was Cancel that stopped the scan before it finished.
func (s *Scan) stop(cancelled bool) {
	s.stopOnce.Do(func() {
		s.cancelled = cancelled
		s.elapsed.Store(time.Since(s.start).Milliseconds())
		close(s.done)
	})
}

// Cancel stops the scan; what was read so far stays queryable. It takes
// effect at once: a worker stuck in a slow call (a stalled network share)
// finishes in the background and its result is dropped. Cancelling a
// finished scan changes nothing.
func (s *Scan) Cancel() {
	s.stop(true) // first, so that a scan finishing meanwhile counts as finished
	s.cancel()
	s.q.close()
}

// Done is closed when the scan has finished or was cancelled. After a
// cancel, results of directories still being read are dropped, so the
// totals stay as reported (a directory that was already being added to
// the tree at that moment may still complete).
func (s *Scan) Done() <-chan struct{} { return s.done }

// Idle is closed when all workers have returned. After Cancel this can be
// much later than Done if a worker is stuck in a slow system call.
func (s *Scan) Idle() <-chan struct{} { return s.idle }

// Progress returns a snapshot of the scan's counters.
func (s *Scan) Progress() Progress {
	p := Progress{
		Generation: s.Generation,
		RootPath:   s.Tree.RootPath,
		Files:      s.files.Load(),
		Dirs:       s.dirs.Load(),
		Bytes:      s.bytes.Load(),
		Alloc:      s.alloc.Load(),
		Errors:     s.errs.Load(),
		Denied:     s.denied.Load(),
		ElapsedMs:  time.Since(s.start).Milliseconds(),
		Method:     s.mft.methodName(),
		Snapshot:   s.origin,
	}
	p.Memory = (p.Files + p.Dirs + 1) * BytesPerNode
	select {
	case <-s.done:
		p.Done = true
		p.Cancelled = s.cancelled
		p.ElapsedMs = s.elapsed.Load()
	default:
		if c := s.current.Load(); c != nil {
			p.Current = *c
		}
	}
	return p
}

// listResult is what a listing call returned.
type listResult struct {
	entries []entry
	err     error
}

// listerHandle runs the listing calls of one worker on its own goroutine.
type listerHandle struct {
	req  chan string
	res  chan listResult
	vol  *volInfo // what the listings are for
	call *listCall
}

// startLister starts the goroutine of a worker's listing calls, on a
// volume known by key to the count of calls left behind (stuck.go).
func startLister(list lister, vol *volInfo, key string, wg *sync.WaitGroup) *listerHandle {
	l := &listerHandle{req: make(chan string), res: make(chan listResult, 1), vol: vol, call: &listCall{key: key}}
	req, res, call := l.req, l.res, l.call
	wg.Go(func() {
		// Locked to its thread, which a call left behind is cancelled on.
		call.thread = lockThread()
		defer unlockThread(call.thread)
		for path := range req {
			call.begin()
			entries, err := list(path, vol)
			call.end()
			res <- listResult{entries, err} // buffered: never blocks
		}
	})
	return l
}

func (l *listerHandle) close() { close(l.req) }

// list lists path, or gives up when the scan is cancelled.
func (s *Scan) list(l *listerHandle, path string) (listResult, bool) {
	l.req <- path
	select {
	case r := <-l.res:
		return r, s.ctx.Err() == nil
	case <-s.ctx.Done():
		l.call.abandon()
		return listResult{}, false
	}
}

func (s *Scan) scanDir(it item, l *listerHandle) {
	s.q.push(s.readDir(it, l))
}

// readDir lists the directory it, adds its entries to the tree and returns
// the subdirectories to descend into (nil if the scan was cancelled).
func (s *Scan) readDir(it item, l *listerHandle) []item {
	dir := it.node
	s.current.Store(&it.path)

	r, ok := s.list(l, it.path)
	if !ok {
		return nil // cancelled while listing: Progress already reported the totals
	}
	entries, err := r.entries, r.err
	if err != nil {
		dir.setFlag(flagErr)
		s.errs.Add(1)
		if IsPermission(err) {
			dir.setFlag(flagDenied)
			s.addDenied(it.path)
		}
	}

	tags, covered := s.match(it, entries)
	d := dirResult{kids: make([]*Node, 0, len(entries))}
	ex := s.opts.Exclude
	var excluded []bool
	if ex != nil {
		exHere := ex.inDir(it.path)
		excluded = make([]bool, len(entries))
		for i := range entries {
			excluded[i] = ex.match(exHere, entries[i].name)
		}
	}
	// Hard links are counted once among the entries that are not
	// excluded (on Windows; elsewhere addEntry does it).
	l.vol.countLinks(it.path, entries, func(i int) bool { return len(excluded) > i && excluded[i] })
	var notes []linkNote
	track := l.vol.tracksLinks(it.path)
	for i := range entries {
		e := &entries[i]
		n := newNode(e.name, dir, e.mtime)
		if e.hidden {
			n.setFlag(flagHidden)
		}
		if len(excluded) > i && excluded[i] {
			if !e.dir || e.link {
				continue // excluded files and links are left out
			}
			n.setFlag(flagDir | flagExcluded)
			d.kids = append(d.kids, n)
			continue
		}
		if tags != nil && !e.link {
			n.setTag(tags[i])
		}
		s.addEntry(&d, it, covered, n, e)
		d.kids = append(d.kids, n)
		if track && e.ino != 0 && !e.dir && !e.link {
			notes = append(notes, linkNote{e.ino, n, e.linked})
		}
	}
	if s.ctx.Err() != nil || !s.Tree.attach(dir, d.kids) {
		s.discard(d.kids)
		return nil
	}
	l.vol.noteLinks(notes)
	s.Tree.setLinkTargets(d.links)

	ndirs := int64(len(d.sub)) + d.ncloud
	s.Tree.addUp(dir, d.size, d.alloc, d.nfiles, ndirs)
	s.files.Add(d.nfiles)
	s.dirs.Add(ndirs)
	s.bytes.Add(d.size)
	s.alloc.Add(d.alloc)
	return d.sub
}

// discard lets go of the nodes of a listing that is not added to the tree
// (the scan was cancelled, or the folder removed meanwhile): nothing more
// is read below it, the links followed there hold their targets no more,
// nor do the files there carry the data of other links.
func (s *Scan) discard(kids []*Node) {
	for _, k := range kids {
		if k.has(flagFollowed) {
			s.release(k)
		}
		if !k.IsDir() {
			s.hard.discard(k)
		}
	}
}

// IsPermission reports whether err means access was denied:
// ERROR_ACCESS_DENIED on Windows, EACCES or EPERM on Unix.
func IsPermission(err error) bool {
	return errors.Is(err, fs.ErrPermission)
}

// addDenied counts a folder that could not be read for lack of permission.
func (s *Scan) addDenied(path string) {
	if s.denied.Add(1) > maxDeniedPaths {
		return
	}
	s.deniedMu.Lock()
	s.deniedPaths = append(s.deniedPaths, path)
	s.deniedMu.Unlock()
}

// readable tells the counts of folders that could not be read that the
// folder n at path, which could not be read, is readable now or gone.
func (s *Scan) readable(n *Node, path string) {
	if n.has(flagErr) {
		decrement(&s.errs)
	}
	if n.has(flagDenied) {
		decrement(&s.denied)
		s.deniedMu.Lock()
		if i := slices.Index(s.deniedPaths, path); i >= 0 {
			s.deniedPaths = slices.Delete(s.deniedPaths, i, i+1)
		}
		s.deniedMu.Unlock()
	}
	n.flags.And(^(flagErr | flagDenied))
}

// decrement takes one from a, not below 0.
func decrement(a *atomic.Int64) {
	for v := a.Load(); v > 0 && !a.CompareAndSwap(v, v-1); v = a.Load() {
	}
}

// DeniedPaths returns up to limit of the first folders that could not be
// read for lack of permission, in the order they were met.
func (s *Scan) DeniedPaths(limit int) []string {
	s.deniedMu.Lock()
	defer s.deniedMu.Unlock()
	n := min(max(limit, 0), len(s.deniedPaths))
	return append(make([]string, 0, n), s.deniedPaths[:n]...)
}

// dirResult collects what scanDir found in one directory.
type dirResult struct {
	kids                        []*Node
	sub                         []item // directories to descend into
	links                       []linkTarget
	size, alloc, nfiles, ncloud int64
	// follows holds what was decided for links before the tree was
	// locked (a live refresh; see refresher.prepare), by name.
	follows map[string]followed
}

// follow is Scan.follow, unless where the link leads was found out
// already (follows): then it only claims the target for n.
func (d *dirResult) follow(s *Scan, it item, n *Node) (target string, dev uint64, ok bool) {
	if f, ok := d.follows[n.Name]; ok {
		if !s.claim(n, f) {
			return "", 0, false
		}
		return f.target, f.dev, true
	}
	return s.follow(it, n)
}

// addEntry sets up n for the listing entry e of the directory it.
func (s *Scan) addEntry(d *dirResult, it item, covered bool, n *Node, e *entry) {
	switch {
	case e.link:
		if e.target != "" {
			d.links = append(d.links, linkTarget{n, e.target})
		}
		// Links are listed but not followed, so nothing is counted twice
		// and loops are impossible, unless FollowLinks makes sure of that.
		if s.opts.FollowLinks {
			if target, dev, ok := d.follow(s, it, n); ok {
				n.setFlag(flagDir | flagFollowed)
				// The target is read by its resolved path: on Windows that
				// tells listDir which volume's file IDs it lists.
				d.sub = append(d.sub, item{n, target, dev, covered})
				return
			}
		}
		n.setFlag(flagLink)
	case e.dir && e.cloud && !s.opts.ReadCloud:
		// Reading it would download its listing from the cloud.
		n.setFlag(flagDir | flagCloud)
		d.ncloud++
	case e.dir:
		path := filepath.Join(it.path, n.Name)
		if source, ok := s.firmlinks[path]; ok {
			s.skipFirmlinked(n, source, &d.links)
			return
		}
		n.setFlag(flagDir)
		dev := e.dev
		if dev == 0 {
			dev = it.dev // not known (not on Windows either, where it is always 0)
		}
		if s.stopAt(it.dev, dev, path) {
			n.setFlag(flagMount)
		} else {
			d.sub = append(d.sub, item{n, path, dev, covered || n.tag() != 0})
		}
	default:
		if e.cloud {
			n.setFlag(flagCloud)
		}
		// Nothing allocated before hard links are accounted for: the
		// file's data has no blocks of its own, whichever link it is.
		if e.alloc == 0 && e.size > 0 && !e.linked && !e.cloud {
			n.setFlag(flagNoData)
		}
		if e.nlink > 1 && !s.hard.see(linkKey{e.dev, e.ino}, n, e.carrier) {
			e.alloc, e.linked = 0, true // a hard link to data already counted
		}
		if e.linked {
			n.setFlag(flagLinked)
		}
		n.size.Store(e.size)
		n.alloc.Store(e.alloc)
		d.size += e.size
		d.alloc += e.alloc
		d.nfiles++
	}
}

// stopAt reports whether the scan stops at the directory path on dev, in a
// directory on parentDev: at mount points with OneFileSystem, and at kernel
// filesystems such as /proc (whose kcore claims 128 TiB) and bind mounts
// (Linux) always; and at a
// folder inside a followed link's target that is counted where another
// link to it was followed (see follower).
func (s *Scan) stopAt(parentDev, dev uint64, path string) bool {
	if s.binds[path] || s.follower.counted(path) {
		return true
	}
	if s.opts.OneFileSystem {
		return dev != s.rootDev && (s.dataDev == 0 || dev != s.dataDev)
	}
	return dev != parentDev && s.pseudo[path]
}

// skipFirmlinked records a directory of the macOS data volume that is
// already counted where its firmlink points (e.g. /Users), so it is not
// counted twice. It is shown as a link to that path; with no known path
// (see macDataVolume) as a mount point.
func (s *Scan) skipFirmlinked(n *Node, source string, links *[]linkTarget) {
	if source == "" {
		n.setFlag(flagDir | flagMount)
		return
	}
	n.setFlag(flagLink)
	*links = append(*links, linkTarget{n, source})
}

// entry is one directory entry as returned by a platform lister.
type entry struct {
	name            string
	target          string // where a link points, if known
	size, alloc     int64
	mtime           int64 // unix seconds, 0 if unknown
	dev, ino, nlink uint64
	dir, link       bool
	cloud           bool // a cloud placeholder; see flagCloud
	hidden          bool // see flagHidden
	// linked is set when alloc was cleared because another hard link of
	// the file was counted already.
	linked bool
	// carrier, found before a live refresh adds a new hard link, is the
	// node of another link of the file whose data the tree counts.
	carrier *Node
}

// linkNote tells which node a listed file with a file ID became (Windows),
// for working out the carriers of hard links once the scan is done.
type linkNote struct {
	ino    uint64
	n      *Node
	linked bool
}

// endLinks is called when a listing scan is done: the volume information
// hands over which nodes are links of which (Windows) and lets go of what
// it kept for counting them.
func (s *Scan) endLinks() {
	t := s.Tree
	t.mu.RLock()
	defer t.mu.RUnlock()
	s.vol.endScan(func(ino uint64, carrier, link uint32) {
		if int(carrier) >= len(t.nodes) || int(link) >= len(t.nodes) || carrier == 0 {
			return
		}
		c, l := t.nodes[carrier], t.nodes[link]
		if c.ID != carrier || l.ID != link || c.IsDir() || l.IsDir() {
			return
		}
		s.hard.add(linkKey{0, ino}, c, l)
	})
}

// listDirStd lists a directory with the standard library only. It is the
// portable baseline the platform listers are measured against.
func listDirStd(path string, _ *volInfo) ([]entry, error) {
	f, err := os.Open(path) //nolint:gosec // G304: reading arbitrary directories is the point of a disk scanner
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	des, err := f.ReadDir(-1)
	out := make([]entry, 0, len(des))
	for _, d := range des {
		e := entry{name: d.Name(), hidden: isDotHidden(d.Name())}
		fi, ierr := d.Info()
		switch {
		case errors.Is(ierr, fs.ErrNotExist):
			continue // vanished between listing and stat
		case ierr != nil:
			// Listed but not readable: keep what the listing knows and flag
			// the directory rather than have it look complete.
			err = cmp.Or(err, ierr)
			e.link = d.Type()&fs.ModeSymlink != 0
			e.dir = !e.link && d.IsDir()
			out = append(out, e)
			continue
		}
		e.mtime = fi.ModTime().Unix()
		e.hidden = stdHidden(e.name, fi)
		e.cloud = stdCloud(fi)
		switch {
		case fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0:
			e.link = true
			e.target, _ = os.Readlink(linkPath(filepath.Join(path, e.name)))
		case fi.IsDir():
			e.dir = true
			e.dev = devOf(fi)
		default:
			e.size, e.alloc = fi.Size(), fi.Size()
		}
		out = append(out, e)
	}
	return out, err
}

// queue is a LIFO work queue (depth-first keeps memory low) that knows when
// all work is finished: empty and no worker busy.
type queue struct {
	mu     sync.Mutex
	cond   *sync.Cond
	items  []item
	active int
	closed bool
}

func newQueue(first item) *queue {
	q := &queue{items: []item{first}}
	q.cond = sync.NewCond(&q.mu)
	return q
}

func (q *queue) pop() (item, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.items) == 0 && q.active > 0 && !q.closed {
		q.cond.Wait()
	}
	if q.closed || len(q.items) == 0 {
		q.closed = true
		q.cond.Broadcast()
		return item{}, false
	}
	it := q.items[len(q.items)-1]
	q.items = q.items[:len(q.items)-1]
	q.active++
	return it, true
}

func (q *queue) push(items []item) {
	if len(items) == 0 {
		return
	}
	q.mu.Lock()
	q.items = append(q.items, items...)
	q.mu.Unlock()
	q.cond.Broadcast()
}

func (q *queue) finish() {
	q.mu.Lock()
	q.active--
	if q.active == 0 && len(q.items) == 0 {
		q.cond.Broadcast()
	}
	q.mu.Unlock()
}

func (q *queue) close() {
	q.mu.Lock()
	q.closed = true
	q.items = nil
	q.mu.Unlock()
	q.cond.Broadcast()
}
