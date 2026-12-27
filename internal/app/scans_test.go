package app

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"moraina/internal/configdir"
	"moraina/internal/scan"
	"moraina/internal/settings"
)

// startTestScan starts a scan of root without installing it.
func (s *DiskService) startTestScan(t *testing.T, root string) *scan.Scan {
	t.Helper()
	sc, err := scan.Start(root, s.nextGeneration(), scan.Options{Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	<-sc.Idle()
	return sc
}

func TestScansIsolated(t *testing.T) {
	skipInServerMode(t) // trash, reveal: errServerMode
	t.Setenv(configdir.EnvOverride, t.TempDir())
	rootA, rootB := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(rootA, "only-in-a.bin"), 100)
	writeFile(t, filepath.Join(rootB, "only-in-b.bin"), 200)
	writeFile(t, filepath.Join(rootB, "second-b.bin"), 300)
	s := &DiskService{}
	a, b := s.testScan(t, rootA), s.testScan(t, rootB)
	if a.Generation == b.Generation {
		t.Fatal("two scans share a generation")
	}
	rowsA, err := s.Rows(a.Generation, []uint32{a.Tree.Root.ID}, "size")
	if err != nil || len(rowsA) != 2 || rowsA[1].Name != "only-in-a.bin" {
		t.Fatalf("rows of A = %+v, %v", rowsA, err)
	}
	rowsB, err := s.Rows(b.Generation, []uint32{b.Tree.Root.ID}, "size")
	if err != nil || len(rowsB) != 3 {
		t.Fatalf("rows of B = %+v, %v", rowsB, err)
	}
	// The same ID names a different item in each scan: each call answers
	// for the scan it names.
	id := rowsA[1].ID
	pa, _ := s.Path(a.Generation, id)
	pb, _ := s.Path(b.Generation, id)
	if filepath.Dir(pa) != rootA || filepath.Dir(pb) != rootB {
		t.Fatalf("paths of ID %d: %q in A, %q in B", id, pa, pb)
	}
	if list := s.OpenScans(); len(list) != 2 || list[0].Generation != a.Generation || list[1].Memory <= 0 {
		t.Fatalf("open scans = %+v", list)
	}

	// Closing A leaves B alone; A's IDs are refused from then on.
	s.CloseScan(a.Generation)
	if _, err := s.Rows(a.Generation, nil, "size"); !errors.Is(err, errClosed) {
		t.Fatalf("rows of a closed scan: %v", err)
	}
	if res := s.Trash(a.Generation, []uint32{id}); res[0].OK || res[0].Error != errClosed.Error() {
		t.Fatalf("trash in a closed scan = %+v", res)
	}
	select {
	case <-a.Done():
	default:
		t.Fatal("the closed scan was not stopped")
	}
	if _, err := s.Node(b.Generation, rowsB[1].ID); err != nil {
		t.Fatalf("B after closing A: %v", err)
	}
	if _, err := s.Rows(99, nil, "size"); !errors.Is(err, errNoScan) {
		t.Fatalf("rows of an unknown generation: %v", err)
	}
}

func TestReplaceScan(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "f.bin"), 100)
	s := &DiskService{}
	first := s.testScan(t, root)

	// Two rescans of the tab: the second may be installed first.
	r1, r2 := s.startTestScan(t, root), s.startTestScan(t, root)
	if _, err := s.install(r2, first.Generation); err != nil {
		t.Fatal(err)
	}
	if _, err := s.install(r1, first.Generation); !errors.Is(err, errSuperseded) {
		t.Fatalf("an older rescan installed over a newer one: %v", err)
	}
	if _, err := s.Rows(first.Generation, nil, "size"); !errors.Is(err, errStale) {
		t.Fatalf("rows of a replaced scan: %v", err)
	}
	// In order, the second follows the first into the tab.
	r3, r4 := s.startTestScan(t, root), s.startTestScan(t, root)
	if _, err := s.install(r3, r2.Generation); err != nil {
		t.Fatal(err)
	}
	if _, err := s.install(r4, r2.Generation); err != nil {
		t.Fatalf("a later rescan after an earlier one: %v", err)
	}
	if list := s.OpenScans(); len(list) != 1 || list[0].Generation != r4.Generation {
		t.Fatalf("open scans = %+v", list)
	}
	select {
	case <-r3.Done():
	default:
		t.Error("the replaced scan was not stopped")
	}
	// A scan for a tab that was closed meanwhile is refused.
	r5 := s.startTestScan(t, root)
	s.CloseScan(r4.Generation)
	if _, err := s.install(r5, r4.Generation); !errors.Is(err, errClosed) {
		t.Fatalf("scan for a closed tab: %v", err)
	}
	if _, err := s.StartScan(root, r4.Generation); !errors.Is(err, errClosed) {
		t.Fatalf("StartScan for a closed tab: %v", err)
	}
	// StartScan in a new tab, then closing it.
	info, err := s.StartScan(root, 0)
	if err != nil || info.RootPath != root || info.Generation <= r5.Generation {
		t.Fatalf("StartScan = %+v, %v", info, err)
	}
	s.CloseScan(info.Generation)
	if len(s.OpenScans()) != 0 {
		t.Fatal("the closed scan is still open")
	}
}

