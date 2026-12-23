package main

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"diskvis/internal/configdir"
	"diskvis/internal/drive"
	"diskvis/internal/volumes"
)

// analyzedTab scans root, installs the scan and maps it; it skips where
// the disk map is not available.
func analyzedTab(t *testing.T, s *DiskService, root string) *openScan {
	t.Helper()
	sc := s.testScan(t, root)
	st, err := s.AnalyzeDiskMap(context.Background(), sc.Generation)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Supported || st.Summary == nil {
		t.Skipf("no disk map here: %s", st.Reason)
	}
	tab, err := s.tabFor(sc.Generation)
	if err != nil {
		t.Fatal(err)
	}
	return tab
}

// TestDiskMapStale: moving a file to the trash (here: removing it from
// the tree) marks the map stale, and the file is no longer listed in its
// cell.
func TestDiskMapStale(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "keep.bin"), 256<<10)
	writeFile(t, filepath.Join(root, "gone.bin"), 256<<10)
	s := &DiskService{}
	tab := analyzedTab(t, s, root)
	gen := tab.sc.Generation
	if st, _ := s.DiskMapStatus(gen); st.Stale {
		t.Fatal("stale right after the analysis")
	}
	var gone uint32
	for _, f := range tab.sc.Tree.MapFiles(tab.sc.Tree.Root.ID) {
		if f.Name == "gone.bin" {
			gone = f.ID
		}
	}
	cellOf := func() (int, int) {
		// The cell holding gone.bin's data, in a map of 4096 cells.
		hl, err := s.DiskMapHighlight(gen, []uint32{gone}, 4096)
		if err != nil {
			t.Fatal(err)
		}
		for i, b := range hl {
			if b == 1 {
				return i, len(hl)
			}
		}
		t.Skip("gone.bin was not mapped")
		return 0, 0
	}
	cell, n := cellOf()
	listed := func() bool {
		c, err := s.DiskMapCell(gen, cell, n)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range c.Files {
			if f.ID == gone {
				return true
			}
		}
		return false
	}
	if !listed() {
		t.Fatal("gone.bin not listed in its cell before the removal")
	}
	if err := tab.sc.Remove(gone); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.DiskMapStatus(gen); !st.Stale {
		t.Error("not stale after a removal")
	}
	if listed() {
		t.Error("the removed file is still listed in its cell")
	}
	// Analyzing again brings the map up to date.
	if st, err := s.AnalyzeDiskMap(context.Background(), gen); err != nil || st.Stale {
		t.Errorf("after analyzing again: stale %v, %v", st.Stale, err)
	}
}

// TestDiskMapClosed: closing the scan lets go of the map.
func TestDiskMapClosed(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.bin"), 256<<10)
	s := &DiskService{}
	tab := analyzedTab(t, s, root)
	s.CloseScan(tab.sc.Generation)
	tab.dmap.mu.Lock()
	m := tab.dmap.m
	tab.dmap.mu.Unlock()
	if m != nil {
		t.Error("the map is kept after the scan was closed")
	}
}

// TestDiskMapStatusCached: the volume list and the drive are asked once
// per scan, not on every status poll, and a drive that does not answer
// does not hold the status up.
func TestDiskMapStatusCached(t *testing.T) {
	t.Setenv(configdir.EnvOverride, t.TempDir())
	if v, ok := volumeOf(t.TempDir()); ok && v.Network {
		t.Skip("the temp folder is on a network drive")
	}
	s := &DiskService{}
	oldTimeout := driveTimeout
	driveTimeout = 200 * time.Millisecond
	t.Cleanup(func() { driveTimeout = oldTimeout })
	var lists, drives atomic.Int32
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	oldList, oldDrive := listVolumes, driveOf
	t.Cleanup(func() { listVolumes, driveOf = oldList, oldDrive })
	listVolumes = func() []volumes.Volume {
		lists.Add(1)
		return oldList()
	}
	driveOf = func(string) (drive.Info, error) {
		drives.Add(1)
		<-block // a drive that hangs
		return drive.Info{}, nil
	}
	sc := s.testScan(t, t.TempDir())
	tab, err := s.tabFor(sc.Generation)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	for range 3 {
		st := diskMapStatus(tab)
		if st.DriveError != errDriveTimeout.Error() || st.Drive.Kind != drive.KindUnknown {
			t.Errorf("drive %+v, error %q", st.Drive, st.DriveError)
		}
	}
	if d := time.Since(start); d > driveTimeout+2*time.Second {
		t.Errorf("three status calls took %v", d)
	}
	if lists.Load() != 1 || drives.Load() != 1 {
		t.Errorf("volumes listed %d times, drive asked %d times; want once each", lists.Load(), drives.Load())
	}
}
