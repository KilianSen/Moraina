package scan

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"moraina/internal/watch"
)

// liveHarness runs live refresh on a scanned temp folder and checks the
// tree against a new scan after each change (FSEvents on macOS).
type liveHarness struct {
	t       *testing.T
	root    string
	opts    Options
	s       *Scan
	l       *Live
	changes chan RefreshResult
	stopped chan error
	moved   []Moved
	// linked: hard links with several names are in the tree, so which
	// name carries the allocation may differ from a rescan's; only the
	// root's allocation is compared then.
	linked bool
}

func newLiveHarness(t *testing.T, root string) *liveHarness {
	t.Helper()
	h := &liveHarness{t: t, root: root, opts: Options{Workers: 4}, changes: make(chan RefreshResult, 1000), stopped: make(chan error, 1)}
	h.s = scanDone(t, root, h.opts)
	l, err := h.s.Live(LiveOptions{
		Quiet:    100 * time.Millisecond,
		MaxDelay: 500 * time.Millisecond,
		OnChange: func(r RefreshResult) { h.changes <- r },
		OnStop:   func(err error) { h.stopped <- err },
	})
	if err != nil {
		t.Fatal(err)
	}
	h.l = l
	t.Cleanup(l.Stop)
	return h
}

// caughtUp reports whether the tree matches a new scan of the disk.
func (h *liveHarness) caughtUp() bool {
	fresh := scanDone(h.t, h.root, h.opts)
	got, want := treeState(h.t, h.s.Tree), treeState(h.t, fresh.Tree)
	if len(got) != len(want) || got["."] != want["."] {
		return false
	}
	for k, v := range want {
		g := got[k]
		if h.linked {
			g.alloc, v.alloc = 0, 0
		}
		if g != v {
			return false
		}
	}
	return true
}

// settle waits until the tree matches the disk, then checks it in detail.
func (h *liveHarness) settle(what string) {
	h.t.Helper()
	deadline := time.After(15 * time.Second)
	for !h.caughtUp() {
		select {
		case r := <-h.changes:
			h.moved = append(h.moved, r.Moved...)
		case err := <-h.stopped:
			h.t.Fatalf("%s: live refresh stopped: %v", what, err)
		case <-deadline:
			h.t.Errorf("%s: the tree did not catch up with the disk", what)
			sameAsRescan(h.t, h.s, h.opts)
			h.t.FailNow()
		}
	}
	if !h.linked {
		sameAsRescan(h.t, h.s, h.opts)
	}
}

// waitMoved waits for a refresh that maps the node at from (its ID before
// the rename) to the node now at to.
func (h *liveHarness) waitMoved(what string, fromID uint32, to string) {
	h.t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		toID, ok := h.s.Tree.Lookup(filepath.Join(h.root, filepath.FromSlash(to)))
		if ok {
			for _, m := range h.moved {
				if m.From == fromID && m.To == toID {
					return
				}
			}
		}
		select {
		case r := <-h.changes:
			h.moved = append(h.moved, r.Moved...)
		case <-deadline:
			h.t.Errorf("%s: no move of node %d to %s reported (moves %v)", what, fromID, to, h.moved)
			return
		}
	}
}

// waitFor waits until ok, as refreshes come in.
func (h *liveHarness) waitFor(what string, ok func() bool) {
	h.t.Helper()
	deadline := time.After(15 * time.Second)
	for !ok() {
		select {
		case r := <-h.changes:
			h.moved = append(h.moved, r.Moved...)
		case <-deadline:
			h.t.Fatalf("%s: not seen", what)
		}
	}
}

