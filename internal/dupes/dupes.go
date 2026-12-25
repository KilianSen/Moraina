// Package dupes finds files with the same contents among the files of a
// scan. Files are compared by size first (from the scan, without reading
// anything), then by a hash of three 64 KiB pieces (start, middle, end),
// and only the files still alike after that are read in full. Hard links
// to one file are not duplicates of each other: they are folded into one
// entry. A file that changed since it was scanned is skipped.
//
// Hashes are SHA-256: on CPUs with SHA extensions it hashes at over
// 2 GB/s per core, faster than the disks it reads (internal/dupes
// BenchmarkHash), and unlike a fast non-cryptographic hash no two
// different files can be made to collide, so a group of "duplicates" the
// user deletes from never holds a file that only looked the same.
package dupes

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"moraina/internal/drive"
	"moraina/internal/scan"
)

// pieceSize is the size of each of the three pieces of the partial hash.
const pieceSize = 64 << 10

// Readers per volume, by what the volume is on: enough to keep an SSD's
// queue busy; one for a hard disk, whose head would otherwise seek between
// files read at once (and its files are read in path order, which keeps a
// folder's files, usually near each other, together); a few for network
// drives and devices the OS does not describe.
const (
	ssdReaders     = 8
	hddReaders     = 1
	localReaders   = 4
	networkReaders = 2
)

// mediaWait bounds how long Find waits to learn what a volume is on.
const mediaWait = 2 * time.Second

// mediaOf tells what kind of device the file at path is on (drive.Of),
// KindUnknown if the OS does not say within mediaWait. Tests replace it.
var mediaOf = func(path string) drive.Kind {
	ch := make(chan drive.Kind, 1)
	go func() {
		info, _ := drive.Of(path)
		ch <- info.Kind
	}()
	select {
	case k := <-ch:
		return k
	case <-time.After(mediaWait):
		return drive.KindUnknown
	}
}

// readersFor returns how many files of the volume of q are read at a time,
// and orders an HDD's queue by path.
func readersFor(q *queue) int {
	if q.network {
		return networkReaders
	}
	switch mediaOf(q.sample) {
	case drive.KindSSD:
		return ssdReaders
	case drive.KindHDD:
		slices.SortStableFunc(q.jobs[q.head:], func(a, b job) int { return cmp.Compare(a.st.f.Path, b.st.f.Path) })
		return hddReaders
	case drive.KindUnknown:
		// Virtual disks, RAID, some USB bridges: as for most disks.
	}
	return localReaders
}

// Options tune Find.
type Options struct {
	// Readers is how many files are read at a time per volume; 0 picks
	// by what the volume is on: 8 for an SSD, 1 for a hard disk, 2 for a
	// network drive, 4 when the OS does not say.
	Readers int
	// Cache keeps hashes between runs; nil for none.
	Cache *Cache
	// Progress, if set, is called from one goroutine every Interval while
	// Find runs, and once more with Done set when it ends.
	Progress func(Progress)
	// Interval between Progress calls; 0 means 200 ms.
	Interval time.Duration
}

// Progress tells how far Find is.
type Progress struct {
	// FilesHashed is how many reads (partial or full) are done, of
	// FilesQueued known so far: files that are alike after the partial
	// hash are queued again to be read in full.
	FilesHashed int `json:"filesHashed"`
	FilesQueued int `json:"filesQueued"`
	// BytesRead is how much was read from disk (cached hashes read none).
	BytesRead int64 `json:"bytesRead"`
	// Groups is how many groups of duplicates were confirmed so far, and
	// Wasted the space their extra copies take (logical size).
	Groups int   `json:"groups"`
	Wasted int64 `json:"wasted"`
	Done   bool  `json:"done"`
}

// Member is one file of a group. Links are other names of the same file
// (hard links) found in the scan: removing File alone frees nothing while
// they remain.
type Member struct {
	File  scan.DupFile
	Links []scan.DupFile
	// Clone numbers the set of members of the group that share all their
	// data blocks (APFS clones, Btrfs/XFS reflinks, ReFS block clones):
	// removing one frees nothing while another of the set stays. 0 for a
	// member in no set.
	Clone int
	// MayShare marks a member that shares blocks with some file outside
	// its set (a clone of a file elsewhere, a partial clone, a snapshot):
	// removing it may free nothing.
	MayShare bool
}

