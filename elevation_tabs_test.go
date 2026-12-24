package main

import (
	"path/filepath"
	"slices"
	"testing"

	"diskvis/internal/configdir"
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
