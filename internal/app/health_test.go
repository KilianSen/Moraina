package app

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"moraina/internal/diskmap"
	"moraina/internal/drive"
	"moraina/internal/health"
	"moraina/internal/settings"
)

func testHealthService(t *testing.T, in settings.Integration) (*HealthService, *atomic.Int32) {
	t.Helper()
	prefs, _ := settings.Open("")
	if _, err := prefs.Update(func(s *settings.Settings) { s.Integration = in }); err != nil {
		t.Fatal(err)
	}
	s := newHealthService(prefs, nil)
	s.hist, _ = health.OpenHistory("")
	s.alerts = health.OpenAlerts("")
	var reads atomic.Int32
	s.read = func(context.Context) []HealthReport {
		reads.Add(1)
		time.Sleep(20 * time.Millisecond)
		h := health.Health{
			ID: "dTEST", Model: "Test SSD", Protocol: health.ProtocolNVMe,
			PercentUsed: new(12), DataWritten: new(int64(5e12)), SmartPassed: new(true),
			Attributes: []health.Attribute{}, Notes: []string{}, Methods: []string{},
		}
		return []HealthReport{{ID: h.ID, Device: "/dev/nvme0n1", Volumes: []string{"/"}, Drive: drive.Info{Kind: drive.KindSSD}, Health: h}}
	}
	return s, &reads
}

func TestHealthCacheAndSingleRead(t *testing.T) {
	s, reads := testHealthService(t, settings.Integration{})
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if r := s.DrivesHealth(); len(r) != 1 || r[0].ID != "dTEST" {
				t.Errorf("reports %+v", r)
			}
		})
	}
	wg.Wait()
	if n := reads.Load(); n != 1 {
		t.Errorf("%d reads for concurrent callers, want 1", n)
	}
	r := s.DrivesHealth()
	if reads.Load() != 1 {
		t.Error("the cache was not used")
	}
	if len(r[0].Advice) == 0 || r[0].Recent == nil {
		t.Errorf("no advice or samples: %+v", r[0])
	}
	s.RefreshHealth()
	if reads.Load() != 2 {
		t.Error("refresh used the cache")
	}
	// History is off: nothing recorded.
	if got := s.HealthHistory("dTEST", 0, 0); len(got) != 0 {
		t.Errorf("recorded with history off: %+v", got)
	}
}

func TestHealthHistoryRecorded(t *testing.T) {
	s, _ := testHealthService(t, settings.Integration{HistoryMinutes: 15})
	r := s.RefreshHealth()
	s.RefreshHealth() // too soon for a second sample
	got := s.HealthHistory("dTEST", 0, 0)
	if len(got) != 1 || *got[0].PercentUsed != 12 || *got[0].Written != 5e12 {
		t.Fatalf("history %+v", got)
	}
	if !r[0].HistoryOn || r[0].Summary.Samples != 1 || len(r[0].Recent) != 1 {
		t.Errorf("report: %+v", r[0])
	}
	s.record(time.Now().Add(healthSampleEvery), r)
	if got := s.HealthHistory("dTEST", 0, 0); len(got) != 2 {
		t.Errorf("no sample after %v: %d", healthSampleEvery, len(got))
	}
}

func TestHealthSampleOn(t *testing.T) {
	if sampleOn(settings.Integration{}) || !sampleOn(settings.Integration{HealthAlerts: true}) || !sampleOn(settings.Integration{HistoryMinutes: 60}) {
		t.Error("sampleOn")
	}
}

// The disk map's badge reads only the drive of its volume, not all of
// them, and reuses that reading for a minute.
func TestDriveHealthReadsOnlyItsDrive(t *testing.T) {
	s, reads := testHealthService(t, settings.Integration{})
	var disk atomic.Int32
	s.discover = func(paths []string) []health.Disk {
		if len(paths) != 1 {
			t.Errorf("discover %v", paths)
		}
		d := health.Disk{Volumes: paths}
		d.Path, d.Info = `\\.\PhysicalDrive7`, drive.Info{Model: "One"}
		return []health.Disk{d}
	}
	s.readDisk = func(_ context.Context, dev health.Device, _ string) health.Health {
		disk.Add(1)
		return health.Health{Device: dev.Path, ID: "dONE", Model: "One", Serial: "SER1", HasSerial: true, Temperature: new(30)}
	}
	path := t.TempDir()
	r, err := s.DriveHealth(path)
	if err != nil || r.Health.Model != "One" {
		t.Fatalf("DriveHealth: %+v %v", r, err)
	}
	if _, err := s.DriveHealth(path); err != nil {
		t.Fatal(err)
	}
	if reads.Load() != 0 || disk.Load() != 1 {
		t.Errorf("all-drive reads %d, single-drive reads %d; want 0 and 1", reads.Load(), disk.Load())
	}
	// The serial number is not in the report sent to the frontend, only
	// given when asked for.
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), "SER1") || !strings.Contains(string(b), `"hasSerial":true`) {
		t.Errorf("report JSON: %s", b)
	}
	if got, err := s.DriveSerial(r.ID); err != nil || got != "SER1" {
		t.Errorf("DriveSerial = %q, %v", got, err)
	}
	if _, err := s.DriveSerial("dNOPE"); err == nil {
		t.Error("serial of an unknown drive")
	}
}

