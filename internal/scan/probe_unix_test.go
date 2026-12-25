//go:build unix

package scan

import (
	"os"
	"path/filepath"
	"testing"
)

// rootAllocOfRescan returns the root's allocation as a new scan counts it.
func rootAllocOfRescan(t *testing.T, root string) int64 {
	t.Helper()
	return scanDone(t, root, Options{Workers: 2}).Tree.Root.alloc.Load()
}

// A new hard link to a file that had one name at the scan is a further
// link of it, though only the new link's folder is listed again (inotify
// does not report the old name's link count change to its folder).
func TestProbeNewLinkToSingleFile(t *testing.T) {
	root := t.TempDir()
	j := func(p ...string) string { return filepath.Join(append([]string{root}, p...)...) }
	write(t, j("a", "f.bin"), 100_000)
	mkdir(t, j("b"))
	s := scanDone(t, root, Options{Workers: 2})
	before := s.Tree.Root.alloc.Load()
	if err := os.Link(j("a", "f.bin"), j("b", "g.bin")); err != nil {
		t.Skipf("no hard links here: %v", err)
	}
	res, err := s.Refresh([]Dirty{{Path: j("b")}})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Tree.Root.alloc.Load(); got != before {
		t.Fatalf("root allocates %d after the new link, want %d (the file once)", got, before)
	}
	if want := rootAllocOfRescan(t, root); before != want {
		t.Fatalf("rescan allocates %d, want %d", want, before)
	}
	g := s.Tree.Get(idOf(t, s.Tree, "b/g.bin"))
	if !g.has(flagLinked) || g.alloc.Load() != 0 {
		t.Errorf("the new link: linked %v, alloc %d", g.has(flagLinked), g.alloc.Load())
	}
	if s.Progress().Alloc != before {
		t.Errorf("progress alloc %d, want %d", s.Progress().Alloc, before)
	}
	if len(res.Changed) == 0 {
		t.Error("no change reported")
	}
	// Listing the old name's folder later changes nothing.
	if _, err := s.Refresh([]Dirty{{Path: j("a")}, {Path: j("b")}}); err != nil {
		t.Fatal(err)
	}
	if got := s.Tree.Root.alloc.Load(); got != before {
		t.Fatalf("root allocates %d after listing both, want %d", got, before)
	}
}

// When the link carrying a file's data and the spare are both deleted, a
// third link in the tree takes the data over, though its folder is not
// listed again.
func TestProbeOrphanedLinks(t *testing.T) {
	root := t.TempDir()
	j := func(p ...string) string { return filepath.Join(append([]string{root}, p...)...) }
	write(t, j("a", "f.bin"), 100_000)
	mkdir(t, j("b"))
	mkdir(t, j("c"))
	if err := os.Link(j("a", "f.bin"), j("b", "f.bin")); err != nil {
		t.Skipf("no hard links here: %v", err)
	}
	if err := os.Link(j("a", "f.bin"), j("c", "f.bin")); err != nil {
		t.Fatal(err)
	}
	s := scanDone(t, root, Options{Workers: 1})
	before := s.Tree.Root.alloc.Load()
	key, ok := fileKey(j("a", "f.bin"))
	if !ok {
		t.Fatal("no key")
	}
	g := s.hard.byKey[key]
	if g == nil || g.carrier == nil || g.spare == nil {
		t.Fatalf("group %+v", g)
	}
	carrier, spare := s.Tree.path(g.carrier), s.Tree.path(g.spare)
	for _, p := range []string{carrier, spare} {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Refresh([]Dirty{{Path: filepath.Dir(carrier)}, {Path: filepath.Dir(spare)}}); err != nil {
		t.Fatal(err)
	}
	if got := s.Tree.Root.alloc.Load(); got != before {
		t.Fatalf("root allocates %d, want %d: the third link still holds the data", got, before)
	}
	if want := rootAllocOfRescan(t, root); before != want {
		t.Fatalf("rescan allocates %d, want %d", want, before)
	}
}
