package scan

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// waitStuck waits until key has want calls left behind.
func waitStuck(t *testing.T, key string, want int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for stuckCount(key) != want {
		if time.Now().After(deadline) {
			t.Fatalf("%d calls left behind on %q, want %d", stuckCount(key), key, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Calls left behind by cancelled scans of a volume that stopped
// responding are capped: a new scan gets the workers the cap leaves, and
// is refused once it is reached, until the calls return.
func TestStuckCallsCapped(t *testing.T) {
	old := maxStuck
	maxStuck = 4
	t.Cleanup(func() { maxStuck = old })

	root := t.TempDir()
	for _, d := range []string{"a", "b", "c"} {
		if err := os.Mkdir(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	release := make(chan struct{})
	entered := make(chan struct{}, 16)
	hang := func(path string, v *volInfo) ([]entry, error) {
		if path != root {
			entered <- struct{}{}
			<-release // a share that stopped responding
		}
		return listDirStd(path, v)
	}
	abs, _ := filepath.Abs(root)
	fi, err := os.Stat(abs)
	if err != nil {
		t.Fatal(err)
	}
	key := stuckKey(abs, devOf(fi))
	if key == "" {
		t.Fatal("no volume key")
	}

	first, err := Start(root, 1, Options{Workers: 3, list: hang})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		<-entered
	}
	first.Cancel()
	waitStuck(t, key, 3)

	second, err := Start(root, 2, Options{Workers: 3, list: hang})
	if err != nil {
		t.Fatal(err)
	}
	if second.opts.Workers != 1 {
		t.Fatalf("second scan has %d workers, want the 1 the cap leaves", second.opts.Workers)
	}
	<-entered
	second.Cancel()
	waitStuck(t, key, 4)

	if _, err := Start(root, 3, Options{Workers: 3, list: hang}); !errors.Is(err, ErrStuck) {
		t.Fatalf("third scan: %v, want ErrStuck", err)
	}

	close(release)
	<-first.Idle()
	<-second.Idle()
	waitStuck(t, key, 0)
	third, err := Start(root, 4, Options{Workers: 3, list: hang})
	if err != nil {
		t.Fatalf("after the calls returned: %v", err)
	}
	<-third.Idle()
	if third.opts.Workers != 3 {
		t.Fatalf("%d workers, want 3", third.opts.Workers)
	}
}

// A call that returns in time is not counted, nor is one whose result
// came in as the scan was cancelled.
func TestFinishedCallsNotStuck(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "d", "a.bin"), 10)
	s := scanDone(t, root, Options{Workers: 2})
	s.Cancel()
	if n := stuckCount(s.stuckKey); n != 0 {
		t.Fatalf("%d calls left behind", n)
	}
	var c listCall
	c.key = "test"
	c.abandon() // no call runs
	c.begin()
	c.end()
	c.abandon()
	if n := stuckCount("test"); n != 0 {
		t.Fatalf("%d calls left behind", n)
	}
}
