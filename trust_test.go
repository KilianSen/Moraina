package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"diskvis/internal/configdir"
	"diskvis/internal/dupes"
	"diskvis/internal/elevate"
	"diskvis/internal/fileops"
	"diskvis/internal/scan"
	"diskvis/internal/snapshot"
)

// rewrite saves the snapshot at path again with its metadata changed by fn,
// as a crafted file would be.
func rewrite(t *testing.T, path string, fn func(m *snapshot.Meta)) string {
	t.Helper()
	tr, meta, err := snapshot.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	fn(&meta)
	out := filepath.Join(t.TempDir(), "crafted"+snapshot.Ext)
	if err := snapshot.WriteFile(context.Background(), out, tr, meta); err != nil {
		t.Fatal(err)
	}
	return out
}

// A snapshot only counts as made here with this installation's ID; a host
// name proves nothing.
func TestMadeHere(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv(configdir.EnvOverride, cfg)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "f.bin"), 100)
	s := &DiskService{}
	sc := s.testScan(t, root)
	saved := filepath.Join(t.TempDir(), "saved"+snapshot.Ext)
	if err := s.SaveScanTo(sc.Generation, saved); err != nil {
		t.Fatal(err)
	}
	meta, err := snapshot.ReadMeta(saved)
	if err != nil {
		t.Fatal(err)
	}
	if meta.InstallID != snapshot.InstallID() || meta.InstallID == "" {
		t.Fatalf("saved with install ID %q, ours is %q", meta.InstallID, snapshot.InstallID())
	}
	if !madeHere(&meta, saved) {
		t.Error("our own snapshot is not trusted")
	}

	// The victim's host name, another installation's ID.
	other := rewrite(t, saved, func(m *snapshot.Meta) { m.InstallID = strings.Repeat("cd", 16) })
	// The victim's host name and no ID, as files before IDs: not an
	// autosave, not listed before.
	legacy := rewrite(t, saved, func(m *snapshot.Meta) { m.InstallID = "" })
	for name, file := range map[string]string{"another ID": other, "no ID": legacy} {
		info, err := s.OpenScan(file, 0)
		if err != nil {
			t.Fatal(err)
		}
		if !info.Snapshot.Remote {
			t.Errorf("%s: trusted as made here", name)
		}
		rows, _ := s.Rows(info.Generation, []uint32{info.RootID}, "size")
		if err := s.Reveal(info.Generation, rows[1].ID); !errors.Is(err, errRemote) {
			t.Errorf("%s: reveal = %v", name, err)
		}
		// Opening it once does not make it trusted the next time.
		if info, _ := s.OpenScan(file, 0); !info.Snapshot.Remote {
			t.Errorf("%s: trusted when opened again", name)
		}
	}

	// A file without an ID that was among the recent scans before this
	// version ran is trusted; its root on a network share never is.
	cfg2 := t.TempDir()
	t.Setenv(configdir.EnvOverride, cfg2)
	writeBytes(t, filepath.Join(cfg2, "recent-scans.json"), []byte(`[`+jsonString(legacy)+`]`))
	lm, _ := snapshot.ReadMeta(legacy)
	if !madeHere(&lm, legacy) {
		t.Error("a file listed before install IDs is not trusted")
	}
	lm.RootPath = `\\attacker\share\x`
	if madeHere(&lm, legacy) {
		t.Error("a network root is trusted without an install ID")
	}
	// The list is made once: files added to the recent list later are not.
	addRecent(other)
	if got := legacyList(); len(got) != 1 {
		t.Errorf("legacy list = %q", got)
	}
	// An autosave without an ID is trusted.
	dir, _ := autosaveDir()
	auto := filepath.Join(dir, "x"+snapshot.Ext)
	if m := (snapshot.Meta{RootPath: root, Host: snapshot.Hostname(), OS: lm.OS}); !madeHere(&m, auto) {
		t.Error("an autosave is not trusted")
	}
	// Another system never is.
	if m := (snapshot.Meta{RootPath: root, OS: "plan9", InstallID: snapshot.InstallID()}); madeHere(&m, auto) {
		t.Error("a scan of another system is trusted")
	}
}

func jsonString(s string) string {
	return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"`
}

// A folder of a saved scan is only moved if it still looks as it did.
func TestSavedFolderCheck(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	root := t.TempDir()
	for _, n := range []string{"a", "b", "c", "d"} {
		writeFile(t, filepath.Join(root, "dir", n), 10)
	}
	s := &DiskService{}
	sc := s.testScan(t, root)
	saved := filepath.Join(t.TempDir(), "saved"+snapshot.Ext)
	if err := s.SaveScanTo(sc.Generation, saved); err != nil {
		t.Fatal(err)
	}
	open := func(file string) (int, uint32) {
		info, err := s.OpenScan(file, 0)
		if err != nil {
			t.Fatal(err)
		}
		o, _ := s.scanFor(info.Generation)
		id, ok := o.Tree.Lookup(filepath.Join(root, "dir"))
		if !ok {
			t.Fatal("no dir")
		}
		return info.Generation, id
	}
	refused := func(gen int, id uint32) string {
		c, err := s.PrepareTrash(gen, []uint32{id})
		if err != nil {
			t.Fatal(err)
		}
		return c[0].Refused
	}
	gen, id := open(saved)
	if r := refused(gen, id); r != "" {
		t.Fatalf("unchanged folder refused: %s", r)
	}
	// Recorded on another volume.
	g2, id2 := open(rewrite(t, saved, func(m *snapshot.Meta) { m.Volume = "DEADBEEF" }))
	if r := refused(g2, id2); !strings.Contains(r, "drive") {
		t.Errorf("folder on another volume: %q", r)
	}
	// Replaced by another folder of the same name.
	if err := os.RemoveAll(filepath.Join(root, "dir")); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"x", "y", "z"} {
		writeFile(t, filepath.Join(root, "dir", n), 10)
	}
	if r := refused(gen, id); !strings.Contains(r, "no longer looks") {
		t.Errorf("replaced folder: %q", r)
	}
	// A live scan is not second-guessed.
	live := s.testScan(t, root)
	lid, _ := live.Tree.Lookup(filepath.Join(root, "dir"))
	if r := refused(live.Generation, lid); r != "" {
		t.Errorf("live folder refused: %s", r)
	}
}

