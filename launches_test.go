package main

import (
	"path/filepath"
	"slices"
	"testing"

	"moraina/internal/configdir"
)

func TestLaunchQueue(t *testing.T) {
	var none *launchQueue
	if none.hold(LaunchTab{tabScan, "x"}) || none.take() != nil {
		t.Fatal("a nil queue held something")
	}
	q := &launchQueue{}
	a, b := LaunchTab{tabOpen, "a.moraina"}, LaunchTab{tabScan, "b"}
	if !q.hold(a) || !q.hold(b) {
		t.Fatal("not held before the frontend loaded")
	}
	if got := q.take(); !slices.Equal(got, []LaunchTab{a, b}) {
		t.Fatalf("took %+v", got)
	}
	if q.hold(a) || q.take() != nil {
		t.Fatal("held after the frontend loaded")
	}
}

func TestLaunchRequests(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "s.moraina")
	got := launchRequests(parseArgs([]string{"--new-tab", "--scan", dir, "--open", file}))
	want := []LaunchRequest{{ScanPath: dir}, {OpenPath: file}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v", got)
	}
	for _, r := range want {
		if back, ok := launchRequest(launchTab(r)); !ok || back != r {
			t.Fatalf("%+v came back as %+v", r, back)
		}
	}
}

// TestOpenedWithFileAtStart: saved scans Finder opens before the window has
// loaded become the tabs Startup returns, after the command line's.
func TestOpenedWithFileAtStart(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	dir := t.TempDir()
	f1, f2 := filepath.Join(dir, "1.moraina"), filepath.Join(dir, "2.moraina")
	q := &launchQueue{}
	integ := &IntegrationService{launches: q}

	// One file, nothing on the command line: it is the saved scan to open.
	integ.openedWithFile(f1)
	integ.openedWithFile("")
	s := &DiskService{launches: q}
	st := s.Startup()
	if st.OpenPath != f1 || len(st.Tabs) != 0 || len(st.Session) != 0 {
		t.Fatalf("startup = %+v", st)
	}
	// After that it goes to the window as an event (no app in a test: it
	// must not be queued, nor panic).
	integ.openedWithFile(f2)
	if q.take() != nil {
		t.Fatal("queued after the frontend loaded")
	}

	// Two files and a folder on the command line: three tabs, the first
	// file shown.
	q = &launchQueue{}
	integ = &IntegrationService{launches: q}
	integ.openedWithFile(f1)
	integ.openedWithFile(f2)
	l := parseArgs([]string{"--scan", dir})
	s = &DiskService{launches: q, startPath: l.scanPath, startTabs: l.tabs, activeTab: l.active}
	st = s.Startup()
	want := []LaunchTab{{tabScan, dir}, {tabOpen, f1}, {tabOpen, f2}}
	if !slices.Equal(st.Tabs, want) || st.ActiveTab != 1 {
		t.Fatalf("startup = %+v", st)
	}
}
