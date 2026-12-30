package scan

import (
	"errors"
	"path/filepath"
	"runtime"
	"testing"
	"weak"
)

// child returns the ID of the child of id with the given name.
func child(t *testing.T, tr *Tree, id uint32, name string) uint32 {
	t.Helper()
	tr.mu.RLock()
	defer tr.mu.RUnlock()
	for _, c := range tr.nodes[id].children {
		if c.Name == name {
			return c.ID
		}
	}
	t.Fatalf("%q not found", name)
	return 0
}

func TestRemove(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a", "big.bin"), 50_000)
	write(t, filepath.Join(root, "a", "deep", "x", "z.txt"), 1_000)
	write(t, filepath.Join(root, "a", "deep", "y.txt"), 2_000)
	write(t, filepath.Join(root, "b", "one.txt"), 3_000)

	s, err := Start(root, 1, Options{Workers: 4})
	if err != nil {
		t.Fatal(err)
	}
	<-s.Idle()
	tr := s.Tree
	a := child(t, tr, 0, "a")
	deep := child(t, tr, a, "deep")
	x := child(t, tr, deep, "x")
	bigBin := child(t, tr, a, "big.bin")

	// Holding the old children slice must stay safe: Remove builds a new one.
	before := tr.nodes[a].children

	if err := s.Remove(deep); err != nil {
		t.Fatal(err)
	}
	if len(before) != 2 {
		t.Fatalf("old children slice was modified: %d entries", len(before))
	}
	check := func(id uint32, size, files, dirs int64) {
		t.Helper()
		it, ok := tr.Node(id)
		if !ok {
			t.Fatalf("node %d missing", id)
		}
		if it.Size != size || it.Files != files || it.Dirs != dirs {
			t.Fatalf("%s: size=%d files=%d dirs=%d, want %d, %d, %d", it.Name, it.Size, it.Files, it.Dirs, size, files, dirs)
		}
	}
	// Root had 4 files and dirs a, deep, x, b; deep held 2 files and 2 dirs (itself and x).
	check(0, 53_000, 2, 2)
	check(a, 50_000, 1, 0)

	rows := tr.Rows(map[uint32]bool{0: true, a: true}, ModeSize, 100)
	for _, r := range rows {
		if r.Name == "deep" {
			t.Fatal("removed node still listed in rows")
		}
	}

	// The removed node and its descendants are rejected.
	for _, id := range []uint32{deep, x} {
		if _, ok := tr.Node(id); ok {
			t.Fatalf("Node(%d) still found", id)
		}
		if tr.Path(id) != "" || tr.Treemap(id, ModeSize) != nil || tr.TopFiles(id, 5, ModeSize) != nil {
			t.Fatalf("queries still answer for removed node %d", id)
		}
		if err := s.Remove(id); !errors.Is(err, ErrUnknownNode) {
			t.Fatalf("Remove(%d) again = %v, want ErrUnknownNode", id, err)
		}
	}

	// A file counts as one file.
	if err := s.Remove(bigBin); err != nil {
		t.Fatal(err)
	}
	check(0, 3_000, 1, 2)
	check(a, 0, 0, 0)

	if err := s.Remove(0); !errors.Is(err, ErrRemoveRoot) {
		t.Fatalf("Remove(root) = %v, want ErrRemoveRoot", err)
	}
	if err := s.Remove(9999); !errors.Is(err, ErrUnknownNode) {
		t.Fatalf("Remove(9999) = %v, want ErrUnknownNode", err)
	}
}

func TestRemoveWhileScanning(t *testing.T) {
	// A scan that has not finished: built by hand so the test does not race the workers.
	s := &Scan{Tree: newTree(t.TempDir()), done: make(chan struct{}), idle: make(chan struct{})}
	if err := s.Remove(0); !errors.Is(err, ErrScanning) {
		t.Fatalf("Remove while scanning = %v, want ErrScanning", err)
	}
}

// After Cancel, Done is closed at once but a worker may still be adding a
// directory; Remove must wait for Idle, or the worker adds its sizes to
// ancestors after the removal subtracted them.
func TestRemoveAfterCancelWaitsForIdle(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "fast", "a.bin"), 5)
	write(t, filepath.Join(root, "slow", "b.bin"), 1000)

	entered, release := make(chan struct{}), make(chan struct{})
	slow := func(path string, v *volInfo) ([]entry, error) {
		if filepath.Base(path) == "slow" {
			close(entered)
			<-release
		}
		return listDirStd(path, v)
	}
	s, err := Start(root, 1, Options{Workers: 2, list: slow})
	if err != nil {
		t.Fatal(err)
	}
	<-entered
	s.Cancel()
	<-s.Done()
	slowID := child(t, s.Tree, 0, "slow")
	if err := s.Remove(slowID); !errors.Is(err, ErrScanning) {
		t.Fatalf("Remove with a worker still running = %v, want ErrScanning", err)
	}
	close(release)
	<-s.Idle()
	if err := s.Remove(slowID); err != nil {
		t.Fatal(err)
	}
	// "fast" may or may not have been read before the cancel.
	if it, _ := s.Tree.Node(0); it.Size != 0 && it.Size != 5 {
		t.Fatalf("root size after removing slow = %d, want 0 or 5", it.Size)
	}
}

