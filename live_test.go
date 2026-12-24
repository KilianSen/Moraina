package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"diskvis/internal/scan"
)

// waitLive waits until the live status of the scan of gen satisfies ok.
func waitLive(t *testing.T, s *DiskService, gen int, what string, ok func(LiveStatus) bool) LiveStatus {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		st := s.LiveStatus(gen)
		if ok(st) {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: live status stays %+v", what, st)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// realTempDir is a temporary folder by its real path: on macOS the
// temporary folder is behind a symbolic link (/var -> /private/var), and
// file system events name the real path.
func realTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLiveService(t *testing.T) {
	s, _ := testService(t)
	root := realTempDir(t)
	if err := os.WriteFile(filepath.Join(root, "a.bin"), make([]byte, 100), 0o644); err != nil {
		t.Fatal(err)
	}
	sc, err := scan.Start(root, s.nextGeneration(), s.scanOptions())
	if err != nil {
		t.Fatal(err)
	}
	<-sc.Idle()
	tab, err := s.install(sc, 0)
	if err != nil {
		t.Fatal(err)
	}
	if st := s.LiveStatus(1); st.State != LiveNone || st.Generation != 1 {
		t.Fatalf("before the scan finished: %+v", st)
	}
	s.startLive(tab)
	waitLive(t, s, 1, "start", func(st LiveStatus) bool { return st.State == LiveOn })

	if err := os.WriteFile(filepath.Join(root, "b.bin"), make([]byte, 5000), 0o644); err != nil {
		t.Fatal(err)
	}
	st := waitLive(t, s, 1, "change", func(st LiveStatus) bool { return st.Version > 0 })
	if st.Changed == 0 || sc.Tree.Root.Size() != 5100 {
		t.Fatalf("after a change: %+v, root size %d", st, sc.Tree.Root.Size())
	}

	// Turning the setting off stops it at once; on starts it again.
	v := s.GetSettings()
	v.Scan.Live = false
	if _, err := s.SetSettings(v); err != nil {
		t.Fatal(err)
	}
	waitLive(t, s, 1, "off", func(st LiveStatus) bool { return st.State == LiveOff })
	v.Scan.Live = true
	if _, err := s.SetSettings(v); err != nil {
		t.Fatal(err)
	}
	waitLive(t, s, 1, "on again", func(st LiveStatus) bool { return st.State == LiveOn })

	// Nearest leads from a removed folder to the folder above.
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(filepath.Join(sub, "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	var inner uint32
	waitLive(t, s, 1, "new folder", func(LiveStatus) bool {
		id, ok := sc.Tree.Lookup(filepath.Join(sub, "inner"))
		inner = id
		return ok
	})
	if err := os.RemoveAll(sub); err != nil {
		t.Fatal(err)
	}
	waitLive(t, s, 1, "removed folder", func(LiveStatus) bool {
		_, ok := sc.Tree.Lookup(sub)
		return !ok
	})
	if got, err := s.Nearest(1, inner); err != nil || got != sc.Tree.Root.ID {
		t.Fatalf("Nearest = %d, %v; want the root", got, err)
	}

	// Stopping it lets go of the folder; a rescan watches again.
	if err := s.StopWatching(1); err != nil {
		t.Fatal(err)
	}
	waitLive(t, s, 1, "stopped", func(st LiveStatus) bool { return st.State == LiveStopped })

	// A rescan replaces it: live refresh of the old one stops.
	sc2, err := scan.Start(root, s.nextGeneration(), s.scanOptions())
	if err != nil {
		t.Fatal(err)
	}
	<-sc2.Idle()
	tab2, err := s.install(sc2, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !tab.closed() || tab.live.live != nil {
		t.Fatal("the replaced scan is still live")
	}
	if st := s.LiveStatus(2); st.Generation != 2 || st.State != LiveNone {
		t.Fatalf("after a new scan: %+v", st)
	}
	s.startLive(tab2)
	waitLive(t, s, 2, "new scan", func(st LiveStatus) bool { return st.State == LiveOn && st.Generation == 2 })
	s.CloseScan(2)
	waitLive(t, s, 2, "closed", func(st LiveStatus) bool { return st.State == LiveNone })
}

func TestLiveSettingOff(t *testing.T) {
	s, _ := testService(t)
	v := s.GetSettings()
	v.Scan.Live = false
	if _, err := s.SetSettings(v); err != nil {
		t.Fatal(err)
	}
	sc, err := scan.Start(realTempDir(t), s.nextGeneration(), s.scanOptions())
	if err != nil {
		t.Fatal(err)
	}
	<-sc.Idle()
	tab, err := s.install(sc, 0)
	if err != nil {
		t.Fatal(err)
	}
	s.startLive(tab)
	if st := s.LiveStatus(1); st.State != LiveOff {
		t.Fatalf("with the setting off: %+v", st)
	}
}

// TestLiveAfterStartScan goes through StartScan: live refresh must start
// after every finished scan, also when Done closes before Idle (the
// listers return after the last folder was added).
func TestLiveAfterStartScan(t *testing.T) {
	s, _ := testService(t)
	root := realTempDir(t)
	for i := range 20 {
		dir := filepath.Join(root, "d"+string(rune('a'+i)))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "f"), make([]byte, 10), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	scan.SetIdleDelay(50 * time.Millisecond)
	t.Cleanup(func() { scan.SetIdleDelay(0) })
	replace := 0
	for range 10 {
		info, err := s.StartScan(root, replace)
		if err != nil {
			t.Fatal(err)
		}
		st := waitLive(t, s, info.Generation, "after StartScan", func(st LiveStatus) bool {
			return st.State == LiveOn || st.State == LiveUnavailable
		})
		if st.State != LiveOn {
			t.Fatalf("live status after the scan: %+v", st)
		}
		replace = info.Generation
	}
	s.CloseScan(replace)
}

// TestLiveSettingRace: settings changed from several calls at once leave
// live refresh as the stored setting says.
func TestLiveSettingRace(t *testing.T) {
	s, _ := testService(t)
	sc, err := scan.Start(realTempDir(t), s.nextGeneration(), s.scanOptions())
	if err != nil {
		t.Fatal(err)
	}
	<-sc.Idle()
	tab, err := s.install(sc, 0)
	if err != nil {
		t.Fatal(err)
	}
	s.startLive(tab)
	waitLive(t, s, 1, "start", func(st LiveStatus) bool { return st.State == LiveOn })
	for round := range 5 {
		var wg sync.WaitGroup
		for i := range 16 {
			wg.Go(func() {
				v := s.GetSettings()
				v.Scan.Live = (i+round)%2 == 0
				if _, err := s.SetSettings(v); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		want := LiveOff
		if s.GetSettings().Scan.Live {
			want = LiveOn
		}
		waitLive(t, s, 1, fmt.Sprintf("round %d", round), func(st LiveStatus) bool { return st.State == want })
	}
	s.CloseScan(1)
}