// A drive found asleep keeps its last figures, marked as stale, and they
// are neither recorded nor alerted about again.
func TestHealthAsleepKeepsLastFigures(t *testing.T) {
	s, _ := testHealthService(t, settings.Integration{HistoryMinutes: 15})
	asleep := false
	s.read = func(context.Context) []HealthReport {
		h := health.Health{ID: "dHDD", Model: "Disk", Protocol: health.ProtocolATA, Temperature: new(33), PowerOnHours: new(int64(9000))}
		if asleep {
			h = health.Health{ID: "dHDD", Model: "Disk", Protocol: health.ProtocolATA, Asleep: true, Notes: []string{health.ErrAsleep.Error()}}
		}
		return []HealthReport{{ID: h.ID, Device: `\\.\PhysicalDrive1`, Volumes: []string{`D:\`}, Health: h, ReadAt: time.Now().Unix()}}
	}
	first := s.RefreshHealth()
	asleep = true
	got := s.RefreshHealth()[0]
	if !got.Health.Asleep || got.Health.StaleAt != first[0].ReadAt || got.Health.Temperature == nil || *got.Health.Temperature != 33 {
		t.Fatalf("asleep: %+v", got.Health)
	}
	s.record(time.Now().Add(healthSampleEvery), []HealthReport{got})
	if n := len(s.HealthHistory("dHDD", 0, 0)); n != 1 {
		t.Errorf("stale figures recorded: %d samples", n)
	}
}

// Only changes to what the sampler depends on restart its first-look
// timer, not the theme or any other setting.
func TestHealthSamplingChanged(t *testing.T) {
	s, _ := testHealthService(t, settings.Integration{})
	s.sampling = samplingOf(s.prefs.Get().Integration)
	if _, err := s.prefs.Update(func(st *settings.Settings) { st.Integration.AlertPercent++ }); err != nil {
		t.Fatal(err)
	}
	if s.samplingChanged() {
		t.Error("an unrelated setting woke the sampler")
	}
	if _, err := s.prefs.Update(func(st *settings.Settings) { st.Integration.HealthAlerts = true }); err != nil {
		t.Fatal(err)
	}
	if !s.samplingChanged() || s.samplingChanged() {
		t.Error("turning health alerts on: not seen once")
	}
	if _, err := s.prefs.Update(func(st *settings.Settings) { st.Integration.HistoryMinutes = 30 }); err != nil {
		t.Fatal(err)
	}
	if !s.samplingChanged() {
		t.Error("the history interval change not seen")
	}
}

// Concurrent recordings sample a drive once.
func TestHealthRecordOnce(t *testing.T) {
	s, _ := testHealthService(t, settings.Integration{HistoryMinutes: 15})
	h := health.Health{ID: "dR", Model: "R", PercentUsed: new(5), Attributes: []health.Attribute{}}
	rs := []HealthReport{{ID: "dR", Health: h}}
	now := time.Now()
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 50 {
		wg.Go(func() { <-start; s.record(now, slices.Clone(rs)) })
	}
	close(start)
	wg.Wait()
	if n := len(s.HealthHistory("dR", 0, 0)); n != 1 {
		t.Errorf("%d samples, want 1", n)
	}
}

// A reading of all drives that does not end (finding the drives blocks)
// is given up on: the last reports stand, marked as stale.
func TestHealthReadDeadline(t *testing.T) {
	s, _ := testHealthService(t, settings.Integration{})
	s.RefreshHealth()
	block := make(chan struct{})
	defer close(block)
	s.read = func(context.Context) []HealthReport { <-block; return nil }
	s.deadline = 50 * time.Millisecond
	start := time.Now()
	r := s.RefreshHealth()
	if time.Since(start) > 5*time.Second || len(r) != 1 || r[0].Health.StaleAt == 0 {
		t.Errorf("after %v: %+v", time.Since(start), r)
	}
}

// Timed-out readings in a row mark the last reports once, not once each.
func TestHealthReadDeadlineNoteOnce(t *testing.T) {
	s, _ := testHealthService(t, settings.Integration{})
	s.RefreshHealth()
	block := make(chan struct{})
	defer close(block)
	s.read = func(context.Context) []HealthReport { <-block; return nil }
	s.deadline = 20 * time.Millisecond
	s.RefreshHealth()
	r := s.RefreshHealth()
	n := 0
	for _, note := range r[0].Health.Notes {
		if note == notAnsweredNote {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d notes that the drives did not answer, want 1: %q", n, r[0].Health.Notes)
	}
}

// A first reading that times out with nothing to show is not cached as
// fresh: the next call reads again.
func TestHealthReadDeadlineEmptyNotCached(t *testing.T) {
	s, reads := testHealthService(t, settings.Integration{})
	block := make(chan struct{})
	defer close(block)
	good := s.read
	var slow atomic.Bool
	slow.Store(true)
	s.read = func(ctx context.Context) []HealthReport {
		if slow.Load() {
			<-block
			return nil
		}
		return good(ctx)
	}
	s.deadline = 20 * time.Millisecond
	if r := s.DrivesHealth(); len(r) != 0 {
		t.Fatalf("timed out: %+v", r)
	}
	slow.Store(false)
	s.deadline = 10 * time.Second
	if r := s.DrivesHealth(); len(r) != 1 || reads.Load() != 1 {
		t.Errorf("after an empty timed-out reading: %+v, %d reads", r, reads.Load())
	}
}

func TestHealthVerdictFollowsLimits(t *testing.T) {
	s, _ := testHealthService(t, settings.Integration{})
	r := s.DrivesHealth()
	if r[0].Verdict.Level != health.VerdictGood {
		t.Fatalf("verdict %+v", r[0].Verdict)
	}
	// A lower wear limit shows at once, without reading the drives again.
	if _, err := s.prefs.Update(func(p *settings.Settings) { p.Integration.Health.WearPercent = 10 }); err != nil {
		t.Fatal(err)
	}
	r = s.DrivesHealth()
	if r[0].Verdict.Level != health.VerdictWatch {
		t.Errorf("verdict with a wear limit of 10%%: %+v", r[0].Verdict)
	}
	if !slices.ContainsFunc(r[0].Advice, func(a diskmap.Advice) bool { return a.Level == health.LevelWarn }) {
		t.Errorf("advice does not warn: %+v", r[0].Advice)
	}
}

func TestHealthTrendsUseUserTempLimit(t *testing.T) {
	s, _ := testHealthService(t, settings.Integration{})
	s.DrivesHealth()
	if got := s.HealthTrends("dTEST", 0, 0).TempLimit; got != 60 {
		t.Errorf("default SSD limit %d, want 60", got)
	}
	if _, err := s.prefs.Update(func(p *settings.Settings) { p.Integration.Health.TempSSD = 52 }); err != nil {
		t.Fatal(err)
	}
	if got := s.HealthTrends("dTEST", 0, 0).TempLimit; got != 52 {
		t.Errorf("user SSD limit %d, want 52", got)
	}
}

// KnownHealth reports the verdicts of the drives read so far without ever
// reading a drive: empty before the first reading, then the latest reading
// of each drive, of any age, judged with the limits now set.
func TestKnownHealthNeverReads(t *testing.T) {
	s, reads := testHealthService(t, settings.Integration{})
	if got := s.KnownHealth(); len(got) != 0 || reads.Load() != 0 {
		t.Fatalf("before any reading: %+v, %d reads", got, reads.Load())
	}
	s.RefreshHealth()
	// An old reading is still known, and asking does not read again.
	s.mu.Lock()
	s.cachedAt = s.cachedAt.Add(-24 * time.Hour)
	s.mu.Unlock()
	got := s.KnownHealth()
	if reads.Load() != 1 {
		t.Errorf("%d reads, want 1", reads.Load())
	}
	if len(got) != 1 || got[0].ID != "dTEST" || got[0].Name != "Test SSD" || !slices.Equal(got[0].Volumes, []string{"/"}) {
		t.Fatalf("known: %+v", got)
	}
	if got[0].Verdict.Level != health.VerdictGood {
		t.Errorf("verdict %q, want good", got[0].Verdict.Level)
	}
	// A lower wear limit shows at once, without a reading.
	if _, err := s.prefs.Update(func(st *settings.Settings) { st.Integration.Health.WearPercent = 10 }); err != nil {
		t.Fatal(err)
	}
	if got := s.KnownHealth(); got[0].Verdict.Level != health.VerdictWatch || reads.Load() != 1 {
		t.Errorf("after the limit changed: %q, %d reads", got[0].Verdict.Level, reads.Load())
	}
	// A newer single-drive reading of the same device wins.
	s.mu.Lock()
	r := s.cache[0]
	r.ReadAt += 60
	r.Health.Asleep = true
	s.one[deviceKey(r.Device)] = r
	s.mu.Unlock()
	if got := s.KnownHealth(); len(got) != 1 || !got[0].Asleep {
		t.Errorf("single-drive reading not preferred: %+v", got)
	}
}
