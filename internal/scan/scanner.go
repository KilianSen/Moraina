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
}

// Progress is a snapshot of a running or finished scan.
type Progress struct {
	Generation int    `json:"generation"`
	RootPath   string `json:"rootPath"`
	Files      int64  `json:"files"`
	Dirs       int64  `json:"dirs"`
	Bytes      int64  `json:"bytes"`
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
	ctx     context.Context
	cancel  context.CancelFunc
	q       *queue

	files, dirs, bytes, errs atomic.Int64
	current                  atomic.Pointer[string]
	start                    time.Time
	elapsed                  atomic.Int64 // set when finished, in ms
	done                     chan struct{}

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
		links:      make(map[[2]uint64]struct{}),
	}
	s.Tree.Root.MTime = fi.ModTime().Unix()
	s.rootDev = devOf(fi)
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
		s.elapsed.Store(time.Since(s.start).Milliseconds())
		close(s.done)
	}()
	return s, nil
}

// Cancel stops the scan; what was read so far stays queryable.
func (s *Scan) Cancel() {
	s.cancel()
	s.q.close()
}

// Done is closed when all workers have stopped.
func (s *Scan) Done() <-chan struct{} { return s.done }

// Progress returns a snapshot of the scan's counters.
func (s *Scan) Progress() Progress {
	p := Progress{
		Generation: s.Generation,
		RootPath:   s.Tree.RootPath,
		Files:      s.files.Load(),
		Dirs:       s.dirs.Load(),
		Bytes:      s.bytes.Load(),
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

	list := listDir
	if s.opts.StdLister {
		list = listDirStd
	}
	entries, err := list(it.path, s.vol)
	if err != nil {
		dir.setFlag(flagErr)
		s.errs.Add(1)
	}

	tags, covered := s.match(it, entries)
	kids := make([]*Node, 0, len(entries))
	var sub []item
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
		case e.dir:
			n.setFlag(flagDir)
			if s.opts.OneFileSystem && e.dev != s.rootDev {
				n.setFlag(flagMount)
			} else {
				sub = append(sub, item{n, filepath.Join(it.path, n.Name), covered || n.tag() != 0})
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
	s.q.push(sub)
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
