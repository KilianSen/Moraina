package main

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"diskvis/internal/drive"
	"diskvis/internal/health"
	"diskvis/internal/settings"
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