// Trash succeeds when live refresh dropped the node while the item was
// being moved. Nothing is moved: the trash call is faked.
func TestTrashNodeGoneMeanwhile(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "f.bin"), 10)
	s := &DiskService{}
	sc := s.testScan(t, root)
	id, _ := sc.Tree.Lookup(filepath.Join(root, "f.bin"))
	old := trashFile
	t.Cleanup(func() { trashFile = old })
	trashFile = func(string, fileops.Expect, uintptr) error { return sc.Remove(id) }
	if res := s.Trash(sc.Generation, []uint32{id}); !res[0].OK {
		t.Errorf("trash = %+v", res)
	}
}

// An instance elevated as another account refuses moving to the trash.
func TestForeignUserTrash(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "f.bin"), 10)
	s := &DiskService{}
	sc := s.testScan(t, root)
	id, _ := sc.Tree.Lookup(filepath.Join(root, "f.bin"))
	t.Cleanup(func() { elevate.SetLaunchingUser("") })
	elevate.SetLaunchingUser("S-1-5-21-1-2-3-1001")
	c, err := s.PrepareTrash(sc.Generation, []uint32{id})
	if err != nil || !strings.Contains(c[0].Refused, "another account") {
		t.Errorf("prepare = %+v, %v", c, err)
	}
	if !s.Startup().ForeignUser {
		t.Error("startup does not tell")
	}
}

// A copy edited since the search is no longer a copy: it leaves its group,
// and a copy whose only other copy was edited is not moved.
func TestDuplicatesStale(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	root := t.TempDir()
	data := make([]byte, 64<<10)
	for i := range data {
		data[i] = byte(i * 31)
	}
	for _, n := range []string{"a", "b", "c"} {
		writeBytes(t, filepath.Join(root, n), data)
	}
	s := &DiskService{}
	sc := s.testScan(t, root)
	if _, err := s.FindDuplicates(context.Background(), sc.Generation, sc.Tree.Root.ID, DupOptions{MinSize: 1}); err != nil {
		t.Fatal(err)
	}
	a, _ := sc.Tree.Lookup(filepath.Join(root, "a"))
	b, _ := sc.Tree.Lookup(filepath.Join(root, "b"))
	c, _ := sc.Tree.Lookup(filepath.Join(root, "c"))

	// Edit c: live refresh keeps its node with the new size.
	writeBytes(t, filepath.Join(root, "c"), append(data, 1))
	if _, err := sc.Refresh([]scan.Dirty{{Path: root}}); err != nil {
		t.Fatal(err)
	}
	if it, _ := sc.Tree.Node(c); it.Size != int64(len(data))+1 {
		t.Fatalf("refresh did not update c: %+v", it)
	}
	page, err := s.DuplicateGroups(sc.Generation, 0, 10, "size")
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || page.Groups[0].Count != 2 {
		t.Fatalf("after editing a copy: %+v", page)
	}
	for _, f := range page.Groups[0].Files {
		if f.ID == c {
			t.Error("the edited copy is still listed")
		}
	}
	// a and b chosen, c kept: c is no copy any more.
	cand, err := s.PrepareTrash(sc.Generation, []uint32{a, b})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range cand {
		if x.Refused != staleCopiesRefusal {
			t.Errorf("%s: refused %q, want the stale refusal", x.Path, x.Refused)
		}
	}
	// Edit b too: a alone is left, and moving it alone is refused.
	writeBytes(t, filepath.Join(root, "b"), append(data, 2))
	if _, err := sc.Refresh([]scan.Dirty{{Path: root}}); err != nil {
		t.Fatal(err)
	}
	if page, _ := s.DuplicateGroups(sc.Generation, 0, 10, "size"); page.Total != 0 {
		t.Errorf("a group of one left: %+v", page)
	}
	if res := s.Trash(sc.Generation, []uint32{a}); res[0].OK || res[0].Error != staleCopiesRefusal {
		t.Errorf("trash of the last true copy = %+v", res)
	}
	if _, err := os.Stat(filepath.Join(root, "a")); err != nil {
		t.Fatal("a is gone")
	}
	// The edited copies themselves can go.
	if why := takesAll(sc.Tree, dupes.Group{}, map[uint32]bool{b: true}); why != "" {
		t.Errorf("empty group: %q", why)
	}
}
