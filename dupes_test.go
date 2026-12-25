package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"

	"moraina/internal/configdir"
	"moraina/internal/dupes"
	"moraina/internal/elevate"
	"moraina/internal/scan"
	"moraina/internal/settings"
)

func writeBytes(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFindDuplicates(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	// A cache kept in this test's config folder, forgotten after it.
	dupCache = sync.OnceValue(newDupCache)
	t.Cleanup(func() { dupCache = sync.OnceValue(newDupCache) })
	root := t.TempDir()
	big := make([]byte, 3<<20)
	for i := range big {
		big[i] = byte(i * 7)
	}
	small := make([]byte, 300<<10)
	for i := range small {
		small[i] = byte(i * 13)
	}
	writeBytes(t, filepath.Join(root, "a", "big1"), big)
	writeBytes(t, filepath.Join(root, "b", "big2"), big)
	writeBytes(t, filepath.Join(root, "b", "big3"), big)
	writeBytes(t, filepath.Join(root, "a", "small1"), small)
	writeBytes(t, filepath.Join(root, "b", "small2"), small)

	s := &DiskService{}
	if _, err := s.DuplicateGroups(1, 0, 10, "size"); err == nil {
		t.Error("groups without a scan")
	}
	sc := s.testScan(t, root)
	gen := sc.Generation
	if _, err := s.DuplicateGroups(gen, 0, 10, "size"); !errors.Is(err, errNoDupes) {
		t.Errorf("groups before searching: %v", err)
	}
	if _, err := s.FindDuplicates(context.Background(), gen+1, sc.Tree.Root.ID, DupOptions{}); err == nil {
		t.Error("searched a stale generation")
	}

	// The default minimum (1 MiB) leaves the small files out.
	sum, err := s.FindDuplicates(context.Background(), gen, sc.Tree.Root.ID, DupOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if sum.MinSize != settings.DefaultDupMinSize || sum.Groups != 1 || sum.Wasted != 2*int64(len(big)) || sum.Cancelled {
		t.Errorf("summary = %+v", sum)
	}

	sum, err = s.FindDuplicates(context.Background(), gen, sc.Tree.Root.ID, DupOptions{MinSize: 1})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Groups != 2 {
		t.Fatalf("with no minimum: %+v", sum)
	}
	// The hashes are kept in the config folder for the next session (not
	// as administrator: see newDupCache).
	if path, _ := configdir.File(dupCacheFile); !elevate.IsElevated() {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("duplicates cache not saved: %v", err)
		}
	}
	page, err := s.DuplicateGroups(gen, 0, 1, "size")
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || page.Files != 5 || len(page.Groups) != 1 {
		t.Fatalf("page = %+v", page)
	}
	g := page.Groups[0]
	if g.Count != 3 || g.Size != int64(len(big)) || g.Wasted != 2*int64(len(big)) {
		t.Errorf("first group = %+v", g)
	}
	next, err := s.DuplicateGroups(gen, 1, 10, "alloc")
	if err != nil {
		t.Fatal(err)
	}
	if len(next.Groups) != 1 || next.Groups[0].Count != 2 {
		t.Fatalf("second page = %+v", next)
	}

	ids := func(g DupGroup) []uint32 {
		out := make([]uint32, 0, len(g.Files))
		for _, f := range g.Files {
			out = append(out, f.ID)
		}
		return out
	}
	// Every copy chosen one by one: refused, every one of them.
	cands, err := s.PrepareTrash(gen, ids(g))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cands {
		if c.Refused != allCopiesRefusal {
			t.Errorf("%s: refused = %q, want every copy refused", c.Path, c.Refused)
		}
	}
	// Two of three: fine.
	cands, err = s.PrepareTrash(gen, ids(g)[1:])
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cands {
		if c.Refused != "" {
			t.Errorf("%s refused: %s", c.Path, c.Refused)
		}
	}
	// A folder that holds a copy, with the others chosen: still every copy.
	a, _ := sc.Tree.Lookup(filepath.Join(root, "a"))
	b2, _ := sc.Tree.Lookup(filepath.Join(root, "b", "big2"))
	b3, _ := sc.Tree.Lookup(filepath.Join(root, "b", "big3"))
	if got := s.allCopies(sc, []uint32{a, b2, b3}); got[b2] == "" || got[b3] == "" {
		t.Errorf("folder plus copies: %v", got)
	}
	// Folders alone are not second-guessed.
	b, _ := sc.Tree.Lookup(filepath.Join(root, "b"))
	if got := s.allCopies(sc, []uint32{a, b}); len(got) != 0 {
		t.Errorf("two folders: %v", got)
	}

	// A copy moved to the trash (removed from the tree) leaves the group.
	if err := sc.Remove(b2); err != nil {
		t.Fatal(err)
	}
	page, err = s.DuplicateGroups(gen, 0, 10, "size")
	if err != nil {
		t.Fatal(err)
	}
	if page.Groups[0].Count != 2 || page.Wasted != int64(len(big))+int64(len(small)) {
		t.Errorf("after removing a copy: %+v", page)
	}
	if err := sc.Remove(b3); err != nil {
		t.Fatal(err)
	}
	page, err = s.DuplicateGroups(gen, 0, 10, "size")
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || page.Groups[0].Size != int64(len(small)) {
		t.Errorf("after removing two copies: %+v", page)
	}
}

func TestCancelDuplicates(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	root := t.TempDir()
	b := make([]byte, 4<<20)
	for i := range 30 {
		writeBytes(t, filepath.Join(root, "f", strconv.Itoa(i)), b)
	}
	s := &DiskService{}
	sc := s.testScan(t, root)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	sum, err := s.FindDuplicates(ctx, sc.Generation, sc.Tree.Root.ID, DupOptions{})
	if err != nil || !sum.Cancelled {
		t.Errorf("cancelled search: %+v, %v", sum, err)
	}
	s.CancelDuplicates(sc.Generation) // nothing running: no effect
}

// A copy whose first name was moved to the trash stays in its group under
// a hard link that is still there.
func TestLiveGroupsHardLink(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	root := t.TempDir()
	data := make([]byte, 64<<10)
	for i := range data {
		data[i] = byte(i * 5)
	}
	writeBytes(t, filepath.Join(root, "x"), data)
	writeBytes(t, filepath.Join(root, "z"), data)
	if err := os.Link(filepath.Join(root, "x"), filepath.Join(root, "y")); err != nil {
		t.Skipf("no hard links here: %v", err)
	}
	s := &DiskService{}
	sc := s.testScan(t, root)
	file := func(name string) scan.DupFile {
		id, ok := sc.Tree.Lookup(filepath.Join(root, name))
		if !ok {
			t.Fatalf("%s not scanned", name)
		}
		it, _ := sc.Tree.Node(id)
		return scan.DupFile{ID: id, Path: filepath.Join(root, name), Size: it.Size, Alloc: it.Alloc, MTime: it.MTime}
	}
	x, y, z := file("x"), file("y"), file("z")
	groups := []dupes.Group{{Size: int64(len(data)), Files: []dupes.Member{{File: x, Links: []scan.DupFile{y}}, {File: z}}}}
	if err := sc.Remove(x.ID); err != nil {
		t.Fatal(err)
	}
	got := liveGroups(sc.Tree, groups, scan.ModeSize)
	if len(got) != 1 || got[0].Count != 2 {
		t.Fatalf("groups = %+v, want one of two copies (y and z)", got)
	}
	paths := []string{got[0].Files[0].Path, got[0].Files[1].Path}
	if !slices.Equal(paths, []string{y.Path, z.Path}) {
		t.Errorf("copies %v, want %s and %s", paths, y.Path, z.Path)
	}
}

// Clones of each other (APFS, reflinks, ReFS block clones) count once in
// the wasted space, in both modes, and a copy that may share its blocks
// counts not at all; the copies keep their clone marks for the view.
func TestLiveGroupsClones(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	root := t.TempDir()
	data := make([]byte, 64<<10)
	for i := range data {
		data[i] = byte(i * 7)
	}
	for _, n := range []string{"a", "b", "c", "d"} {
		writeBytes(t, filepath.Join(root, n), data)
	}
	s := &DiskService{}
	sc := s.testScan(t, root)
	file := func(name string) scan.DupFile {
		id, ok := sc.Tree.Lookup(filepath.Join(root, name))
		if !ok {
			t.Fatalf("%s not scanned", name)
		}
		it, _ := sc.Tree.Node(id)
		return scan.DupFile{ID: id, Path: filepath.Join(root, name), Size: it.Size, Alloc: it.Alloc, MTime: it.MTime}
	}
	size := int64(len(data))
	a, b, c, d := file("a"), file("b"), file("c"), file("d")
	groups := []dupes.Group{{Size: size, Files: []dupes.Member{
		{File: a, Clone: 1}, {File: b, Clone: 1}, {File: c}, {File: d, MayShare: true},
	}}}
	got := liveGroups(sc.Tree, groups, scan.ModeSize)
	if len(got) != 1 || got[0].Count != 4 || got[0].Wasted != size {
		t.Fatalf("size mode: %+v, want 4 copies wasting one copy's %d", got, size)
	}
	if got[0].Files[0].Clone != 1 || got[0].Files[1].Clone != 1 || got[0].Files[2].Clone != 0 || !got[0].Files[3].MayShare {
		t.Errorf("marks: %+v", got[0].Files)
	}
	// Units: the clone set (at its larger copy) and c; the larger is kept.
	if alloc := liveGroups(sc.Tree, groups, scan.ModeAlloc); alloc[0].Wasted != min(max(a.Alloc, b.Alloc), c.Alloc) || alloc[0].Wasted <= 0 {
		t.Errorf("alloc mode wasted %d (allocs %d %d %d)", alloc[0].Wasted, a.Alloc, b.Alloc, c.Alloc)
	}
	// Only clones: nothing to free, still listed.
	only := []dupes.Group{{Size: size, Files: []dupes.Member{{File: a, Clone: 1}, {File: b, Clone: 1}}}}
	if got := liveGroups(sc.Tree, only, scan.ModeSize); len(got) != 1 || got[0].Wasted != 0 {
		t.Errorf("clones only: %+v", got)
	}
}