func (h *liveHarness) path(rel string) string { return filepath.Join(h.root, filepath.FromSlash(rel)) }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// TestLiveFSEvents runs live refresh against the real FSEvents through
// creating, changing, deleting and renaming files and folders.
func TestLiveFSEvents(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	root := filepath.Join(base, "root")
	outside := filepath.Join(base, "outside")
	write(t, filepath.Join(root, "a", "one.bin"), 1000)
	write(t, filepath.Join(root, "b", "two.bin"), 2000)
	write(t, filepath.Join(root, "deep", "x", "y", "z.bin"), 300)
	write(t, filepath.Join(outside, "in", "sub", "f.bin"), 4000)
	h := newLiveHarness(t, root)

	write(t, h.path("a/new.bin"), 123)
	h.settle("create a file")
	write(t, h.path("a/new.bin"), 5000)
	h.settle("grow it")
	must(t, os.Remove(h.path("a/new.bin")))
	h.settle("delete it")

	id := idOf(t, h.s.Tree, "a/one.bin")
	must(t, os.Rename(h.path("a/one.bin"), h.path("a/uno.bin")))
	h.settle("rename a file in its folder")
	h.waitMoved("rename a file in its folder", id, "a/uno.bin")

	id = idOf(t, h.s.Tree, "a/uno.bin")
	must(t, os.Rename(h.path("a/uno.bin"), h.path("b/uno.bin")))
	h.settle("move a file to another folder")
	h.waitMoved("move a file to another folder", id, "b/uno.bin")

	id = idOf(t, h.s.Tree, "deep/x")
	must(t, os.Rename(h.path("deep/x"), h.path("deep/w")))
	h.settle("rename a folder")
	h.waitMoved("rename a folder", id, "deep/w")

	id = idOf(t, h.s.Tree, "deep/w")
	must(t, os.Rename(h.path("deep/w"), h.path("b/w")))
	h.settle("move a folder to another folder")
	h.waitMoved("move a folder to another folder", id, "b/w")

	// Swap two names through a third (a save by an editor).
	write(t, h.path("a/doc.txt"), 10)
	h.settle("create doc")
	write(t, h.path("a/doc.txt.tmp"), 20)
	must(t, os.Rename(h.path("a/doc.txt.tmp"), h.path("a/doc.txt")))
	h.settle("save by rename over")

	must(t, os.Rename(filepath.Join(outside, "in"), h.path("in")))
	h.settle("move a folder in from outside")
	must(t, os.Rename(h.path("in"), filepath.Join(outside, "in")))
	h.settle("move a folder out")

	n := 3000
	if v, err := strconv.Atoi(os.Getenv("MORAINA_BURST")); err == nil && v > 0 {
		n = v
	}
	mkdir(t, h.path("burst"))
	t0 := time.Now()
	for i := range n {
		write(t, h.path(fmt.Sprintf("burst/f%06d.bin", i)), 10)
	}
	made := time.Since(t0)
	h.settle("burst of files")
	t.Logf("%d files created in %v; the tree caught up %v later", n, made, time.Since(t0)-made)
	for i := range n {
		if i%2 == 0 {
			must(t, os.Remove(h.path(fmt.Sprintf("burst/f%06d.bin", i))))
		}
	}
	h.settle("delete half of them")
	for i := range n {
		if i%2 == 1 {
			must(t, os.Rename(h.path(fmt.Sprintf("burst/f%06d.bin", i)), h.path(fmt.Sprintf("burst/r%06d.bin", i))))
		}
	}
	h.settle("rename the rest")
	must(t, os.RemoveAll(h.path("burst")))
	h.settle("delete the burst folder")
}

// The watched folder itself renamed or deleted stops live refresh with a
// reason.
func TestLiveFSEventsRoot(t *testing.T) {
	for _, tc := range []struct {
		name string
		do   func(root string) error
		to   string // where the root is then, below the temp folder; "" if gone
	}{
		{"renamed", func(root string) error { return os.Rename(root, root+"-renamed") }, "p/root-renamed"},
		{"deleted", os.RemoveAll, ""},
		{"parent renamed", func(root string) error { return os.Rename(filepath.Dir(root), filepath.Dir(root)+"-renamed") }, "p-renamed/root"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir() // through /var, a link to /private/var
			root := filepath.Join(base, "p", "root")
			write(t, filepath.Join(root, "a.bin"), 10)
			h := newLiveHarness(t, root)
			must(t, tc.do(root))
			select {
			case err := <-h.stopped:
				t.Logf("stopped: %v", err)
				switch {
				case err == nil:
					t.Errorf("stopped without a reason")
				case tc.to == "":
					if errors.Is(err, watch.ErrMoved) {
						t.Errorf("deleted, but stopped with %v", err)
					}
				case !errors.Is(err, watch.ErrMoved) || !strings.Contains(err.Error(), "(to "+filepath.Join(base, tc.to)+")"):
					t.Errorf("stopped with %v, want ErrMoved to %s", err, filepath.Join(base, tc.to))
				}
			case r := <-h.changes:
				t.Errorf("refresh instead of a stop: %+v; root %v", r, h.s.Tree.Root.Size())
			case <-time.After(10 * time.Second):
				t.Errorf("live refresh did not stop")
			}
		})
	}
}