// A listing that arrives for a removed subtree is not added to the ancestors.
func TestAddUpSkipsRemoved(t *testing.T) {
	tr := newTree(t.TempDir())
	dir := &Node{Name: "d", Parent: tr.Root}
	dir.setFlag(flagDir)
	sub := &Node{Name: "s", Parent: dir}
	sub.setFlag(flagDir)
	tr.attach(tr.Root, []*Node{dir})
	tr.addUp(tr.Root, 0, 0, 0, 1)
	tr.attach(dir, []*Node{sub})
	tr.addUp(dir, 10, 10, 1, 1)
	if err := tr.remove(dir.ID, nil); err != nil {
		t.Fatal(err)
	}
	tr.addUp(sub, 1000, 1000, 3, 0) // a straggler worker
	if s, f, d := tr.Root.Size(), tr.Root.files.Load(), tr.Root.dirs.Load(); s != 0 || f != 0 || d != 0 {
		t.Fatalf("root after remove = size %d, files %d, dirs %d, want all 0", s, f, d)
	}
	// Nor are its children: their nodes would never be let go.
	nodes := len(tr.nodes)
	if tr.attach(sub, []*Node{{Name: "late", Parent: sub}}) {
		t.Error("attached children to a removed folder")
	}
	if len(tr.nodes) != nodes || len(sub.children) != 0 {
		t.Errorf("nodes %d -> %d, children %d after attaching to a removed folder", nodes, len(tr.nodes), len(sub.children))
	}
}

func TestSubtree(t *testing.T) {
	tr := newTree(t.TempDir())
	mk := func(parent *Node, name string, flags uint32) *Node {
		n := &Node{Name: name, Parent: parent}
		n.setFlag(flags)
		return n
	}
	a := mk(tr.Root, "a", flagDir)
	b := mk(tr.Root, "b", flagDir)
	tr.attach(tr.Root, []*Node{a, b})
	tr.addUp(tr.Root, 0, 0, 0, 2)
	aMount := mk(a, "usb", flagDir|flagMount)
	aBad := mk(a, "bad", flagDir|flagErr)
	tr.attach(a, []*Node{aMount, aBad})
	tr.addUp(a, 0, 0, 0, 1)
	tr.addUp(aBad, 0, 0, 0, 0)
	bSkipped := mk(b, "never-read", flagDir) // the scan was cancelled before reading it
	tr.attach(b, []*Node{bSkipped})
	tr.addUp(b, 0, 0, 0, 1)

	if info, _ := tr.Subtree(a.ID); info.Mount != aMount.ID || !info.Unreadable || info.Unscanned {
		t.Fatalf("Subtree(a) = %+v", info)
	}
	if info, _ := tr.Subtree(b.ID); info.Mount != 0 || info.Unreadable || !info.Unscanned {
		t.Fatalf("Subtree(b) = %+v", info)
	}
	if info, _ := tr.Subtree(aBad.ID); info.Mount != 0 || !info.Unreadable || info.Unscanned {
		t.Fatalf("Subtree(bad) = %+v", info)
	}
	if _, ok := tr.Subtree(9999); ok {
		t.Fatal("Subtree(unknown) found")
	}
}

