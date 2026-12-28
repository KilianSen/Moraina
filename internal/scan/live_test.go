package scan

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"moraina/internal/watch"
)

// waitChange waits for the next refresh that changed something.
func waitChange(t *testing.T, changes <-chan RefreshResult, what string) RefreshResult {
	t.Helper()
	select {
	case r := <-changes:
		return r
	case <-time.After(15 * time.Second):
		t.Fatalf("%s: no refresh", what)
	}
	return RefreshResult{}
}

// settle waits until the tree matches the disk: refreshes may come in
// several batches.
func settle(t *testing.T, changes <-chan RefreshResult, ok func() bool) {
	t.Helper()
	deadline := time.After(15 * time.Second)
	for !ok() {
		select {
		case <-changes:
		case <-deadline:
			t.Fatal("the tree did not catch up with the disk")
		}
	}
}

func TestLive(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "a", "one.bin"), 1000)
	write(t, filepath.Join(root, "b", "two.bin"), 2000)
	opts := Options{Workers: 4}
	s := scanDone(t, root, opts)
	changes := make(chan RefreshResult, 100)
	stopped := make(chan error, 1)
	l, err := s.Live(LiveOptions{
		Quiet:    100 * time.Millisecond,
		MaxDelay: 500 * time.Millisecond,
		OnChange: func(r RefreshResult) { changes <- r },
		OnStop:   func(err error) { stopped <- err },
	})
	if err != nil {
		t.Fatal(err)
	}
	oneID := idOf(t, s.Tree, "a/one.bin")

	t0 := time.Now()
	write(t, filepath.Join(root, "a", "one.bin"), 5000)
	r := waitChange(t, changes, "grow a file")
	t.Logf("file grown: refreshed after %v (refresh %v, %d folders)", time.Since(t0), r.Elapsed, r.Listed)
	settle(t, changes, func() bool { return s.Tree.Root.Size() == 7000 })
	if got := idOf(t, s.Tree, "a/one.bin"); got != oneID {
		t.Errorf("one.bin changed ID: %d, was %d", got, oneID)
	}

	write(t, filepath.Join(root, "c", "d", "three.bin"), 300)
	if err := os.RemoveAll(filepath.Join(root, "b")); err != nil {
		t.Fatal(err)
	}
	settle(t, changes, func() bool { return s.Tree.Root.Size() == 5300 })
	sameAsRescan(t, s, opts)

	// A burst: many files in a new folder (a build output, an unpacked
	// archive) is applied in few refreshes.
	n := 2000
	if v, err := strconv.Atoi(os.Getenv("MORAINA_BURST")); err == nil && v > 0 {
		n = v
	}
	burst := filepath.Join(root, "burst")
	mkdir(t, burst)
	t0 = time.Now()
	for i := range n {
		write(t, filepath.Join(burst, fmt.Sprintf("f%05d.bin", i)), 10)
	}
	made := time.Since(t0)
	refreshes := 0
	settle(t, changes, func() bool {
		ok := s.Tree.Root.Size() == 5300+int64(n)*10
		if !ok {
			refreshes++
		}
		return ok
	})
	t.Logf("%d files created in %v; tree caught up %v after the last one, in %d more refreshes",
		n, made, time.Since(t0)-made, refreshes)
	sameAsRescan(t, s, opts)

	// Replacing the scan (Cancel) stops live refresh.
	s.Cancel()
	select {
	case err := <-stopped:
		if err != nil {
			t.Errorf("OnStop(%v) after Cancel, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("live refresh did not stop when the scan was cancelled")
	}
	<-l.Done()
	l.Stop() // no-op now
}

func TestLiveStop(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a.bin"), 10)
	s := scanDone(t, root, Options{})
	var calls atomic.Int32 // the callbacks run on the live goroutine
	l, err := s.Live(LiveOptions{OnChange: func(RefreshResult) { calls.Add(1) }, OnStop: func(error) { calls.Add(1) }})
	if err != nil {
		t.Fatal(err)
	}
	l.Stop()
	write(t, filepath.Join(root, "b.bin"), 10)
	time.Sleep(1500 * time.Millisecond)
	if c := calls.Load(); c != 0 {
		t.Errorf("%d callbacks after Stop", c)
	}
	if _, ok := s.Tree.Lookup(filepath.Join(root, "b.bin")); ok {
		t.Error("refreshed after Stop")
	}
}

func TestDirtyOf(t *testing.T) {
	sep := string(filepath.Separator)
	r := sep + "r"
	got := dirtyOf([]watch.Event{
		{Path: r + sep + "a" + sep + "x"},
		{Path: r + sep + "a" + sep + "y"},
		{Path: r + sep + "b", Overflow: true},
	})
	want := []Dirty{
		{Path: r + sep + "a"},
		{Path: r + sep + "a" + sep + "x"},
		{Path: r + sep + "a" + sep + "y"},
		{Path: r + sep + "b", Subtree: true},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("dirtyOf = %v, want %v", got, want)
	}
}

// A watch that ends without an error of its own does not look like the
// scan being closed (OnStop(nil)): it reports ErrWatchEnded.
func TestLiveWatchEnds(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a.bin"), 10)
	s := scanDone(t, root, Options{})
	stopped := make(chan error, 1)
	l, err := s.Live(LiveOptions{OnStop: func(err error) { stopped <- err }})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Stop()
	_ = l.w.Close() // the watch ends, as if by itself
	select {
	case err := <-stopped:
		if !errors.Is(err, ErrWatchEnded) {
			t.Errorf("OnStop(%v), want ErrWatchEnded", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnStop not called")
	}
}
