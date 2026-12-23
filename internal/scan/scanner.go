package scan

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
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
	ElapsedMs  int64  `json:"elapsedMs"`
	Done       bool   `json:"done"`
	Cancelled  bool   `json:"cancelled"`
	Current    string `json:"current"`
}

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

	files, dirs, bytes, alloc, errs atomic.Int64
	current                         atomic.Pointer[string]
	start                           time.Time
	elapsed                         atomic.Int64 // set when stopped, in ms
	stopOnce                        sync.Once
	done                            chan struct{} // finished or cancelled
	idle                            chan struct{} // all workers returned

	linkMu sync.Mutex
	links  map[[2]uint64]struct{} // hard links already counted (dev, ino)
}

type item struct {
	node *Node
	path string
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
	if opts.list == nil {
		opts.list = listDir
		if opts.StdLister {
			opts.list = listDirStd
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Scan{
		Tree:       newTree(abs),
		Generation: generation,
		opts:       opts,
		vol:        newVolInfo(abs),
		ctx:        ctx,
		cancel:     cancel,
		start:      time.Now(),
		done:       make(chan struct{}),
		idle:       make(chan struct{}),
		links:      make(map[[2]uint64]struct{}),
	}
	s.Tree.Root.MTime = fi.ModTime().Unix()
	s.rootDev = devOf(fi)
	s.dataDev, s.firmlinks = macDataVolume(s.rootDev)
	s.q = newQueue(item{node: s.Tree.Root, path: abs})

	var wg sync.WaitGroup
	for range opts.Workers {
		wg.Go(func() {
			for {
				it, ok := s.q.pop()
				if !ok {
					return
				}
				if s.ctx.Err() == nil {
					s.scanDir(it)
				}
				s.q.finish()
			}
		})
	}
	go func() {
		wg.Wait()
		s.stop()
		close(s.idle)
	}()
	return s, nil
}

// stop records the elapsed time and closes Done, once.
func (s *Scan) stop() {
	s.stopOnce.Do(func() {
		s.elapsed.Store(time.Since(s.start).Milliseconds())
		close(s.done)
	})
}

// Cancel stops the scan; what was read so far stays queryable. It takes
// effect at once: a worker stuck in a slow call (a stalled network share)
// finishes in the background and its result is dropped.
func (s *Scan) Cancel() {
	s.cancel()
	s.q.close()
	s.stop()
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
		ElapsedMs:  time.Since(s.start).Milliseconds(),
	}
	select {
	case <-s.done:
		p.Done = true
		p.Cancelled = s.ctx.Err() != nil
		p.ElapsedMs = s.elapsed.Load()
	default:
		if c := s.current.Load(); c != nil {
			p.Current = *c
		}
	}
	return p
}

func (s *Scan) scanDir(it item) {
	dir := it.node
	s.current.Store(&it.path)

	entries, err := s.opts.list(it.path, s.vol)
	if s.ctx.Err() != nil {
		return // cancelled while listing: Progress already reported the totals
	}
	if err != nil {
		dir.setFlag(flagErr)
		s.errs.Add(1)
	}

	tags, covered := s.match(it, entries)
	kids := make([]*Node, 0, len(entries))
	var sub []item
	var links []linkTarget
	var size, alloc, nfiles int64
	for i := range entries {
		e := &entries[i]
		n := &Node{Name: e.name, Parent: dir, MTime: e.mtime}
		if tags != nil && !e.link {
			n.setTag(tags[i])
		}
		switch {
		case e.link:
			// Symlinks and junctions are listed but never followed, so nothing
			// is counted twice and loops are impossible.
			n.setFlag(flagLink)
			if target, err := os.Readlink(filepath.Join(it.path, e.name)); err == nil {
				links = append(links, linkTarget{n, target})
			}
		case e.dir:
			path := filepath.Join(it.path, n.Name)
			if source, ok := s.firmlinks[path]; ok {
				s.skipFirmlinked(n, source, &links)
				break
			}
			n.setFlag(flagDir)
			if s.opts.OneFileSystem && s.otherFS(e.dev) {
				n.setFlag(flagMount)
			} else {
				sub = append(sub, item{n, path, covered || n.tag() != 0})
			}
		default:
			if e.nlink > 1 && !s.firstLink(e.dev, e.ino) {
				e.alloc = 0 // a hard link to data already counted
			}
			n.size.Store(e.size)
			n.alloc.Store(e.alloc)
			size += e.size
			alloc += e.alloc
			nfiles++
		}
		kids = append(kids, n)
	}
	s.Tree.attach(dir, kids)
	s.Tree.setLinkTargets(links)

	ndirs := int64(len(sub))
	for p := dir; p != nil; p = p.Parent {
		p.size.Add(size)
		p.alloc.Add(alloc)
		p.files.Add(nfiles)
		p.dirs.Add(ndirs)
	}
	s.files.Add(nfiles)
	s.dirs.Add(ndirs)
	s.bytes.Add(size)
	s.alloc.Add(alloc)
	s.q.push(sub)
}

// otherFS reports whether a directory on dev is a mount point to stop at.
func (s *Scan) otherFS(dev uint64) bool {
	return dev != s.rootDev && (s.dataDev == 0 || dev != s.dataDev)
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

func (s *Scan) firstLink(dev, ino uint64) bool {
	key := [2]uint64{dev, ino}
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	if _, seen := s.links[key]; seen {
		return false
	}
	s.links[key] = struct{}{}
	return true
}

// entry is one directory entry as returned by a platform lister.
type entry struct {
	name            string
	size, alloc     int64
	mtime           int64
	dev, ino, nlink uint64
	dir, link       bool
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
		fi, ierr := d.Info()
		if ierr != nil {
			continue
		}
		e := entry{name: d.Name(), mtime: fi.ModTime().Unix()}
		switch {
		case fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0:
			e.link = true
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
