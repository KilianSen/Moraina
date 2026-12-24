package scan

import (
	"os"
	"path/filepath"
	"testing"
)

// followedSize checks that the link at path is followed and that the root
// holds want bytes.
func followedSize(t *testing.T, s *Scan, path string, want int64) {
	t.Helper()
	id, ok := s.Tree.Lookup(path)
	if !ok {
		t.Fatalf("%s is not in the tree", path)
	}
	s.Tree.mu.RLock()
	n := s.Tree.nodes[id]
	followed := n.has(flagFollowed)
	s.Tree.mu.RUnlock()
	if !followed {
		t.Errorf("%s is not followed", path)
	}
	if got := s.Tree.Root.Size(); got != want {
		t.Errorf("root %d bytes, want %d", got, want)
	}
}

// A followed link re-pointed into its old target, and back, is followed
// again: the old target is no longer claimed once the link is replaced.
func TestRefreshFollowedIntoOldTarget(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	data := filepath.Join(base, "data")
	sub := filepath.Join(data, "sub")
	write(t, filepath.Join(root, "r.bin"), 10)
	write(t, filepath.Join(data, "a.bin"), 1_000)
	write(t, filepath.Join(sub, "b.bin"), 3_000)
	link := filepath.Join(root, "l")
	mklink(t, data, link)
	opts := Options{FollowLinks: true}
	s := scanDone(t, root, opts)
	followedSize(t, s, link, 4_010)

	retarget := func(to string, want int64) {
		t.Helper()
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
		mklink(t, to, link)
		if _, err := s.Refresh([]Dirty{{Path: root}}); err != nil {
			t.Fatal(err)
		}
		followedSize(t, s, link, want)
		sameAsRescan(t, s, opts)
	}
	retarget(sub, 3_010)
	retarget(data, 4_010)
}

// A link found in a folder that is removed before its listing is patched
// does not keep its target claimed: once the folder is back, the link is
// followed.
func TestRefreshFollowFolderGone(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	data := filepath.Join(base, "data")
	dir := filepath.Join(root, "dir")
	write(t, filepath.Join(root, "r.bin"), 10)
	write(t, filepath.Join(dir, "d.bin"), 100)
	write(t, filepath.Join(data, "a.bin"), 1_000)
	opts := Options{FollowLinks: true}
	s := scanDone(t, root, opts)
	dirID, ok := s.Tree.Lookup(dir)
	if !ok {
		t.Fatal("dir is not in the tree")
	}
	link := filepath.Join(dir, "l")
	mklink(t, data, link)

	// The folder is removed (from the tree: trashed and restored, or a
	// checkout) between its listing and its patch.
	removed := false
	s.opts.list = func(p string, v *volInfo) ([]entry, error) {
		out, err := listDir(p, v)
		if !removed && filepath.Clean(p) == dir {
			removed = true
			if err := s.Remove(dirID); err != nil {
				t.Error(err)
			}
		}
		return out, err
	}
	if _, err := s.Refresh([]Dirty{{Path: dir}}); err != nil {
		t.Fatal(err)
	}
	if !removed {
		t.Fatal("dir was not listed")
	}
	s.opts.list = listDir
	if _, err := s.Refresh([]Dirty{{Path: root}}); err != nil {
		t.Fatal(err)
	}
	followedSize(t, s, link, 1_110)
	sameAsRescan(t, s, opts)
}

// A link re-pointed between two attempts at patching its folder (Remove
// ran meanwhile) is followed to where it points now.
func TestRefreshFollowRetry(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	one, two := filepath.Join(base, "one"), filepath.Join(base, "two")
	dir := filepath.Join(root, "dir")
	write(t, filepath.Join(root, "r.bin"), 10)
	write(t, filepath.Join(root, "other.bin"), 5)
	write(t, filepath.Join(dir, "d.bin"), 100)
	write(t, filepath.Join(one, "a.bin"), 1_000)
	write(t, filepath.Join(two, "b.bin"), 3_000)
	opts := Options{FollowLinks: true}
	s := scanDone(t, root, opts)
	other, ok := s.Tree.Lookup(filepath.Join(root, "other.bin"))
	if !ok {
		t.Fatal("other.bin is not in the tree")
	}
	if err := os.Remove(filepath.Join(root, "other.bin")); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "l")
	mklink(t, one, link)

	calls := 0
	s.opts.list = func(p string, v *volInfo) ([]entry, error) {
		if filepath.Clean(p) != dir {
			return listDir(p, v)
		}
		calls++
		if calls == 2 {
			// Re-pointed before the second listing.
			if err := os.Remove(link); err != nil {
				t.Error(err)
			}
			mklink(t, two, link)
		}
		out, err := listDir(p, v)
		if calls == 1 {
			// Remove runs after the first listing: it is listed again.
			if err := s.Remove(other); err != nil {
				t.Error(err)
			}
		}
		return out, err
	}
	if _, err := s.Refresh([]Dirty{{Path: dir}}); err != nil {
		t.Fatal(err)
	}
	if calls < 2 {
		t.Fatalf("dir listed %d times, want a second attempt", calls)
	}
	s.opts.list = listDir
	followedSize(t, s, link, 3_110)
	if _, ok := s.Tree.Lookup(filepath.Join(link, "b.bin")); !ok {
		t.Error("the new target's file is not shown")
	}
	sameAsRescan(t, s, opts)
	// The first target is not claimed: a new link to it is followed.
	link2 := filepath.Join(root, "l2")
	mklink(t, one, link2)
	if _, err := s.Refresh([]Dirty{{Path: root}}); err != nil {
		t.Fatal(err)
	}
	followedSize(t, s, link2, 4_110)
}

// A followed link removed from the tree (moved to the trash) gives up its
// target: a new link to it, or to a folder inside it, is followed.
func TestRemoveFollowedReleases(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	data := filepath.Join(base, "data")
	write(t, filepath.Join(root, "r.bin"), 10)
	write(t, filepath.Join(root, "dir", "d.bin"), 100)
	write(t, filepath.Join(data, "a.bin"), 1_000)
	write(t, filepath.Join(data, "sub", "b.bin"), 3_000)
	link := filepath.Join(root, "dir", "l")
	mklink(t, data, link)
	opts := Options{FollowLinks: true}
	s := scanDone(t, root, opts)
	followedSize(t, s, link, 4_110)

	// The folder holding the link goes, links and all.
	dirID, _ := s.Tree.Lookup(filepath.Join(root, "dir"))
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(root, "dir")); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(dirID); err != nil {
		t.Fatal(err)
	}
	link2 := filepath.Join(root, "l2")
	mklink(t, filepath.Join(data, "sub"), link2)
	if _, err := s.Refresh([]Dirty{{Path: root}}); err != nil {
		t.Fatal(err)
	}
	followedSize(t, s, link2, 3_010)
	sameAsRescan(t, s, opts)
}