func TestMaxScans(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	root := t.TempDir()
	s := &DiskService{}
	for range maxScans {
		s.testScan(t, root)
	}
	if _, err := s.install(s.startTestScan(t, root), 0); !errors.Is(err, errTooManyScans) {
		t.Fatalf("tab %d: %v", maxScans+1, err)
	}
	if _, err := s.StartScan(root, 0); !errors.Is(err, errTooManyScans) {
		t.Fatalf("StartScan in tab %d: %v", maxScans+1, err)
	}
	// Replacing one is still fine.
	if _, err := s.install(s.startTestScan(t, root), s.OpenScans()[0].Generation); err != nil {
		t.Fatal(err)
	}
}

func TestCloseStopsJobs(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	root := t.TempDir()
	// Equal files, so that each is read in full; either outcome below is
	// fine, so a few MiB do (not 160).
	b := make([]byte, 1<<20)
	for i := range 16 {
		writeBytes(t, filepath.Join(root, "f", strconv.Itoa(i)), b)
	}
	s := &DiskService{}
	sc := s.testScan(t, root)
	other := s.testScan(t, root)
	tab, _ := s.tabFor(sc.Generation)
	type result struct {
		sum DupSummary
		err error
	}
	done := make(chan result, 1)
	go func() {
		sum, err := s.FindDuplicates(context.Background(), sc.Generation, sc.Tree.Root.ID, DupOptions{MinSize: 1})
		done <- result{sum, err}
	}()
	time.Sleep(20 * time.Millisecond)
	s.CloseScan(sc.Generation)
	select {
	case r := <-done:
		// Either it finished before the close or it was stopped by it.
		if r.err != nil && !errors.Is(r.err, errDupStarted) {
			t.Fatalf("duplicates after close: %+v, %v", r.sum, r.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("closing the scan did not stop finding duplicates")
	}
	if !tab.closed() {
		t.Fatal("the tab's context was not cancelled")
	}
	// A search of a closed scan is refused; the other tab still searches.
	if _, err := s.Search(context.Background(), sc.Generation, scan.SearchRequest{Query: "1"}); !errors.Is(err, errClosed) {
		t.Fatalf("search of a closed scan: %v", err)
	}
	if res, err := s.Search(context.Background(), other.Generation, scan.SearchRequest{Query: "1", Limit: 10}); err != nil || res.Total == 0 {
		t.Fatalf("search of the other tab = %+v, %v", res, err)
	}
}

func TestCompareWithScan(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a", "one.bin"), 1000)
	s := &DiskService{}
	before := s.testScan(t, root)
	writeFile(t, filepath.Join(root, "a", "two.bin"), 5000)
	after := s.testScan(t, root)
	if _, err := s.CompareWithScan(after.Generation, after.Generation); err == nil {
		t.Fatal("compared a scan with itself")
	}
	info, err := s.CompareWithScan(after.Generation, before.Generation)
	if err != nil {
		t.Fatal(err)
	}
	if info.Change.Size != 5000 || !info.SameRoot || info.Baseline != before.Generation || info.File != "" {
		t.Fatalf("compare = %+v", info)
	}
	grew, err := s.GrewMost(after.Generation, after.Tree.Root.ID, 10, "size")
	if err != nil || len(grew) != 1 || grew[0].Name != "two.bin" {
		t.Fatalf("grew most = %+v, %v", grew, err)
	}
	// The baseline tab is not being compared itself.
	if _, err := s.CompareRows(before.Generation, nil, "size", false); !errors.Is(err, errNoCompare) {
		t.Fatalf("rows of the baseline tab: %v", err)
	}
	s.StopCompare(after.Generation)
	if _, err := s.Changes(after.Generation, nil); !errors.Is(err, errNoCompare) {
		t.Fatalf("changes after StopCompare: %v", err)
	}
}

func TestSessionRestore(t *testing.T) {
	skipInServerMode(t) // it writes nothing to the config folder
	cfg := t.TempDir()
	t.Setenv(configdir.EnvOverride, cfg)
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "f.bin"), 100)
	s := &DiskService{}
	sc := s.testScan(t, root)
	saved := filepath.Join(t.TempDir(), "s"+snapshotExt)
	if err := s.saveScanTo(sc.Generation, saved); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenScan(saved, 0); err != nil {
		t.Fatal(err)
	}
	// Off by default: nothing is remembered or restored.
	if st := s.Startup(); len(st.Session) != 0 || lastSession() != nil {
		t.Fatalf("session with the setting off: %+v", st.Session)
	}
	if _, err := s.store().Update(func(v *settings.Settings) { v.Snapshots.RestoreTabs = true }); err != nil {
		t.Fatal(err)
	}
	s.saveSession()
	// The scan that was neither saved nor autosaved has no file to reopen.
	if got := lastSession(); len(got) != 1 || got[0] != saved {
		t.Fatalf("session = %q", got)
	}
	next := &DiskService{prefs: s.store()}
	if st := next.Startup(); len(st.Session) != 1 || st.ScanPath != "" {
		t.Fatalf("startup = %+v", st)
	}
	s.CloseScan(s.OpenScans()[1].Generation)
	if got := lastSession(); len(got) != 0 {
		t.Fatalf("session after closing the tab = %q", got)
	}
}