// Group is a set of files with the same contents, at least two.
type Group struct {
	Size  int64
	Files []Member
}

// Result is what Find found.
type Result struct {
	// Groups, most wasted space first.
	Groups []Group
	// Files skipped because they changed since the scan (or while being
	// read), could not be read, or turned out to be cloud placeholders.
	Changed    int
	Unreadable int
	Offline    int
	// Links is how many hard links were folded into another file's entry.
	Links    int
	Progress Progress
}

// identity names a file on its volume regardless of its path; ok is false
// when the file system gives no stable ID (some network shares). ino is
// the file ID, its second half the upper half of a 128-bit one (ReFS), 0
// elsewhere.
type identity struct {
	vol uint64
	ino [2]uint64
	ok  bool
}

// state is one candidate file as Find works through it.
type state struct {
	f       scan.DupFile
	id      identity
	mtimeNs int64
	ctimeNs int64
	partial [sha256.Size]byte
	full    [sha256.Size]byte
	hasFull bool
	skip    bool
	clone   cloneInfo
}

// sizeGroup is the candidates of one size. Its reads go to the volume
// queues; when the last one is done, the group moves on to the next stage.
type sizeGroup struct {
	size    int64
	files   []*state
	mu      sync.Mutex
	pending int
	// buckets holds, in the full stage, the files alike after the partial
	// hash, each bucket at least two different files.
	buckets [][]*state
	links   map[*state][]*state
}

type job struct {
	st   *state
	g    *sizeGroup
	full bool
}

type finder struct {
	ctx    context.Context
	opts   Options
	queues map[string]*queue

	outstanding atomic.Int64
	hashed      atomic.Int64
	queued      atomic.Int64
	bytes       atomic.Int64

	mu         sync.Mutex
	groups     []Group
	wasted     int64
	changed    int
	unreadable int
	offline    int
	links      int
}

// Find compares the contents of the files, which must be the candidates of
// scan.Tree.DupCandidates (every size shared by at least two of them; any
// other file is never read). It stops when ctx is done and returns what it
// confirmed until then with ctx's error.
func Find(ctx context.Context, files []scan.DupFile, opts Options) (Result, error) {
	f := &finder{ctx: ctx, opts: opts, queues: map[string]*queue{}}
	groups := map[int64]*sizeGroup{}
	var order []*sizeGroup
	for _, file := range files {
		g := groups[file.Size]
		if g == nil {
			g = &sizeGroup{size: file.Size}
			groups[file.Size] = g
			order = append(order, g)
		}
		g.files = append(g.files, &state{f: file})
	}
	// Largest first, so the groups that matter most show up first.
	slices.SortFunc(order, func(a, b *sizeGroup) int { return cmp.Compare(b.size, a.size) })
	var initial []job
	for _, g := range order {
		if len(g.files) < 2 {
			continue
		}
		g.pending = len(g.files)
		for _, st := range g.files {
			initial = append(initial, job{st: st, g: g})
		}
	}

	stopProgress := f.reportProgress()
	if len(initial) > 0 {
		f.outstanding.Store(int64(len(initial)))
		f.queued.Store(int64(len(initial)))
		for _, j := range initial {
			f.queueFor(j.st.f.Path).push(j, false)
		}
		var wg sync.WaitGroup
		for _, q := range f.queues {
			readers := opts.Readers
			if readers <= 0 {
				readers = readersFor(q)
			}
			for range readers {
				wg.Go(func() { f.work(q) })
			}
		}
		stop := context.AfterFunc(ctx, f.closeQueues)
		wg.Wait()
		stop()
	}
	final := stopProgress()

	f.mu.Lock()
	defer f.mu.Unlock()
	res := Result{
		Groups: f.groups, Changed: f.changed, Unreadable: f.unreadable, Offline: f.offline,
		Links: f.links, Progress: final,
	}
	slices.SortFunc(res.Groups, func(a, b Group) int {
		if c := cmp.Compare(wastedOf(b), wastedOf(a)); c != 0 {
			return c
		}
		return cmp.Compare(a.Files[0].File.ID, b.Files[0].File.ID)
	})
	return res, ctx.Err()
}

