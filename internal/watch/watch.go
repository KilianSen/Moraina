// Package watch reports changes below a folder as they happen, with the
// change notification of the operating system: ReadDirectoryChangesW on
// Windows, inotify on Linux, FSEvents on macOS.
//
// Changes are not delivered one by one: a Watcher collects the paths that
// changed, signals Ready, and hands them out in one batch with Take, so
// that a burst of thousands of events costs one wake-up and nothing is
// lost while the consumer is busy. When the system drops events (a buffer
// overflowed), the folder they were in is reported with Overflow set:
// anything below it may have changed.
package watch

import (
	"errors"
	"path/filepath"
	"sync"
)

// Event is a change below the watched folder.
type Event struct {
	// Path is the file or folder that was created, deleted, renamed,
	// written or otherwise changed: an absolute path.
	Path string
	// Overflow: changes below Path were lost, so anything in it may have
	// changed.
	Overflow bool
}

// Options tune a Watcher.
type Options struct {
	// Dirs lists the folders to watch where the system watches folders one
	// by one (Linux): the root and every folder below it worth watching.
	// It is called once, by Start. nil watches only the root.
	Dirs func() []string
	// Skip reports whether a folder created after Start is left unwatched
	// (an excluded folder), where folders are watched one by one.
	Skip func(path string) bool
}

// UnavailableError is returned by Start when changes below the folder
// cannot be watched. Reason says why, for the user.
type UnavailableError struct{ Reason string }

func (e *UnavailableError) Error() string { return "live refresh unavailable: " + e.Reason }

// ErrDriveRemoved is why a watch stopped when its drive was removed
// (Windows: the device notifications of an eject).
var ErrDriveRemoved = errors.New("the drive was removed")

// unavailable returns an UnavailableError.
func unavailable(reason string) error { return &UnavailableError{Reason: reason} }

// IsUnavailable returns the reason of an UnavailableError in err's chain.
func IsUnavailable(err error) (string, bool) {
	if u, ok := errors.AsType[*UnavailableError](err); ok {
		return u.Reason, true
	}
	return "", false
}

// maxPending is how many distinct paths a Watcher collects before it
// gives up on them and reports an overflow of the root instead: by then
// listing everything again is about as cheap as following each path.
const maxPending = 1 << 16

// Watcher watches one folder and everything below it.
type Watcher struct {
	root string
	note string

	mu       sync.Mutex
	pending  map[string]bool // path -> overflow
	overflow bool            // the root overflowed: pending is moot
	err      error
	stopped  bool

	ready chan struct{} // holds a token while changes are pending
	done  chan struct{} // closed when the watcher stopped
	stop  func()        // stops the system watch; set by the platform code
	wait  sync.WaitGroup
}

func newWatcher(root string) *Watcher {
	return &Watcher{
		root:    filepath.Clean(root),
		pending: map[string]bool{},
		ready:   make(chan struct{}, 1),
		done:    make(chan struct{}),
	}
}

// Start watches root (an absolute path to a folder) and everything below
// it. An *UnavailableError says why it cannot be watched.
func Start(root string, o Options) (*Watcher, error) {
	w := newWatcher(root)
	if err := start(w, o); err != nil {
		return nil, err
	}
	return w, nil
}

// Root returns the watched folder.
func (w *Watcher) Root() string { return w.root }

// Note says what the user should know about this watch, such as that a
// network folder may not report every change; "" if nothing.
func (w *Watcher) Note() string { return w.note }

// Ready receives a value when changes are pending since the last Take.
func (w *Watcher) Ready() <-chan struct{} { return w.ready }

// Done is closed when the watcher stopped: after Close, or because
// watching failed (see Err).
func (w *Watcher) Done() <-chan struct{} { return w.done }

// Err returns why the watcher stopped on its own, or nil.
func (w *Watcher) Err() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}

// Take returns the changes collected since the last call and forgets them.
func (w *Watcher) Take() []Event {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.overflow {
		w.overflow = false
		clear(w.pending)
		return []Event{{Path: w.root, Overflow: true}}
	}
	out := make([]Event, 0, len(w.pending))
	for p, o := range w.pending {
		out = append(out, Event{Path: p, Overflow: o})
	}
	clear(w.pending)
	return out
}

// Close stops watching. It waits for the platform code to return.
func (w *Watcher) Close() error {
	w.mu.Lock()
	already := w.stopped
	w.stopped = true
	w.mu.Unlock()
	if !already && w.stop != nil {
		w.stop()
	}
	w.wait.Wait()
	return nil
}

// add records a change. Safe for concurrent use.
func (w *Watcher) add(path string, overflow bool) {
	w.mu.Lock()
	switch {
	case w.overflow:
	case overflow && path == w.root:
		w.overflow = true
	case len(w.pending) >= maxPending:
		w.overflow = true
	default:
		w.pending[path] = w.pending[path] || overflow
	}
	w.mu.Unlock()
	select {
	case w.ready <- struct{}{}:
	default:
	}
}

// fail records why watching stopped. The platform code calls it, then
// returns.
func (w *Watcher) fail(err error) {
	w.mu.Lock()
	if !w.stopped && w.err == nil {
		w.err = err
	}
	w.mu.Unlock()
}

// run runs the platform's event loop on a goroutine and closes Done when
// it returns.
func (w *Watcher) run(loop func()) {
	w.wait.Go(func() {
		defer close(w.done)
		loop()
	})
}
