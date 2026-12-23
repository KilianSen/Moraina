package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"diskvis/internal/configdir"
	"diskvis/internal/settings"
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
