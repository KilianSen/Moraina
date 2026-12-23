package scan

import (
	"errors"
	"path/filepath"
	"testing"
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
	<-s.Done()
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
	s := &Scan{Tree: newTree(t.TempDir()), done: make(chan struct{})}
	if err := s.Remove(0); !errors.Is(err, ErrScanning) {
		t.Fatalf("Remove while scanning = %v, want ErrScanning", err)
	}
}
