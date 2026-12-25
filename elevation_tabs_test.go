package main

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"moraina/internal/configdir"
	"moraina/internal/scan"
)

func TestElevatedTabArgs(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	rootA, rootB, rootC := t.TempDir(), t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(rootA, "a.bin"), 100)
	writeFile(t, filepath.Join(rootB, "b.bin"), 100)
	writeFile(t, filepath.Join(rootC, "c.bin"), 100)
	s := &DiskService{}
	a := s.testScan(t, rootA)
	// B is a saved scan that was opened: it reopens from its file.
	b := s.testScan(t, rootB)
	saved := filepath.Join(t.TempDir(), "b"+snapshotExt)
	if err := s.saveScanTo(b.Generation, saved); err != nil {
		t.Fatal(err)
	}
	opened, err := s.OpenScan(saved, b.Generation)
	if err != nil {
		t.Fatal(err)
	}
	c := s.testScan(t, rootC)

	if _, err := s.elevatedTabArgs(12345); err == nil {
		t.Fatal("no error for a scan that is not open")
	}
	got, err := s.elevatedTabArgs(c.Generation)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--scan", rootA, "--open", saved, "--scan", rootC, "--active", "2"}
	if !slices.Equal(got, want) {
		t.Fatalf("args = %q, want %q", got, want)
	}
	// What the new instance reads back.
	l := parseArgs(got)
	if len(l.tabs) != 3 || l.active != 2 || l.tabs[1] != (LaunchTab{"open", saved}) {
		t.Fatalf("parsed back: %+v", l)
	}
	next := &DiskService{startTabs: l.tabs, activeTab: l.active, prefs: s.store()}
	if st := next.Startup(); len(st.Tabs) != 3 || st.ActiveTab != 2 || st.ScanPath != "" || len(st.Session) != 0 {
		t.Fatalf("startup = %+v", st)
	}

	// The tab order the frontend set is kept.
	s.SetTabOrder([]int{c.Generation, opened.Generation, a.Generation})
	got, _ = s.elevatedTabArgs(a.Generation)
	want = []string{"--scan", rootC, "--open", saved, "--scan", rootA, "--active", "2"}
	if !slices.Equal(got, want) {
		t.Fatalf("args after reordering = %q, want %q", got, want)
	}

	// A single tab needs no --active.
	only := &DiskService{}
	o := only.testScan(t, rootA)
	if got, _ := only.elevatedTabArgs(o.Generation); !slices.Equal(got, []string{"--scan", rootA}) {
		t.Fatalf("one tab: %q", got)
	}
}

func TestElevatedTabArgsLayout(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	rootA, rootB := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(rootA, "a.bin"), 100)
	writeFile(t, filepath.Join(rootB, "b.bin"), 100)
	s := &DiskService{}
	a := s.testScan(t, rootA)
	b := s.testScan(t, rootB)

	// Empty tabs keep their place; a closed scan's tab is gone.
	s.SetTabLayout([]int{0, a.Generation, 999, 0, b.Generation}, 1)
	got, err := s.elevatedTabArgs(b.Generation)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--new-tab", "--scan", rootA, "--new-tab", "--scan", rootB, "--active", "3"}
	if !slices.Equal(got, want) {
		t.Fatalf("args = %q, want %q", got, want)
	}
	l := parseArgs(got)
	wantTabs := []LaunchTab{{tabNew, ""}, {tabScan, rootA}, {tabNew, ""}, {tabScan, rootB}}
	if !slices.Equal(l.tabs, wantTabs) || l.active != 3 || l.scanPath != rootA {
		t.Fatalf("parsed back: %+v", l)
	}

	// A scan the frontend does not list yet comes last; one that replaced
	// another in its tab takes its place.
	sc, err := scan.Start(rootA, s.nextGeneration(), scan.Options{Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	<-sc.Idle()
	if _, err := s.install(sc, a.Generation); err != nil {
		t.Fatal(err)
	}
	c := s.testScan(t, rootB)
	got, _ = s.elevatedTabArgs(c.Generation)
	want = []string{"--new-tab", "--scan", rootA, "--new-tab", "--scan", rootB, "--scan", rootB, "--active", "4"}
	if !slices.Equal(got, want) {
		t.Fatalf("args after a rescan = %q, want %q", got, want)
	}

	// Scanning a drive as administrator from the empty tab shown: it
	// takes that tab.
	s.SetTabLayout([]int{sc.Generation, 0, 0}, 1)
	got = s.elevatedScanArgs(`D:\`)
	want = []string{"--scan", rootA, "--scan", `D:\`, "--new-tab", "--scan", rootB, "--scan", rootB, "--active", "1"}
	if !slices.Equal(got, want) {
		t.Fatalf("drive from an empty tab = %q, want %q", got, want)
	}
	// From a tab with a scan: a new tab at the end.
	s.SetTabLayout([]int{sc.Generation, 0}, 0)
	got = s.elevatedScanArgs(`D:\`)
	want = []string{"--scan", rootA, "--new-tab", "--scan", rootB, "--scan", rootB, "--scan", `D:\`, "--active", "4"}
	if !slices.Equal(got, want) {
		t.Fatalf("drive from a scan's tab = %q, want %q", got, want)
	}
	// Out-of-range input is ignored rather than trusted.
	s.SetTabLayout(make([]int, maxLayout+10), maxLayout+5)
	if len(s.layout) != maxLayout || s.layoutActive != -1 {
		t.Fatalf("layout %d active %d", len(s.layout), s.layoutActive)
	}
}

func TestElevatedScanArgsNoTabs(t *testing.T) {
	s := &DiskService{}
	if got := s.elevatedScanArgs(`D:\`); !slices.Equal(got, []string{"--scan", `D:\`}) {
		t.Fatalf("got %q", got)
	}
	// Only empty tabs: they go along with the drive.
	s.SetTabLayout([]int{0, 0}, 1)
	if got := s.elevatedScanArgs(`D:\`); !slices.Equal(got, []string{"--new-tab", "--scan", `D:\`, "--active", "1"}) {
		t.Fatalf("got %q", got)
	}
	// Empty tabs alone are no command line (an update restart).
	if got, found := s.tabArgs(0, false); got != nil || found {
		t.Fatalf("got %q found %v", got, found)
	}
}

func TestLaunchTabArgsBudget(t *testing.T) {
	long, base := strings.Repeat("x", 1000), t.TempDir()
	tabs := make([]LaunchTab, 0, 10)
	for i := range 10 {
		tabs = append(tabs, LaunchTab{tabScan, filepath.Join(base, strconv.Itoa(i), long)})
	}
	// Tab 9 is shown: the ones before it are dropped from the end.
	got := launchTabArgs(tabs, 9, 6000)
	l := parseArgs(got)
	if len(l.tabs) == 0 || len(l.tabs) >= 10 || tabArgsLen(l.tabs) > 6000 {
		t.Fatalf("%d tabs kept", len(l.tabs))
	}
	if l.tabs[l.active] != tabs[9] || l.tabs[0] != tabs[0] {
		t.Fatalf("shown %+v, first %+v", l.tabs[l.active], l.tabs[0])
	}
	// One tab too long for the budget still goes.
	if got := launchTabArgs(tabs[:1], 0, 10); len(got) != 2 {
		t.Fatalf("got %q", got)
	}
	// Under budget, all of them.
	if l := parseArgs(launchTabArgs(tabs, 2, tabArgsBudget)); len(l.tabs) != 10 || l.active != 2 {
		t.Fatalf("%d tabs, active %d", len(l.tabs), l.active)
	}
}
