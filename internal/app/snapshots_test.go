package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"moraina/internal/configdir"
	"moraina/internal/scan"
	"moraina/internal/settings"
	"moraina/internal/snapshot"
)

func writeFile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

// testScan scans root to the end and opens it in a new tab.
func (s *DiskService) testScan(t *testing.T, root string) *scan.Scan {
	t.Helper()
	sc, err := scan.Start(root, s.nextGeneration(), scan.Options{Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	<-sc.Idle()
	if _, err := s.install(sc, 0); err != nil {
		t.Fatal(err)
	}
	return sc
}

func TestAutosaveAndCompare(t *testing.T) {
	skipInServerMode(t) // it writes nothing to the config folder
	cfg := t.TempDir()
	t.Setenv(configdir.EnvOverride, cfg)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a", "one.bin"), 1000)
	s := &DiskService{}
	if _, err := s.store().Update(func(v *settings.Settings) { v.Snapshots.AutosaveKeep = 2 }); err != nil {
		t.Fatal(err)
	}

	if _, err := s.Compare(1, ""); err == nil {
		t.Fatal("compare without a scan")
	}
	first := s.testScan(t, root)
	if _, err := s.autosave(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Compare(first.Generation, ""); err == nil || !strings.Contains(err.Error(), "no earlier scan") {
		t.Fatalf("compare with only its own autosave: %v", err)
	}

	time.Sleep(5 * time.Millisecond) // a later start time, so a later file name
	writeFile(t, filepath.Join(root, "a", "two.bin"), 5000)
	second := s.testScan(t, root)
	if _, err := s.autosave(t.Context(), second); err != nil {
		t.Fatal(err)
	}
	if b := s.Baselines(second.Generation); len(b) != 1 || b[0].TakenAt != first.StartedAt().UnixMilli() {
		t.Fatalf("baselines = %+v", b)
	}
	info, err := s.Compare(second.Generation, "")
	if err != nil {
		t.Fatal(err)
	}
	if info.Change.Size != 5000 || !info.SameRoot || info.Generation != second.Generation {
		t.Fatalf("compare = %+v", info)
	}
	rows, err := s.CompareRows(second.Generation, []uint32{second.Tree.Root.ID}, "size", true)
	if err != nil || len(rows) < 2 || rows[1].Name != "a" || rows[1].Change == nil || rows[1].Change.Size != 5000 {
		t.Fatalf("compare rows = %+v, %v", rows, err)
	}
	grew, err := s.GrewMost(second.Generation, second.Tree.Root.ID, 10, "size")
	if err != nil || len(grew) != 1 || grew[0].Name != "two.bin" {
		t.Fatalf("grew most = %+v, %v", grew, err)
	}

	// A third scan: only the newest two autosaves of the folder are kept.
	time.Sleep(5 * time.Millisecond)
	third := s.testScan(t, root)
	if _, err := s.CompareRows(third.Generation, nil, "size", false); !errors.Is(err, errNoCompare) {
		t.Fatalf("rows of another tab's comparison: %v", err)
	}
	// The first tab's file is kept while the tab is open.
	firstFile := s.ownFile(first)
	if _, err := s.autosave(t.Context(), third); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(filepath.Join(cfg, "scans")); len(entries) != 3 {
		t.Fatalf("%d autosaves kept, want 3 (one per open tab)", len(entries))
	}
	if _, err := os.Stat(firstFile); err != nil {
		t.Fatalf("the open tab's autosave was deleted: %v", err)
	}
	s.CloseScan(first.Generation)
	fourth := s.testScan(t, root)
	if _, err := s.autosave(t.Context(), fourth); err != nil {
		t.Fatal(err)
	}
	s.CloseScan(fourth.Generation)
	entries, _ := os.ReadDir(filepath.Join(cfg, "scans"))
	if len(entries) != 3 {
		t.Fatalf("%d autosaves kept, want 3 (two open tabs, then the newest)", len(entries))
	}
	if _, err := os.Stat(firstFile); err == nil {
		t.Fatal("the closed tab's old autosave was kept")
	}
	if r := s.RecentScans(10); len(r) != 1 || !r[0].Autosave || r[0].Remote {
		t.Fatalf("recent = %+v", r)
	}
}

func TestOpenScan(t *testing.T) {
	skipInServerMode(t) // trash, reveal: errServerMode
	t.Setenv(configdir.EnvOverride, t.TempDir())
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "f.bin"), 100)
	s := &DiskService{}
	sc := s.testScan(t, root)

	local := filepath.Join(t.TempDir(), "local"+snapshot.Ext)
	if err := s.saveScanTo(sc.Generation, local); err != nil {
		t.Fatal(err)
	}
	info, err := s.OpenScan(local, 0)
	if err != nil {
		t.Fatal(err)
	}
	if info.Snapshot == nil || info.Snapshot.Remote || info.Generation <= sc.Generation {
		t.Fatalf("open = %+v", info)
	}
	rows, _ := s.Rows(info.Generation, []uint32{info.RootID}, "size")
	if len(rows) != 2 || rows[1].Name != "f.bin" {
		t.Fatalf("rows = %+v", rows)
	}
	// The file is still there and unchanged: it may be moved to the trash.
	cand, err := s.PrepareTrash(info.Generation, []uint32{rows[1].ID})
	if err != nil || len(cand) != 1 || cand[0].Refused != "" || cand[0].Snapshot == 0 {
		t.Fatalf("prepare trash = %+v, %v", cand, err)
	}
	// Once it changed, it may not.
	writeFile(t, filepath.Join(root, "f.bin"), 200)
	if cand, _ := s.PrepareTrash(info.Generation, []uint32{rows[1].ID}); len(cand) != 1 || cand[0].Refused == "" {
		t.Fatalf("prepare trash of a changed file = %+v", cand)
	}
	if r := s.RecentScans(10); len(r) != 1 || r[0].Path != local {
		t.Fatalf("recent = %+v", r)
	}

	// A scan from another computer: no file actions.
	tr, meta, err := snapshot.LoadFile(local)
	if err != nil {
		t.Fatal(err)
	}
	meta.Host, meta.InstallID = "elsewhere", strings.Repeat("ab", 16)
	remote := filepath.Join(t.TempDir(), "remote"+snapshot.Ext)
	if err := snapshot.WriteFile(context.Background(), remote, tr, meta); err != nil {
		t.Fatal(err)
	}
	info, err = s.OpenScan(remote, info.Generation)
	if err != nil || !info.Snapshot.Remote || info.Snapshot.Host != "elsewhere" {
		t.Fatalf("open remote = %+v, %v", info, err)
	}
	rows, _ = s.Rows(info.Generation, []uint32{info.RootID}, "size")
	if err := s.Reveal(info.Generation, rows[1].ID); !errors.Is(err, errRemote) {
		t.Fatalf("reveal on a remote scan: %v", err)
	}
	if err := s.Open(info.Generation, rows[1].ID); !errors.Is(err, errRemote) {
		t.Fatalf("open on a remote scan: %v", err)
	}
	if cand, _ := s.PrepareTrash(info.Generation, []uint32{rows[1].ID}); len(cand) != 1 || cand[0].Refused == "" {
		t.Fatalf("prepare trash on a remote scan = %+v", cand)
	}
	if res := s.Trash(info.Generation, []uint32{rows[1].ID}); res[0].OK {
		t.Fatal("trash on a remote scan succeeded")
	}
	if _, err := os.Stat(filepath.Join(root, "f.bin")); err != nil {
		t.Fatal("the file is gone")
	}

	// Not a snapshot at all.
	bogus := filepath.Join(t.TempDir(), "x"+snapshot.Ext)
	writeFile(t, bogus, 10)
	if _, err := s.OpenScan(bogus, 0); !errors.Is(err, errNoSnapshot) {
		t.Fatalf("open a bogus file: %v", err)
	}
}

func TestRootKey(t *testing.T) {
	if rootKey(`C:\Users`) == rootKey(`D:\Users`) {
		t.Error("different folders share a key")
	}
	if strings.ContainsAny(rootKey(`C:\`), `\:`) {
		t.Errorf("key %q has path characters", rootKey(`C:\`))
	}
}

func TestSnapshotSettings(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv(configdir.EnvOverride, cfg)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a", "one.bin"), 1000)
	s := &DiskService{}
	if v := s.GetSettings().Snapshots; !v.Autosave || v.AutosaveKeep != 10 {
		t.Fatalf("default snapshot settings %+v", v)
	}
	v := s.GetSettings()
	v.Snapshots.AutosaveKeep = 5000
	if out, _ := s.SetSettings(v); out.Snapshots.AutosaveKeep != settings.MaxAutosaveKeep {
		t.Fatalf("keep not clamped: %d", out.Snapshots.AutosaveKeep)
	}
	v.Snapshots = settings.Snapshots{Autosave: false, AutosaveKeep: 0}
	if out, _ := s.SetSettings(v); out.Snapshots.AutosaveKeep != 1 {
		t.Fatalf("keep not clamped: %d", out.Snapshots.AutosaveKeep)
	}
	// Autosave off: a finished scan is not saved.
	sc := s.testScan(t, root)
	tab, _ := s.tabFor(sc.Generation)
	s.scanFinished(tab)
	s.snap.saving.Wait()
	if list := s.RecentScans(10); len(list) != 0 {
		t.Fatalf("autosaved with autosave off: %+v", list)
	}
	// Opening a saved scan follows showHidden.
	path := filepath.Join(t.TempDir(), "s"+snapshotExt)
	if err := s.saveScanTo(sc.Generation, path); err != nil {
		t.Fatal(err)
	}
	v.Display.ShowHidden = false
	if _, err := s.SetSettings(v); err != nil {
		t.Fatal(err)
	}
	info, err := s.OpenScan(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if opened, _ := s.scanFor(info.Generation); opened.Tree.ShowsHidden() {
		t.Error("the opened scan shows hidden items")
	}
}

// TestSweepAutosaveTemps: temporary files of saves that never finished are
// deleted once they are old; young ones may be a save in progress.
func TestSweepAutosaveTemps(t *testing.T) {
	skipInServerMode(t) // it writes nothing to the config folder
	t.Setenv(configdir.EnvOverride, t.TempDir())
	dir, err := autosaveDir()
	if err != nil {
		t.Fatal(err)
	}
	old, young, keep := filepath.Join(dir, ".moraina-1.tmp"), filepath.Join(dir, ".moraina-2.tmp"), filepath.Join(dir, "a-1"+snapshotExt)
	for _, p := range []string{old, young, keep} {
		writeFile(t, p, 10)
	}
	past := time.Now().Add(-2 * staleTempAge)
	for _, p := range []string{old, keep} {
		if err := os.Chtimes(p, past, past); err != nil {
			t.Fatal(err)
		}
	}
	sweepAutosaveTemps()
	for p, want := range map[string]bool{old: false, young: true, keep: true} {
		if _, err := os.Stat(p); (err == nil) != want {
			t.Errorf("%s: exists %v, want %v", filepath.Base(p), err == nil, want)
		}
	}
}

// TestAutosaveStopsWithTab: closing the tab stops its autosave.
func TestAutosaveStopsWithTab(t *testing.T) {
	skipInServerMode(t) // it writes nothing to the config folder
	t.Setenv(configdir.EnvOverride, t.TempDir())
	s := &DiskService{}
	sc := s.testScan(t, t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.autosave(ctx, sc); !errors.Is(err, context.Canceled) {
		t.Fatalf("autosave of a closed tab: %v", err)
	}
	dir, _ := autosaveDir()
	if list, _ := os.ReadDir(dir); len(list) != 0 {
		t.Errorf("left %d files", len(list))
	}
}

// An autosave is not remembered as a recent file, however the case of its
// folder is spelled where names ignore case.
func TestAddRecentSkipsAutosaves(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	dir, err := autosaveDir()
	if err != nil {
		t.Fatal(err)
	}
	spelled := dir
	if snapshot.FoldCase(runtime.GOOS) {
		spelled = strings.ToUpper(dir)
	}
	addRecent(filepath.Join(spelled, "auto"+snapshot.Ext))
	if got := readRecent(); len(got) != 0 {
		t.Errorf("recent = %v, want no autosave", got)
	}
	mine := filepath.Join(t.TempDir(), "mine"+snapshot.Ext)
	addRecent(mine)
	if got := readRecent(); len(got) != 1 || got[0] != mine {
		t.Errorf("recent = %v, want %s", got, mine)
	}
}

// A scan saved before format 1.2, which did not flag further hard links,
// says so where its insights may count them twice; a current one does not.
func TestOpenScanOldLinks(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	s := &DiskService{}
	info, err := s.OpenScan(filepath.Join("..", "snapshot", "testdata", "v1.1.moraina"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if info.Snapshot == nil || !info.Snapshot.LinksUnknown {
		t.Fatalf("1.1 snapshot: %+v", info.Snapshot)
	}
	if in, err := s.Insights(info.Generation, info.RootID, "size"); err != nil || !in.LinksUnknown {
		t.Fatalf("insights of the 1.1 snapshot %+v, %v", in, err)
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "f.bin"), 100)
	sc := s.testScan(t, root)
	saved := filepath.Join(t.TempDir(), "now"+snapshot.Ext)
	if err := s.saveScanTo(sc.Generation, saved); err != nil {
		t.Fatal(err)
	}
	info, err = s.OpenScan(saved, 0)
	if err != nil {
		t.Fatal(err)
	}
	if info.Snapshot.LinksUnknown {
		t.Fatal("a current snapshot says its hard links are unknown")
	}
	if in, err := s.Insights(info.Generation, info.RootID, "size"); err != nil || in.LinksUnknown {
		t.Fatalf("insights %+v, %v", in, err)
	}
}