// wastedOf is the logical size removing all copies but one would free:
// clones of each other count once, and copies that may share their blocks
// with other files count as freeing nothing.
func wastedOf(g Group) int64 {
	sets := make([]int, len(g.Files))
	may := make([]bool, len(g.Files))
	space := make([]int64, len(g.Files))
	for i, m := range g.Files {
		sets[i], may[i], space[i] = m.Clone, m.MayShare, g.Size
	}
	return Reclaimable(sets, may, space)
}

// queueFor returns the queue of the volume path is on. Called before the
// workers start.
func (f *finder) queueFor(path string) *queue {
	v := volumeOf(path)
	q := f.queues[v]
	if q == nil {
		q = newQueue(isNetwork(v))
		q.sample = path
		f.queues[v] = q
	}
	return q
}

func (f *finder) closeQueues() {
	for _, q := range f.queues {
		q.close()
	}
}

func (f *finder) snapshot() Progress {
	f.mu.Lock()
	groups, wasted := len(f.groups), f.wasted
	f.mu.Unlock()
	return Progress{
		FilesHashed: int(f.hashed.Load()), FilesQueued: int(f.queued.Load()),
		BytesRead: f.bytes.Load(), Groups: groups, Wasted: wasted,
	}
}

// reportProgress calls opts.Progress until the returned function is
// called, which reports once more with Done set and returns that.
func (f *finder) reportProgress() func() Progress {
	stop := make(chan struct{})
	var wg sync.WaitGroup
	if f.opts.Progress != nil {
		interval := f.opts.Interval
		if interval <= 0 {
			interval = 200 * time.Millisecond
		}
		wg.Go(func() {
			tick := time.NewTicker(interval)
			defer tick.Stop()
			for {
				select {
				case <-stop:
					return
				case <-tick.C:
					f.opts.Progress(f.snapshot())
				}
			}
		})
	}
	return func() Progress {
		close(stop)
		wg.Wait()
		p := f.snapshot()
		p.Done = true
		if f.opts.Progress != nil {
			f.opts.Progress(p)
		}
		return p
	}
}

func (f *finder) work(q *queue) {
	buf := make([]byte, 1<<20)
	for {
		j, ok := q.pop()
		if !ok {
			return
		}
		if f.ctx.Err() != nil {
			return
		}
		var err error
		if j.full {
			err = f.hashFull(j.st, buf)
		} else {
			err = f.hashPartial(j.st, buf)
		}
		if err != nil {
			f.skipped(j.st, err)
		}
		f.hashed.Add(1)
		f.done(j)
		if f.outstanding.Add(-1) == 0 {
			f.closeQueues()
		}
	}
}

// Reasons a file is skipped.
var (
	errChanged = errors.New("changed since the scan")
	errOffline = errors.New("a cloud placeholder")
)

func (f *finder) skipped(st *state, err error) {
	st.skip = true
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case errors.Is(err, errChanged):
		f.changed++
	case errors.Is(err, errOffline):
		f.offline++
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
	default:
		f.unreadable++
	}
}

// opened is a candidate file opened for reading and checked against the scan.
type opened struct {
	file    *os.File
	id      identity
	mtimeNs int64
	ctimeNs int64
}

// open opens the file and checks that it is what the scan saw: same size,
// same modification time, not a placeholder whose data is elsewhere.
func open(st *state) (*opened, error) {
	file, err := openFile(st.f.Path)
	if err != nil {
		return nil, err
	}
	info, err := statFile(file)
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	switch {
	case info.offline:
		_ = file.Close()
		return nil, errOffline
	case info.size != st.f.Size, st.f.MTime != 0 && floorDiv(info.mtimeNs, 1e9) != st.f.MTime:
		_ = file.Close()
		return nil, errChanged
	}
	return &opened{file: file, id: info.id, mtimeNs: info.mtimeNs, ctimeNs: info.ctimeNs}, nil
}

