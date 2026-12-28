package scan

import (
	"cmp"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"moraina/internal/watch"
)

// LiveOptions tune Live.
type LiveOptions struct {
	// Quiet is how long no change must arrive before a refresh runs: a
	// burst (an unpacked archive, a build) is applied at once. 0 means
	// one second.
	Quiet time.Duration
	// MaxDelay caps how long changes wait while more keep arriving (a
	// download that keeps growing). 0 means three seconds.
	MaxDelay time.Duration
	// OnChange is called after each refresh that changed the tree, on
	// Live's goroutine.
	OnChange func(RefreshResult)
	// OnStop is called once if live refresh stops on its own: watching
	// failed (err says why) or the scan was cancelled (err nil). It is not
	// called after Stop.
	OnStop func(err error)

	// start replaces watch.Start in tests.
	start func(root string, o watch.Options) (*watch.Watcher, error)
}

// Live keeps a finished scan up to date while files change on disk: it
// watches the scanned folder and refreshes the folders that changed (see
// Refresh). It stops when the scan is cancelled, which is what replacing
// it with another scan does.
type Live struct {
	s    *Scan
	w    *watch.Watcher
	opts LiveOptions

	stopOnce sync.Once
	stop     chan struct{}
	done     chan struct{}
}

// Live starts keeping the scan up to date. It returns ErrNotLive for a scan
// that is not refreshed, ErrScanning while the scan runs, and a
// *watch.UnavailableError when the folder cannot be watched. Starting can
// take a while on Linux, which watches each folder.
func (s *Scan) Live(opts LiveOptions) (*Live, error) {
	if err := s.liveCheck(); err != nil {
		return nil, err
	}
	if opts.Quiet <= 0 {
		opts.Quiet = time.Second
	}
	if opts.MaxDelay <= 0 {
		opts.MaxDelay = 3 * time.Second
	}
	start := opts.start
	if start == nil {
		start = watch.Start
	}
	w, err := start(s.Tree.RootPath, watch.Options{Dirs: s.Tree.watchDirs, Skip: s.skipWatch})
	if err != nil {
		return nil, err
	}
	l := &Live{s: s, w: w, opts: opts, stop: make(chan struct{}), done: make(chan struct{})}
	go l.loop()
	return l, nil
}

// ErrWatchEnded is why live refresh stopped when the watch ended without
// an error of its own.
var ErrWatchEnded = errors.New("the watch ended")

// Note says what the user should know about the watch (a network folder
// may not report every change), or "".
func (l *Live) Note() string { return l.w.Note() }

// Stop stops watching and waits for a refresh in progress to finish.
func (l *Live) Stop() {
	l.stopOnce.Do(func() { close(l.stop) })
	<-l.done
}

// Done is closed when live refresh has stopped.
func (l *Live) Done() <-chan struct{} { return l.done }

func (l *Live) loop() {
	defer close(l.done)
	defer func() { _ = l.w.Close() }()
	var (
		pending  []watch.Event
		first    time.Time // when the oldest pending change arrived
		timer    = time.NewTimer(time.Hour)
		timerSet bool
	)
	timer.Stop()
	defer timer.Stop()
	stopped := func(err error) {
		if l.opts.OnStop != nil {
			l.opts.OnStop(err)
		}
	}
	for {
		select {
		case <-l.stop:
			return
		case <-l.s.ctx.Done():
			stopped(nil)
			return
		case <-l.w.Done():
			// OnStop(nil) means the scan was closed: a watch that ended
			// by itself says so.
			stopped(cmp.Or(l.w.Err(), ErrWatchEnded))
			return
		case <-l.w.Ready():
			now := time.Now()
			if !timerSet {
				first = now
			}
			// Wait for Quiet after this change, but no later than MaxDelay
			// after the first.
			wait := min(l.opts.Quiet, l.opts.MaxDelay-now.Sub(first))
			timer.Reset(max(wait, 0))
			timerSet = true
		case <-timer.C:
			timerSet = false
			pending = l.w.Take()
			if len(pending) == 0 {
				continue
			}
			res, err := l.s.RefreshRenamed(dirtyOf(pending), renamesOf(pending))
			if err != nil {
				stopped(nil) // cancelled: replaced by another scan
				return
			}
			if (len(res.Changed) > 0 || len(res.Removed) > 0) && l.opts.OnChange != nil {
				l.opts.OnChange(res)
			}
		}
	}
}

// dirtyOf turns changed paths into the folders whose listing changed: the
// folder each path is in, and for an overflow the path's whole subtree.
// The path itself is listed too: a folder whose permissions changed (made
// unreadable, or readable again) reports only itself, and its own listing
// is what changed. A path that is a file resolves to its folder (see
// Tree.targets), so this adds no listing for files.
func dirtyOf(events []watch.Event) []Dirty {
	out := make([]Dirty, 0, 2*len(events))
	seen := make(map[Dirty]bool, 2*len(events))
	add := func(d Dirty) {
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	for _, e := range events {
		if e.Overflow {
			add(Dirty{Path: e.Path, Subtree: true})
			continue
		}
		add(Dirty{Path: filepath.Dir(e.Path)})
		add(Dirty{Path: e.Path})
	}
	return out
}

// renamesOf returns the renames among the events.
func renamesOf(events []watch.Event) []Rename {
	var out []Rename
	for _, e := range events {
		if e.From != "" {
			out = append(out, Rename{From: e.From, To: e.Path})
		}
	}
	return out
}

// watchDirs lists the folders to watch where they are watched one by one:
// every folder the scan read, not those it did not (links, mount points,
// excluded and cloud-only folders, followed links' targets).
func (t *Tree) watchDirs() []string {
	r := t.rlock()
	var nodes []*Node
	stack := []*Node{t.Root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		nodes = append(nodes, n)
		for _, c := range n.children {
			if c.flags.Load()&(flagDir|flagLink|flagMount|flagExcluded|flagCloud|flagFollowed|flagRemoved) == flagDir {
				stack = append(stack, c)
			}
		}
		r.visited(len(n.children) + 1)
	}
	r.unlock()
	out := make([]string, len(nodes))
	for i, n := range nodes {
		out[i] = t.path(n)
	}
	return out
}

// skipWatch reports whether a folder created after the scan is left
// unwatched: it is excluded.
func (s *Scan) skipWatch(path string) bool {
	ex := s.opts.Exclude
	if ex == nil {
		return false
	}
	return ex.covers(path) || ex.match(ex.inDir(filepath.Dir(path)), filepath.Base(path))
}