// Two Moraina processes on one config folder (a normal one and one running
// as administrator) keep each other's tabs in the session.
func TestSessionTwoInstances(t *testing.T) {
	skipInServerMode(t) // it writes nothing to the config folder
	t.Setenv(configdir.EnvOverride, t.TempDir())
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "f.bin"), 100)
	saved := func(s *DiskService, name string) string {
		sc := s.testScan(t, root)
		path := filepath.Join(t.TempDir(), name+snapshotExt)
		if err := s.saveScanTo(sc.Generation, path); err != nil {
			t.Fatal(err)
		}
		s.CloseScan(sc.Generation)
		if _, err := s.OpenScan(path, 0); err != nil {
			t.Fatal(err)
		}
		return path
	}
	a, b := &DiskService{}, &DiskService{}
	for _, s := range []*DiskService{a, b} {
		if _, err := s.store().Update(func(v *settings.Settings) { v.Snapshots.RestoreTabs = true }); err != nil {
			t.Fatal(err)
		}
	}
	fa, fb := saved(a, "a"), saved(b, "b")
	a.saveSession()
	b.saveSession()
	if got := lastSession(); len(got) != 2 || !slices.Contains(got, fa) || !slices.Contains(got, fb) {
		t.Fatalf("session = %q, want both tabs", got)
	}
	// A closes its tab: B's stays.
	a.CloseScan(a.OpenScans()[0].Generation)
	if got := lastSession(); len(got) != 1 || got[0] != fb {
		t.Fatalf("session after A closed its tab = %q", got)
	}
	// A restarts and restores B's tab too; closing it there removes it.
	c := &DiskService{prefs: a.store()}
	if st := c.Startup(); len(st.Session) != 1 {
		t.Fatalf("startup = %+v", st)
	}
	c.saveSession()
	if got := lastSession(); len(got) != 0 {
		t.Fatalf("session after the restored tab was not reopened = %q", got)
	}
}