// floorDiv divides rounding down, as the scanner turns times into seconds.
func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// unchanged checks after reading that the file did not change meanwhile.
func (o *opened) unchanged(st *state) error {
	info, err := statFile(o.file)
	if err != nil {
		return err
	}
	if info.size != st.f.Size || info.mtimeNs != o.mtimeNs {
		return errChanged
	}
	return nil
}

func (f *finder) hashPartial(st *state, buf []byte) error {
	o, err := open(st)
	if err != nil {
		return err
	}
	defer func() { _ = o.file.Close() }()
	st.id, st.mtimeNs, st.ctimeNs = o.id, o.mtimeNs, o.ctimeNs
	st.clone = cloneOf(o.file)
	key := f.opts.Cache.key(st)
	if e, ok := f.opts.Cache.get(key); ok {
		st.partial, st.full, st.hasFull = e.partial, e.full, e.hasFull
		return nil
	}

	size := st.f.Size
	h := sha256.New()
	if size <= 3*pieceSize {
		// Small enough to read whole: the partial hash is the full one.
		n, err := io.ReadFull(io.NewSectionReader(o.file, 0, size), buf[:size])
		f.bytes.Add(int64(n))
		if err != nil {
			return readErr(err)
		}
		h.Write(buf[:size])
		copy(st.partial[:], h.Sum(nil))
		st.full, st.hasFull = st.partial, true
	} else {
		mid := (size/2 - pieceSize/2) &^ 4095
		for _, at := range []int64{0, mid, size - pieceSize} {
			n, err := o.file.ReadAt(buf[:pieceSize], at)
			f.bytes.Add(int64(n))
			if err != nil {
				return readErr(err)
			}
			h.Write(buf[:pieceSize])
		}
		copy(st.partial[:], h.Sum(nil))
	}
	if err := o.unchanged(st); err != nil {
		return err
	}
	f.opts.Cache.put(key, entry{partial: st.partial, full: st.full, hasFull: st.hasFull})
	return nil
}

func (f *finder) hashFull(st *state, buf []byte) error {
	o, err := open(st)
	if err != nil {
		return err
	}
	defer func() { _ = o.file.Close() }()
	if o.id != st.id || o.mtimeNs != st.mtimeNs || o.ctimeNs != st.ctimeNs {
		return errChanged
	}
	key := f.opts.Cache.key(st)
	if e, ok := f.opts.Cache.get(key); ok && e.hasFull {
		st.full, st.hasFull = e.full, true
		return nil
	}
	h := sha256.New()
	var total int64
	for {
		if err := f.ctx.Err(); err != nil {
			return err
		}
		n, err := o.file.Read(buf)
		total += int64(n)
		f.bytes.Add(int64(n))
		h.Write(buf[:n])
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
	}
	if total != st.f.Size {
		return errChanged
	}
	if err := o.unchanged(st); err != nil {
		return err
	}
	copy(st.full[:], h.Sum(nil))
	st.hasFull = true
	f.opts.Cache.put(key, entry{partial: st.partial, full: st.full, hasFull: true})
	return nil
}

// readErr maps a short read (the file shrank) to errChanged.
func readErr(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return errChanged
	}
	return err
}

// done records that j's read finished, and moves its group on when it was
// the last one of the group's stage.
func (f *finder) done(j job) {
	g := j.g
	g.mu.Lock()
	g.pending--
	if g.pending > 0 {
		g.mu.Unlock()
		return
	}
	defer g.mu.Unlock()
	if !j.full {
		f.afterPartial(g)
		return
	}
	f.afterFull(g)
}

