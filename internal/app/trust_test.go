package app

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"moraina/internal/configdir"
	"moraina/internal/dupes"
	"moraina/internal/elevate"
	"moraina/internal/fileops"
	"moraina/internal/scan"
	"moraina/internal/snapshot"
)

// rewrite saves the snapshot at path again with its metadata changed by fn,
// as a crafted file would be: unsealed.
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

// resave saves the snapshot at path again, as Moraina re-saves a scan it
// trusts, with the origin changed by fn: sealed.
func resave(t *testing.T, path string, fn func(o *scan.Origin)) string {
	t.Helper()
	tr, meta, err := snapshot.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	o := &scan.Origin{File: path, TakenAt: meta.TakenAt, Host: meta.Host, OS: meta.OS, Volume: meta.Volume}
	fn(o)
	sc := scan.Loaded(tr, 1, meta.Progress(), nil, o)
	out := filepath.Join(t.TempDir(), "resaved"+snapshot.Ext)
	if err := snapshot.WriteFile(context.Background(), out, tr, snapshot.MetaFor(sc, "test")); err != nil {
		t.Fatal(err)
	}
	return out
}

// tamper edits the metadata of the snapshot at path in place of its bytes,
// keeping everything else, the seal included: what someone the file was
// shared with could do.
func tamper(t *testing.T, path string, fn func(m map[string]any)) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	n := binary.LittleEndian.Uint32(data[12:16])
	var m map[string]any
	if err := json.Unmarshal(data[16:16+n], &m); err != nil {
		t.Fatal(err)
	}
	fn(m)
	head, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	out := slices.Clone(data[:16])
	binary.LittleEndian.PutUint32(out[12:], uint32(len(head)))
	out = append(append(out, head...), data[16+n:]...)
	file := filepath.Join(t.TempDir(), "tampered"+snapshot.Ext)
	writeBytes(t, file, out)
	return file
}

