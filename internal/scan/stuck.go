package scan

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// Listing calls left behind by cancelled scans.
//
// A scan that is cancelled while a listing call hangs (a network share
// that stopped responding) returns at once, but the call goes on blocking
// the thread it runs on until the OS gives up on it, which for a dead
// share can be minutes. Each cancelled scan can leave one such call per
// worker, and a user rescanning a dead share again and again would pile
// up threads. So the calls left behind are counted per volume (a drive
// letter, a share, a Unix device): a new scan of the volume gets only as
// many workers as the cap leaves, and is refused once the cap is reached.
// On Windows the thread of a call left behind is also asked to give up
// (CancelSynchronousIo), which the SMB client honours for most calls.

// maxStuck is how many listing calls of cancelled scans may still block
// in the OS per volume. Tests lower it.
var maxStuck = 64

// How a call left behind is cancelled (Windows): at once, then every
// cancelEvery up to cancelTries times while it still blocks (a lister
// makes several calls; the next one may block again).
var (
	cancelEvery = time.Second
	cancelTries = 60
)

// ErrStuck is returned by Start for a volume on which too many listing
// calls of earlier, cancelled scans have not returned yet.
var ErrStuck = errors.New("not responding")

// stuck counts the listing calls left behind per volume key.
var stuck = struct {
	sync.Mutex
	n map[string]int
}{n: map[string]int{}}

// stuckCount returns the listing calls left behind on the volume key.
func stuckCount(key string) int {
	stuck.Lock()
	defer stuck.Unlock()
	return stuck.n[key]
}

// stuckBudget returns how many of want workers a new scan of root, on the
// volume key, may use, or ErrStuck if the calls left behind there reached
// the cap.
func stuckBudget(key, root string, want int) (int, error) {
	if key == "" {
		return want, nil
	}
	stuck.Lock()
	n := stuck.n[key]
	stuck.Unlock()
	if n >= maxStuck {
		return 0, fmt.Errorf("%s is %w: %d folder reads of an earlier scan are still waiting for it; try again once it responds",
			volumeName(key, root), ErrStuck, n)
	}
	return max(1, min(want, maxStuck-n)), nil
}

func addStuck(key string, d int) {
	stuck.Lock()
	defer stuck.Unlock()
	if stuck.n[key] += d; stuck.n[key] <= 0 {
		delete(stuck.n, key)
	}
}

// listCall is the listing call a lister goroutine runs, if any.
type listCall struct {
	mu        sync.Mutex
	key       string        // the volume, for the count of calls left behind
	thread    *osThread     // the OS thread it runs on, to cancel it; nil if it cannot be
	active    bool          // a call runs
	abandoned bool          // its scan gave up on it while it ran
	returned  chan struct{} // closed when a call left behind returns
}

// begin marks a call started.
func (c *listCall) begin() {
	c.mu.Lock()
	c.active, c.abandoned = true, false
	c.mu.Unlock()
}

// end marks the call returned; a call left behind is no longer counted.
func (c *listCall) end() {
	c.mu.Lock()
	if c.abandoned {
		if c.key != "" {
			addStuck(c.key, -1)
		}
		close(c.returned)
	}
	c.active, c.abandoned = false, false
	c.mu.Unlock()
}

// abandon is called when the scan gives up waiting for the call: if it
// still runs, it is counted as left behind, and its thread asked to give
// up where the OS allows that.
func (c *listCall) abandon() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active || c.abandoned {
		return
	}
	c.abandoned = true
	c.returned = make(chan struct{})
	if c.key != "" {
		addStuck(c.key, 1)
	}
	if c.thread != nil {
		go c.cancelLoop(c.returned, cancelEvery, cancelTries)
	}
}

// cancelLoop cancels the blocking I/O of the call's thread until the call
// returned (returned is closed), every every, at most tries times. The
// check and the cancel are under c.mu, which end takes too, so the thread
// is never cancelled once the call returned.
func (c *listCall) cancelLoop(returned <-chan struct{}, every time.Duration, tries int) {
	for range tries {
		c.mu.Lock()
		select {
		case <-returned:
			c.mu.Unlock()
			return
		default:
		}
		c.thread.cancelIO()
		c.mu.Unlock()
		select {
		case <-returned:
			return
		case <-time.After(every):
		}
	}
}