// afterPartial folds hard links and buckets the group's files by partial
// hash. Buckets whose files were read whole are final; the others are
// queued to be read in full. Caller holds g.mu.
func (f *finder) afterPartial(g *sizeGroup) {
	// Hard links: one entry per file, the others become its links.
	g.links = map[*state][]*state{}
	byID := map[identity]*state{}
	var distinct []*state
	folded := 0
	for _, st := range g.files {
		if st.skip {
			continue
		}
		if st.id.ok {
			if first, ok := byID[st.id]; ok {
				g.links[first] = append(g.links[first], st)
				folded++
				continue
			}
			byID[st.id] = st
		}
		distinct = append(distinct, st)
	}
	if folded > 0 {
		f.mu.Lock()
		f.links += folded
		f.mu.Unlock()
	}

	var fulls []*state
	for _, b := range bucket(distinct, func(st *state) [sha256.Size]byte { return st.partial }) {
		if !slices.ContainsFunc(b, func(st *state) bool { return !st.hasFull }) {
			// All read whole (small files), or hashed in full before.
			f.confirm(g, b)
			continue
		}
		g.buckets = append(g.buckets, b)
		for _, st := range b {
			if !st.hasFull {
				fulls = append(fulls, st)
			}
		}
	}
	g.pending = len(fulls)
	if len(fulls) == 0 {
		return
	}
	f.outstanding.Add(int64(len(fulls)))
	f.queued.Add(int64(len(fulls)))
	for _, st := range fulls {
		// To the front: finishing groups beats starting new ones.
		f.queues[volumeOf(st.f.Path)].push(job{st: st, g: g, full: true}, true)
	}
}

// afterFull buckets the files of each partial bucket by full hash.
// Caller holds g.mu.
func (f *finder) afterFull(g *sizeGroup) {
	for _, b := range g.buckets {
		var ok []*state
		for _, st := range b {
			if !st.skip && st.hasFull {
				ok = append(ok, st)
			}
		}
		for _, sub := range bucket(ok, func(st *state) [sha256.Size]byte { return st.full }) {
			f.confirm(g, sub)
		}
	}
	g.buckets = nil
}

// bucket groups files by key, keeping groups of two or more, in the order
// of their first file.
func bucket(files []*state, key func(*state) [sha256.Size]byte) [][]*state {
	idx := map[[sha256.Size]byte]int{}
	var out [][]*state
	for _, st := range files {
		k := key(st)
		i, ok := idx[k]
		if !ok {
			i = len(out)
			idx[k] = i
			out = append(out, nil)
		}
		out[i] = append(out[i], st)
	}
	return slices.DeleteFunc(out, func(b []*state) bool { return len(b) < 2 })
}

// confirm records a group of duplicates. Caller holds g.mu.
func (f *finder) confirm(g *sizeGroup, files []*state) {
	grp := Group{Size: g.size, Files: make([]Member, len(files))}
	infos := make([]cloneInfo, len(files))
	for i, st := range files {
		infos[i] = st.clone
	}
	sets, may := cloneSets(infos)
	for i, st := range files {
		m := Member{File: st.f, Clone: sets[i], MayShare: may[i]}
		for _, l := range g.links[st] {
			m.Links = append(m.Links, l.f)
		}
		grp.Files[i] = m
	}
	f.mu.Lock()
	f.groups = append(f.groups, grp)
	f.wasted += wastedOf(grp)
	f.mu.Unlock()
}

// queue is a volume's reads: full reads go first, the last pushed first
// (front, a stack), then the rest in order (jobs from head on).
type queue struct {
	mu      sync.Mutex
	cond    *sync.Cond
	front   []job
	jobs    []job
	head    int
	closed  bool
	network bool
	// sample is the path of a file on the volume.
	sample string
}

func newQueue(network bool) *queue {
	q := &queue{network: network}
	q.cond = sync.NewCond(&q.mu)
	return q
}

func (q *queue) push(j job, front bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if front {
		q.front = append(q.front, j)
	} else {
		q.jobs = append(q.jobs, j)
	}
	q.cond.Signal()
}

func (q *queue) pop() (job, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.front) == 0 && q.head == len(q.jobs) && !q.closed {
		q.cond.Wait()
	}
	if q.closed {
		return job{}, false
	}
	if n := len(q.front); n > 0 {
		j := q.front[n-1]
		q.front[n-1] = job{}
		q.front = q.front[:n-1]
		return j, true
	}
	j := q.jobs[q.head]
	q.jobs[q.head] = job{}
	q.head++
	if q.head == len(q.jobs) {
		q.jobs, q.head = q.jobs[:0], 0 // drained: reuse the array
	}
	return j, true
}

func (q *queue) close() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.cond.Broadcast()
}