// A snapshot counts as made here only if its seal checks out: a host name
// or an installation ID proves nothing, and neither does a seal over other
// content.
func TestMadeHere(t *testing.T) {
	skipInServerMode(t) // trash, reveal: errServerMode
	cfg := t.TempDir()
	t.Setenv(configdir.EnvOverride, cfg)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "f.bin"), 100)
	writeFile(t, filepath.Join(root, "g.bin"), 50)
	s := &DiskService{}
	sc := s.testScan(t, root)
	saved := filepath.Join(t.TempDir(), "saved"+snapshot.Ext)
	if err := s.saveScanTo(sc.Generation, saved); err != nil {
		t.Fatal(err)
	}
	meta, err := snapshot.ReadMeta(saved)
	if err != nil {
		t.Fatal(err)
	}
	if meta.InstallID != "" || meta.Seal == "" {
		t.Fatalf("saved with install ID %q, seal %q", meta.InstallID, meta.Seal)
	}
	if info, err := s.OpenScan(saved, 0); err != nil || info.Snapshot.Remote {
		t.Fatalf("our own snapshot: %+v, %v", info, err)
	}

	oldID := strings.Repeat("ef", 16)
	writeBytes(t, filepath.Join(cfg, "install-id"), []byte(oldID+"\n"))

	// Autosaves of earlier versions, unsealed, with the old ID or (older
	// still) none and this computer's name, are trusted as long as they
	// are unchanged; files put there later are not.
	dir, _ := autosaveDir()
	oldAuto := filepath.Join(dir, "old-1"+snapshot.Ext)
	veryOld := filepath.Join(dir, "old-2"+snapshot.Ext)
	otherID := filepath.Join(dir, "old-3"+snapshot.Ext)
	for file, id := range map[string]string{oldAuto: oldID, veryOld: "", otherID: strings.Repeat("cd", 16)} {
		data, err := os.ReadFile(rewrite(t, saved, func(m *snapshot.Meta) { m.InstallID = id }))
		if err != nil {
			t.Fatal(err)
		}
		writeBytes(t, file, data)
	}
	om, _ := snapshot.ReadMeta(oldAuto)
	if !madeHere(&om, oldAuto) {
		t.Error("an old autosave with our old ID is not trusted")
	}
	vm, _ := snapshot.ReadMeta(veryOld)
	if !madeHere(&vm, veryOld) {
		t.Error("an old autosave without an ID is not trusted")
	}
	xm, _ := snapshot.ReadMeta(otherID)
	if madeHere(&xm, otherID) {
		t.Error("an old autosave with another ID is trusted")
	}
	vm.RootPath = `\\attacker\share\x`
	if madeHere(&vm, veryOld) {
		t.Error("a network root is trusted")
	}
	// The list is made once.
	later := filepath.Join(dir, "later"+snapshot.Ext)
	data, _ := os.ReadFile(oldAuto)
	writeBytes(t, later, data)
	if lm, _ := snapshot.ReadMeta(later); madeHere(&lm, later) {
		t.Error("an autosave added after the list was made is trusted")
	}
	// A changed one is not.
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(oldAuto, future, future); err != nil {
		t.Fatal(err)
	}
	if madeHere(&om, oldAuto) {
		t.Error("a changed old autosave is trusted")
	}

	// Our installation's old ID, as every file of earlier versions
	// carried it, in a file that is not an old autosave.
	crafted := map[string]string{
		"old install ID": rewrite(t, saved, func(m *snapshot.Meta) { m.InstallID = oldID }),
		"no ID":          rewrite(t, saved, func(m *snapshot.Meta) { m.InstallID = "" }),
		// Shared, edited and sent back with its seal: the totals inflated.
		"edited metadata": tamper(t, saved, func(m map[string]any) { m["bytes"] = 400e9 }),
		"made-up seal":    tamper(t, saved, func(m map[string]any) { m["seal"] = strings.Repeat("ab", 32) }),
	}
	for name, file := range crafted {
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
		// Nor does saving it again.
		again := filepath.Join(t.TempDir(), "again"+snapshot.Ext)
		if err := s.saveScanTo(info.Generation, again); err != nil {
			t.Fatal(err)
		}
		if info, _ := s.OpenScan(again, 0); !info.Snapshot.Remote {
			t.Errorf("%s: trusted once saved again", name)
		}
	}

	// Another system never is.
	if m := (snapshot.Meta{RootPath: root, OS: "plan9", Sealed: true}); madeHere(&m, saved) {
		t.Error("a scan of another system is trusted")
	}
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
	if err := s.saveScanTo(sc.Generation, saved); err != nil {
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
	g2, id2 := open(resave(t, saved, func(o *scan.Origin) { o.Volume = "DEADBEEF" }))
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
	skipInServerMode(t) // trash, reveal: errServerMode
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
	skipInServerMode(t) // trash, reveal: errServerMode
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

// An elevated instance keeps its config in its user's folder only if no
// folder there is a link, and never in another account's: then in a
// private folder deleted when it quits.
func TestElevatedConfig(t *testing.T) {
	t.Cleanup(func() { privateConfig = "" })
	t.Cleanup(configdir.Release)
	use := func(dir string, foreign bool) string {
		t.Helper()
		t.Setenv(configdir.EnvOverride, dir)
		privateConfig = ""
		useElevatedConfig(foreign)
		got, _ := configdir.Dir()
		return got
	}
	own := filepath.Join(t.TempDir(), "Moraina")
	if got := use(own, false); got != own || privateConfig != "" {
		t.Errorf("own folder: config in %q", got)
	}
	if _, err := os.Stat(filepath.Join(own, autosaveSubdir)); err != nil {
		t.Errorf("autosave folder not prepared: %v", err)
	}
	configdir.Release() // kept open; the test deletes it
	// Another account: a private folder.
	got := use(own, true)
	if got == own || privateConfig == "" || got != privateConfig {
		t.Errorf("another account: config in %q", got)
	}
	removePrivateConfig()
	if _, err := os.Stat(got); err == nil {
		t.Error("the private folder is left behind")
	}
	// The user's folder a link: a private folder too.
	base := t.TempDir()
	linked := filepath.Join(base, "Moraina")
	if out, err := linkDir(t, t.TempDir(), linked); err != nil {
		t.Skipf("cannot make a link: %v: %s", err, out)
	}
	if got := use(linked, false); got == linked || privateConfig == "" {
		t.Errorf("linked folder: config in %q", got)
	}
	removePrivateConfig()
}

// The private config folder is guarded with its autosave folder; if that
// fails it is deleted and not used.
func TestNewPrivateConfig(t *testing.T) {
	t.Cleanup(configdir.Release)
	dir, err := newPrivateConfig(configdir.Guard)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, autosaveSubdir)); err != nil {
		t.Errorf("autosave folder not prepared: %v", err)
	}
	configdir.Release()
	_ = os.RemoveAll(dir)

	var made string
	_, err = newPrivateConfig(func(d string, sub ...string) error {
		made = d
		if len(sub) != 1 || sub[0] != autosaveSubdir {
			t.Errorf("guarded subfolders %q", sub)
		}
		return errors.New("a link")
	})
	if err == nil {
		t.Fatal("a folder that failed the guard is used")
	}
	if _, serr := os.Stat(made); made == "" || serr == nil {
		t.Errorf("unguarded folder %q left behind", made)
	}
}

// An elevated instance that dropped an inherited $MORAINA_CONFIG_DIR uses
// a private folder, like one running as another account; only then does
// its user's own folder come in.
func TestElevatedPrivate(t *testing.T) {
	asked := false
	foreign := func(v bool) func() bool {
		return func() bool { asked = true; return v }
	}
	if !elevatedPrivate(true, foreign(false)) || asked {
		t.Error("dropped override: not private")
	}
	if !elevatedPrivate(false, foreign(true)) {
		t.Error("another account: not private")
	}
	if elevatedPrivate(false, foreign(false)) {
		t.Error("own account, no override: private")
	}
}

// A server build, even elevated, leaves its config folder to
// useServerConfig.
func TestElevatedConfigApplies(t *testing.T) {
	if elevatedConfigApplies(false) {
		t.Error("applies unelevated")
	}
	if got := elevatedConfigApplies(true); got == serverMode {
		t.Errorf("elevated: applies = %v in serverMode = %v", got, serverMode)
	}
}

// linkDir makes link point to the folder target: a junction on Windows,
// as any program of the user could make, a symbolic link elsewhere.
func linkDir(t *testing.T, target, link string) ([]byte, error) {
	if runtime.GOOS == "windows" {
		return exec.CommandContext(t.Context(), "cmd", "/c", "mklink", "/J", link, target).CombinedOutput()
	}
	return nil, os.Symlink(target, link)
}
