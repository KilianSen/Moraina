package watch

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"
)

// collect gathers events until want reports it has what it waits for, or
// the timeout passes.
func collect(t *testing.T, w *Watcher, timeout time.Duration, want func(map[string]bool, bool) bool) (map[string]bool, bool) {
	t.Helper()
	got := map[string]bool{}
	overflow := false
	deadline := time.After(timeout)
	for !want(got, overflow) {
		select {
		case <-w.Ready():
			for _, e := range w.Take() {
				got[e.Path] = true
				overflow = overflow || e.Overflow
			}
		case <-w.Done():
			t.Fatalf("watcher stopped: %v", w.Err())
		case <-deadline:
			return got, overflow
		}
	}
	return got, overflow
}

func startWatch(t *testing.T, root string) *Watcher {
	t.Helper()
	w, err := Start(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w
}

func TestWatch(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := startWatch(t, root)
	j := func(p ...string) string { return filepath.Join(append([]string{root}, p...)...) }

	steps := []struct {
		name string
		do   func() error
		want []string
	}{
		{"create a file", func() error { return os.WriteFile(j("a.txt"), []byte("x"), 0o644) }, []string{j("a.txt")}},
		{"grow it", func() error {
			f, err := os.OpenFile(j("a.txt"), os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			_, err = f.Write(make([]byte, 100_000))
			return errors.Join(err, f.Close())
		}, []string{j("a.txt")}},
		{"rename it", func() error { return os.Rename(j("a.txt"), j("b.txt")) }, []string{j("b.txt")}},
		{"create a folder", func() error { return os.Mkdir(j("sub"), 0o755) }, []string{j("sub")}},
		// On Linux this file is seen only if the new folder got a watch,
		// which it got before the folder was reported (the step above).
		{"create a file in it", func() error { return os.WriteFile(j("sub", "c.txt"), []byte("y"), 0o644) }, []string{j("sub", "c.txt")}},
		{"delete the file", func() error { return os.Remove(j("b.txt")) }, []string{j("b.txt")}},
		{"delete the folder", func() error { return os.RemoveAll(j("sub")) }, []string{j("sub")}},
	}
	for _, st := range steps {
		if err := st.do(); err != nil {
			t.Fatalf("%s: %v", st.name, err)
		}
		got, _ := collect(t, w, 5*time.Second, func(got map[string]bool, overflow bool) bool {
			for _, p := range st.want {
				if !got[p] {
					return overflow
				}
			}
			return true
		})
		for _, p := range st.want {
			if !got[p] {
				t.Errorf("%s: %s not reported; got %v", st.name, p, got)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-w.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Done not closed after Close")
	}
	if w.Err() != nil {
		t.Errorf("Err after Close = %v", w.Err())
	}
}

// TestWatchBurst creates many files at once: each is reported, or the
// watcher reports an overflow of the root.
func TestWatchBurst(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := startWatch(t, root)
	// Creating files is slow where a virus scanner looks at each (10,000
	// take half a minute on Windows with Defender); MORAINA_BURST sets more.
	n := 2000
	if v, err := strconv.Atoi(os.Getenv("MORAINA_BURST")); err == nil && v > 0 {
		n = v
	}
	start := time.Now()
	for i := range n {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("f%05d", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, overflow := collect(t, w, 20*time.Second, func(got map[string]bool, overflow bool) bool {
		return overflow || len(got) >= n
	})
	t.Logf("%d files created in %v; %d reported, overflow %v", n, time.Since(start), len(got), overflow)
	if !overflow && len(got) < n {
		t.Errorf("%d of %d files reported and no overflow", len(got), n)
	}
	if overflow && !got[root] {
		t.Errorf("overflow reported, but not for the root")
	}
}

func TestWatchMissing(t *testing.T) {
	_, err := Start(filepath.Join(t.TempDir(), "nope"), Options{})
	if _, ok := IsUnavailable(err); !ok {
		t.Fatalf("err = %v, want an UnavailableError", err)
	}
}

func TestPendingCap(t *testing.T) {
	w := newWatcher("/r")
	for i := range maxPending + 5 {
		w.add(fmt.Sprintf("/r/%d", i), false)
	}
	got := w.Take()
	if len(got) != 1 || !got[0].Overflow || got[0].Path != w.root {
		t.Fatalf("Take = %d events (%v…), want one overflow of the root", len(got), got[:min(len(got), 2)])
	}
	if got := w.Take(); len(got) != 0 {
		t.Fatalf("second Take = %v, want nothing", got)
	}
	w.add("/r/x", false)
	w.add("/r/x", true)
	w.add("/r/x", false)
	if got := w.Take(); len(got) != 1 || !got[0].Overflow {
		t.Fatalf("Take = %v, want /r/x with overflow", got)
	}
}

// A rename within the tree is reported as one, with both paths also
// reported as changed (Windows: an old name and a new name record, or for
// a move to another folder the name removed and added there; Linux:
// IN_MOVED_FROM and IN_MOVED_TO of one cookie; macOS: two renamed events
// of consecutive IDs, see renamedFrom).
func TestWatchRename(t *testing.T) {
	t.Run("in its folder", func(t *testing.T) { testWatchRename(t, "new") })
	t.Run("to another folder", func(t *testing.T) { testWatchRename(t, filepath.Join("sub", "old")) })
	t.Run("case only", func(t *testing.T) {
		if !caseInsensitive(t) {
			t.Skip("the temp folder is on a case-sensitive volume")
		}
		testWatchRename(t, "OLD")
	})
}

// caseInsensitive reports whether the temp folder's volume ignores case.
func caseInsensitive(t *testing.T) bool {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := os.Stat(filepath.Join(dir, "A"))
	return err == nil
}

func testWatchRename(t *testing.T, dest string) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	from, to := filepath.Join(root, "old"), filepath.Join(root, dest)
	if err := os.MkdirAll(from, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	w, err := Start(root, Options{Dirs: func() []string { return []string{root, from, filepath.Join(root, "sub")} }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case <-w.Ready():
			for _, e := range w.Take() {
				if e.From != "" {
					if e.From != from || e.Path != to {
						t.Fatalf("rename %s -> %s, want %s -> %s", e.From, e.Path, from, to)
					}
					return
				}
			}
		case <-deadline:
			t.Fatal("no rename reported")
		}
	}
}

func TestRenamesInTake(t *testing.T) {
	w := newWatcher("/r")
	w.renamed("/r/a", "/r/b")
	got := w.Take()
	var paths []string
	var renames int
	for _, e := range got {
		if e.From != "" {
			renames++
			if e.From != "/r/a" || e.Path != "/r/b" {
				t.Errorf("rename %+v", e)
			}
			continue
		}
		paths = append(paths, e.Path)
	}
	slices.Sort(paths)
	if renames != 1 || !slices.Equal(paths, []string{"/r/a", "/r/b"}) {
		t.Fatalf("Take = %+v", got)
	}
	w.renamed("/r/a", "/r/b")
	w.add(w.root, true) // an overflow of the root makes the renames moot
	if got := w.Take(); len(got) != 1 || !got[0].Overflow {
		t.Fatalf("Take after overflow = %+v", got)
	}
}