// TestLiveFSEventsEdges covers what FSEvents reports oddly: a root given
// through a symbolic link (/var is /private/var), case-only renames on a
// case-insensitive volume, hard links, chains of renames, a file moved
// out right before another is moved in.
func TestLiveFSEventsEdges(t *testing.T) {
	base := t.TempDir() // /var/folders/..., not resolved
	root := filepath.Join(base, "root")
	outside := filepath.Join(base, "outside")
	write(t, filepath.Join(root, "a", "one.bin"), 1000)
	write(t, filepath.Join(root, "b", "two.bin"), 2000)
	write(t, filepath.Join(root, "c", "three.bin"), 3000)
	write(t, filepath.Join(outside, "new.bin"), 4000)
	h := newLiveHarness(t, root)

	write(t, h.path("a/x.bin"), 77)
	h.settle("create through a linked root")

	id := idOf(t, h.s.Tree, "a/one.bin")
	must(t, os.Rename(h.path("a/one.bin"), h.path("a/ONE.bin")))
	h.settle("case-only rename")
	h.waitMoved("case-only rename", id, "a/ONE.bin")

	write(t, h.path("d/e/f.bin"), 5)
	h.settle("nested folders")
	id = idOf(t, h.s.Tree, "d")
	sub := idOf(t, h.s.Tree, "d/e")
	must(t, os.Rename(h.path("d"), h.path("D")))
	h.settle("case-only rename of a folder")
	h.waitMoved("case-only rename of a folder", id, "D")
	h.waitMoved("case-only rename of a folder, its subfolder", sub, "D/e")

	must(t, os.Link(h.path("b/two.bin"), h.path("c/two-link.bin")))
	h.linked = true
	h.settle("hard link added")
	must(t, os.Remove(h.path("b/two.bin")))
	h.linked = false
	h.settle("first name of the hard link removed")

	must(t, os.Rename(h.path("c/three.bin"), h.path("c/3.bin")))
	must(t, os.Rename(h.path("c/3.bin"), h.path("a/3.bin")))
	must(t, os.Rename(h.path("a/3.bin"), h.path("b/3.bin")))
	h.settle("chain of renames")

	// Out, then in: the two halves look like one rename to FSEvents
	// pairing (consecutive IDs, the first path gone, the second there).
	outID := idOf(t, h.s.Tree, "a/x.bin")
	must(t, os.Rename(h.path("a/x.bin"), filepath.Join(outside, "x.bin")))
	must(t, os.Rename(filepath.Join(outside, "new.bin"), h.path("a/new.bin")))
	h.settle("out, then in")
	if newID, ok := h.s.Tree.Lookup(h.path("a/new.bin")); ok {
		for _, m := range h.moved {
			if m.From == outID && m.To == newID {
				t.Errorf("a file moved out and another moved in were taken for a rename")
			}
		}
	}

	must(t, os.Symlink("a", h.path("link")))
	h.settle("symlink added")
	// An unreadable folder keeps what it had (a refresh keeps children a
	// failed listing does not show), flagged as not read; a rescan has it
	// empty.
	must(t, os.Chmod(h.path("b"), 0))
	t.Cleanup(func() { _ = os.Chmod(h.path("b"), 0o755) })
	h.waitFor("folder made unreadable", func() bool {
		h.s.Tree.mu.RLock()
		defer h.s.Tree.mu.RUnlock()
		n := h.s.Tree.nodeAt(h.path("b"))
		return n != nil && n.has(flagErr)
	})
	must(t, os.Chmod(h.path("b"), 0o755))
	h.settle("readable again")
	must(t, os.Truncate(h.path("c/two-link.bin"), 50_000))
	h.settle("truncated larger")
}
