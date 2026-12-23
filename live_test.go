package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"diskvis/internal/scan"
)

// waitLive waits until the live status satisfies ok.
func waitLive(t *testing.T, s *DiskService, what string, ok func(LiveStatus) bool) LiveStatus {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		st := s.LiveStatus()
		if ok(st) {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: live status stays %+v", what, st)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestLiveService(t *testing.T) {
	s, _ := testService(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.bin"), make([]byte, 100), 0o644); err != nil {
		t.Fatal(err)
	}
	sc, err := scan.Start(root, 1, s.scanOptions())
	if err != nil {
		t.Fatal(err)
	}
	<-sc.Idle()
	s.mu.Lock()
	s.scan, s.generation = sc, 1
	s.mu.Unlock()
	if st := s.LiveStatus(); st.State != LiveNone || st.Generation != 1 {
		t.Fatalf("before the scan finished: %+v", st)
	}
	s.startLive(sc)
	waitLive(t, s, "start", func(st LiveStatus) bool { return st.State == LiveOn })

	if err := os.WriteFile(filepath.Join(root, "b.bin"), make([]byte, 5000), 0o644); err != nil {
		t.Fatal(err)
	}
	st := waitLive(t, s, "change", func(st LiveStatus) bool { return st.Version > 0 })
	if st.Changed == 0 || sc.Tree.Root.Size() != 5100 {
		t.Fatalf("after a change: %+v, root size %d", st, sc.Tree.Root.Size())
	}

	// Turning the setting off stops it at once; on starts it again.
	v := s.GetSettings()
	v.Scan.Live = false
	if _, err := s.SetSettings(v); err != nil {
		t.Fatal(err)
	}
	waitLive(t, s, "off", func(st LiveStatus) bool { return st.State == LiveOff })
	v.Scan.Live = true
	if _, err := s.SetSettings(v); err != nil {
		t.Fatal(err)
	}
	waitLive(t, s, "on again", func(st LiveStatus) bool { return st.State == LiveOn })

	// Nearest leads from a removed folder to the folder above.
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(filepath.Join(sub, "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	var inner uint32
	waitLive(t, s, "new folder", func(LiveStatus) bool {
		id, ok := sc.Tree.Lookup(filepath.Join(sub, "inner"))
		inner = id
		return ok
	})
	if err := os.RemoveAll(sub); err != nil {
		t.Fatal(err)
	}
	waitLive(t, s, "removed folder", func(LiveStatus) bool {
		_, ok := sc.Tree.Lookup(sub)
		return !ok
	})
	if got, err := s.Nearest(1, inner); err != nil || got != sc.Tree.Root.ID {
		t.Fatalf("Nearest = %d, %v; want the root", got, err)
	}

	// A new scan replaces it: live refresh of the old one stops.
	sc2, err := scan.Start(root, 2, s.scanOptions())
	if err != nil {
		t.Fatal(err)
	}
	<-sc2.Idle()
	s.mu.Lock()
	s.scan, s.generation = sc2, 2
	s.mu.Unlock()
	sc.Cancel()
	if st := s.LiveStatus(); st.Generation != 2 || st.State != LiveNone {
		t.Fatalf("after a new scan: %+v", st)
	}
	s.startLive(sc2)
	waitLive(t, s, "new scan", func(st LiveStatus) bool { return st.State == LiveOn && st.Generation == 2 })
	sc2.Cancel()
}

func TestLiveSettingOff(t *testing.T) {
	s, _ := testService(t)
	v := s.GetSettings()
	v.Scan.Live = false
	if _, err := s.SetSettings(v); err != nil {
		t.Fatal(err)
	}
	sc, err := scan.Start(t.TempDir(), 1, s.scanOptions())
	if err != nil {
		t.Fatal(err)
	}
	<-sc.Idle()
	s.mu.Lock()
	s.scan, s.generation = sc, 1
	s.mu.Unlock()
	s.startLive(sc)
	if st := s.LiveStatus(); st.State != LiveOff {
		t.Fatalf("with the setting off: %+v", st)
	}
}
