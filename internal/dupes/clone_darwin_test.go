package dupes

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// TestClonesAPFS makes real clones (clonefile, as cp -c and Finder's
// Duplicate do) in a temporary folder on APFS: a and its clone b form a
// clone set and count once; a plain copy is in no set; e, a clone of a
// changed since, may share blocks, as does the copy f of it, which shares
// none.
func TestClonesAPFS(t *testing.T) {
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }
	orig := data(1, 2*mib)
	write(t, path("a"), orig)
	if err := unix.Clonefile(path("a"), path("b"), 0); err != nil {
		if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EXDEV) {
			t.Skipf("no clones in %s: %v", dir, err)
		}
		t.Fatal(err)
	}
	write(t, path("c"), orig)
	if err := unix.Clonefile(path("a"), path("e"), 0); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path("e"), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte("changed"), 100); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	edited, err := os.ReadFile(path("e"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, path("f"), edited)

	tree := scanned(t, dir)
	res, err := Find(context.Background(), tree.DupCandidates(tree.Root.ID, 1), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Groups) != 2 {
		t.Fatalf("groups %v, want {a b c} and {e f}", names(res.Groups))
	}
	got := map[string]Member{}
	for _, g := range res.Groups {
		for _, m := range g.Files {
			got[filepath.Base(m.File.Path)] = m
		}
	}
	a, b, c := got["a"], got["b"], got["c"]
	if a.Clone == 0 || a.Clone != b.Clone || c.Clone != 0 || c.MayShare {
		t.Errorf("clone sets a %d, b %d, c %d (may share %v); want a and b in one set, c in none", a.Clone, b.Clone, c.Clone, c.MayShare)
	}
	if e := got["e"]; e.Clone != 0 || !e.MayShare {
		t.Errorf("changed clone e: set %d, may share %v; want no set, may share", e.Clone, e.MayShare)
	}
	if f := got["f"]; f.Clone != 0 || f.MayShare {
		t.Errorf("plain copy f: set %d, may share %v; want neither", f.Clone, f.MayShare)
	}
	for _, g := range res.Groups {
		if g.Size == 2*mib && len(g.Files) == 3 && wastedOf(g) != 2*mib {
			t.Errorf("{a b c} wastes %d, want %d (the clones count once)", wastedOf(g), 2*mib)
		}
	}
}