func TestIsVolumeTarget(t *testing.T) {
	cases := map[string]bool{
		`\??\Volume{1b3b1e2c-0000-0000-0000-100000000000}\`: true,
		`\\?\Volume{1b3b1e2c-0000-0000-0000-100000000000}\`: true,
		`D:\`:         true,
		`\??\D:\`:     true,
		`C:\Users\x`:  false,
		`\??\C:\data`: false,
		``:            false,
	}
	for target, want := range cases {
		if got := isVolumeTarget(target); got != (want && runtime.GOOS == "windows") {
			t.Errorf("isVolumeTarget(%q) = %v", target, got)
		}
	}
}

// TestRemoveFreesSubtree: the nodes below a removed node are let go (their
// IDs stay unknown, and lead Nearest to the folder above), so that their
// memory is freed.
func TestRemoveFreesSubtree(t *testing.T) {
	tr := syntheticTree(200_000)
	top := tr.Root.children[0] // a folder with about a quarter of the tree
	ref, deepID, leafID := func() (weak.Pointer[Node], uint32, uint32) {
		var deep *Node
		for n := top; n.IsDir() && len(n.children) > 0; n = n.children[0] {
			deep = n
		}
		return weak.Make(deep), deep.ID, deep.children[len(deep.children)-1].ID
	}()
	count := func() int {
		n := 0
		var walk func(*Node)
		walk = func(x *Node) {
			n++
			for _, c := range x.children {
				walk(c)
			}
		}
		walk(top)
		return n
	}
	removed := count()

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if err := tr.remove(top.ID, nil); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	t.Logf("removing %d nodes freed %d kB of heap (%d B per node)", removed,
		(int64(before.HeapAlloc)-int64(after.HeapAlloc))/1024, (int64(before.HeapAlloc)-int64(after.HeapAlloc))/int64(removed))
	if ref.Value() != nil {
		t.Error("a node below the removed one is still referenced")
	}
	for _, id := range []uint32{top.ID, deepID, leafID} {
		if tr.Get(id) != nil {
			t.Errorf("node %d of the removed subtree still found", id)
		}
		if got := tr.Nearest(id); got != tr.Root.ID {
			t.Errorf("Nearest(%d) = %d, want the root", id, got)
		}
	}
}

// The removed node itself is freed too, not only what is below it: a live
// tree with churn does not keep every node deleted since the scan. Its ID
// stays unknown and leads Nearest to its folder, also once that folder is
// removed in turn.
func TestRemoveFreesRemovedNode(t *testing.T) {
	tr := syntheticTree(2000)
	dir := tr.Root.children[0]
	var sub *Node
	for _, c := range dir.children {
		if c.IsDir() && len(c.children) > 0 {
			sub = c
			break
		}
	}
	if sub == nil {
		t.Fatal("no folder with children")
	}
	ref, id, inner := func() (weak.Pointer[Node], uint32, uint32) {
		k := sub.children[0]
		return weak.Make(k), k.ID, sub.ID
	}()
	if err := tr.remove(id, nil); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	if ref.Value() != nil {
		t.Error("the removed node is still referenced")
	}
	if tr.Get(id) != nil || tr.Nearest(id) != inner {
		t.Errorf("after removing it: Get %v, Nearest %d (want %d)", tr.Get(id), tr.Nearest(id), inner)
	}
	subRef := weak.Make(sub)
	sub = nil
	if err := tr.remove(inner, nil); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	if subRef.Value() != nil {
		t.Error("the removed folder is still referenced (by the tombstone of its children)")
	}
	if got := tr.Nearest(id); got != dir.ID {
		t.Errorf("Nearest(%d) = %d after its folder was removed, want %d", id, got, dir.ID)
	}
	if got := tr.Nearest(inner); got != dir.ID {
		t.Errorf("Nearest(%d) = %d, want %d", inner, got, dir.ID)
	}
}

// TestSubtreeReasons checks that Subtree names why a folder was not read:
// excluded, a cloud placeholder or not reached before the scan stopped are
// told apart, so that the confirm dialog does not blame a stopped scan for
// folders skipped on purpose.
func TestSubtreeReasons(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "a", "skipme", "x.bin"), 1_000)
	write(t, filepath.Join(root, "a", "cloud", "y.bin"), 1_000)
	write(t, filepath.Join(root, "a", "stopped", "z.bin"), 1_000)
	write(t, filepath.Join(root, "b", "w.bin"), 1_000)
	s, err := Start(root, 1, Options{Workers: 2, Exclude: NewExcluder([]string{"skipme"})})
	if err != nil {
		t.Fatal(err)
	}
	<-s.Idle()
	tr := s.Tree
	a := child(t, tr, 0, "a")
	b := child(t, tr, 0, "b")
	cloud := child(t, tr, a, "cloud")
	stopped := child(t, tr, a, "stopped")
	unlist := func(id, flag uint32) {
		tr.mu.Lock()
		n := tr.nodes[id]
		n.flags.And(^flagListed)
		n.setFlag(flag)
		tr.mu.Unlock()
	}
	if info, _ := tr.Subtree(a); !info.Excluded || info.Cloud || info.Unscanned {
		t.Fatalf("excluded folder: %+v", info)
	}
	unlist(cloud, flagCloud)
	if info, _ := tr.Subtree(a); !info.Excluded || !info.Cloud || info.Unscanned {
		t.Fatalf("cloud folder: %+v", info)
	}
	unlist(stopped, 0)
	if info, _ := tr.Subtree(a); !info.Excluded || !info.Cloud || !info.Unscanned {
		t.Fatalf("stopped folder: %+v", info)
	}
	if info, _ := tr.Subtree(b); info != (SubtreeInfo{}) {
		t.Fatalf("fully read folder: %+v", info)
	}
	tr.mu.Lock()
	tr.nodes[b].setFlag(flagErr | flagDenied)
	tr.mu.Unlock()
	if info, _ := tr.Subtree(b); !info.Unreadable || !info.Denied || info.Unscanned {
		t.Fatalf("denied folder: %+v", info)
	}
}
