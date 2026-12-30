package scan

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A refresh told of a rename says which new node each renamed one became,
// the folders below a renamed folder included, so that the UI keeps them
// expanded and selected.
func TestRefreshRenamed(t *testing.T) {
	root := t.TempDir()
	j := func(p ...string) string { return filepath.Join(append([]string{root}, p...)...) }
	write(t, j("a", "b", "c", "f.bin"), 100)
	write(t, j("a", "g.bin"), 10)
	write(t, j("x", "y.bin"), 10)
	mkdir(t, j("dest"))
	s := scanDone(t, root, Options{Workers: 2})
	old := map[string]uint32{}
	for _, rel := range []string{"a", "a/b", "a/b/c", "a/g.bin", "x/y.bin"} {
		old[rel] = idOf(t, s.Tree, rel)
	}

	// A folder renamed in its folder.
	if err := os.Rename(j("a"), j("z")); err != nil {
		t.Fatal(err)
	}
	res, err := s.RefreshRenamed([]Dirty{{Path: root}}, []Rename{{From: j("a"), To: j("z")}})
	if err != nil {
		t.Fatal(err)
	}
	moved := map[uint32]uint32{}
	for _, m := range res.Moved {
		moved[m.From] = m.To
	}
	for rel, want := range map[string]string{"a": "z", "a/b": "z/b", "a/b/c": "z/b/c"} {
		if got, ok := moved[old[rel]]; !ok || got != idOf(t, s.Tree, want) {
			t.Errorf("%s: moved to %d (%v), want %s (%d)", rel, got, ok, want, idOf(t, s.Tree, want))
		}
	}
	if _, ok := moved[old["a/g.bin"]]; ok {
		t.Error("a file below the renamed folder is mapped: only folders are")
	}
	if len(res.Moved) != 3 {
		t.Errorf("moved %v, want 3 folders", res.Moved)
	}

	// A file moved to another folder.
	if err := os.Rename(j("x", "y.bin"), j("dest", "y.bin")); err != nil {
		t.Fatal(err)
	}
	res, err = s.RefreshRenamed([]Dirty{{Path: j("x")}, {Path: j("dest")}},
		[]Rename{{From: j("x", "y.bin"), To: j("dest", "y.bin")}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Moved) != 1 || res.Moved[0] != (Moved{old["x/y.bin"], idOf(t, s.Tree, "dest/y.bin")}) {
		t.Errorf("moved %v", res.Moved)
	}
}

// A rename that did not happen as reported (the old node is still there,
// or the new path holds something else) maps nothing.
func TestRefreshRenamedNot(t *testing.T) {
	root := t.TempDir()
	j := func(p ...string) string { return filepath.Join(append([]string{root}, p...)...) }
	write(t, j("a", "f.bin"), 100)
	write(t, j("file"), 10)
	s := scanDone(t, root, Options{Workers: 2})
	mkdir(t, j("b"))
	res, err := s.RefreshRenamed([]Dirty{{Path: root}}, []Rename{
		{From: j("a"), To: j("b")},       // a is still there
		{From: j("nope"), To: j("file")}, // never in the tree
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Moved) != 0 {
		t.Fatalf("moved %v", res.Moved)
	}
	if err := os.Remove(j("file")); err != nil {
		t.Fatal(err)
	}
	mkdir(t, j("file2"))
	res, err = s.RefreshRenamed([]Dirty{{Path: root}}, []Rename{{From: j("file"), To: j("file2")}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Moved) != 0 {
		t.Fatalf("a file mapped to a folder: %v", res.Moved)
	}
}

// Live passes the renames the watcher reports on: a renamed folder's new
// node is known as the old one's.
func TestLiveRename(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "old", "sub", "f.bin"), 1000)
	s := scanDone(t, root, Options{Workers: 2})
	oldID, subID := idOf(t, s.Tree, "old"), idOf(t, s.Tree, "old/sub")
	changes := make(chan RefreshResult, 100)
	l, err := s.Live(LiveOptions{
		Quiet: 50 * time.Millisecond, MaxDelay: 300 * time.Millisecond,
		OnChange: func(r RefreshResult) { changes <- r },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Stop)
	if err := os.Rename(filepath.Join(root, "old"), filepath.Join(root, "new")); err != nil {
		t.Fatal(err)
	}
	moved := map[uint32]uint32{}
	deadline := time.After(15 * time.Second)
	for len(moved) < 2 {
		select {
		case r := <-changes:
			for _, m := range r.Moved {
				moved[m.From] = m.To
			}
		case <-deadline:
			t.Fatalf("moved %v, want old and old/sub", moved)
		}
	}
	if moved[oldID] != idOf(t, s.Tree, "new") || moved[subID] != idOf(t, s.Tree, "new/sub") {
		t.Fatalf("moved %v", moved)
	}
}
