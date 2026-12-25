package main

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"moraina/internal/configdir"
	"moraina/internal/elevate"
	"moraina/internal/settings"
	"moraina/internal/volumes"

	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestSecondLaunch(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		args []string
		want []LaunchRequest
		show bool
	}{
		{[]string{"moraina"}, nil, true},
		{[]string{"moraina", "--tray"}, nil, false},
		{[]string{"moraina", "--scan", "sub"}, []LaunchRequest{{ScanPath: filepath.Join(dir, "sub")}}, true},
		{[]string{"moraina", "--tray", "--scan", dir}, []LaunchRequest{{ScanPath: dir}}, true},
		{[]string{"moraina", "old.moraina"}, []LaunchRequest{{OpenPath: filepath.Join(dir, "old.moraina")}}, true},
		// A file manager opening two saved scans with Moraina (%F).
		{
			[]string{"moraina", "a.moraina", "b.MORAINA"},
			[]LaunchRequest{{OpenPath: filepath.Join(dir, "a.moraina")}, {OpenPath: filepath.Join(dir, "b.MORAINA")}},
			true,
		},
	}
	for _, c := range cases {
		got, show := secondLaunch(application.SecondInstanceData{Args: c.args, WorkingDir: dir})
		if !slices.Equal(got, c.want) || show != c.show {
			t.Errorf("%q: %+v show=%v, want %+v show=%v", c.args, got, show, c.want, c.show)
		}
	}
}

func TestSingleInstanceIDFollowsConfigDir(t *testing.T) {
	t.Setenv(configdir.EnvOverride, "")
	plain := singleInstanceID()
	if !strings.HasPrefix(plain, appID) {
		t.Fatalf("id %q", plain)
	}
	t.Setenv(configdir.EnvOverride, t.TempDir())
	test := singleInstanceID()
	if test == plain {
		t.Fatal("a test run shares the user's single-instance lock")
	}
	if singleInstanceID() != test {
		t.Fatal("not stable")
	}
}

func TestPeriod(t *testing.T) {
	cases := []struct {
		in            settings.Integration
		every, record time.Duration
	}{
		{settings.Integration{}, 0, 0},
		{settings.Integration{HistoryMinutes: 60}, time.Hour, time.Hour},
		{settings.Integration{HistoryMinutes: 60, Alerts: true}, 15 * time.Minute, time.Hour},
		{settings.Integration{Alerts: true}, 15 * time.Minute, 0},
		{settings.Integration{Tray: true, HistoryMinutes: 15}, 5 * time.Minute, 15 * time.Minute},
	}
	for _, c := range cases {
		if every, record := period(c.in); every != c.every || record != c.record {
			t.Errorf("%+v: %v %v, want %v %v", c.in, every, record, c.every, c.record)
		}
	}
}

func TestThresholdFor(t *testing.T) {
	in := settings.Integration{AlertPercent: 10, AlertGB: 10, Drives: []settings.DriveAlert{{Path: "/data", Percent: 5, Off: true}}}
	if th := thresholdFor(in, "/data"); !th.Off || th.Percent != 5 {
		t.Errorf("override: %+v", th)
	}
	if th := thresholdFor(in, "/"); th.Off || th.Percent != 10 || th.GB != 10 {
		t.Errorf("default: %+v", th)
	}
}

func TestTrayLabels(t *testing.T) {
	const gb = 1_000_000_000
	v := volumes.Volume{Path: "/data", Label: "Data", Total: 1000 * gb, Free: 5 * gb, Available: true}
	in := settings.Integration{Alerts: true, AlertPercent: 10, AlertGB: 10}
	if got, want := trayItemLabel(v, settings.UnitsDecimal, in), "Scan Data (/data) — 5.0 GB free of 1.0 TB (low)"; got != want {
		t.Errorf("label %q, want %q", got, want)
	}
	in.Alerts = false
	if got := trayItemLabel(v, settings.UnitsDecimal, in); strings.Contains(got, "low") {
		t.Errorf("low without alerts: %q", got)
	}
	dead := volumes.Volume{Path: "/net", Reason: "not responding"}
	if got := trayItemLabel(dead, settings.UnitsBinary, in); got != "/net — not responding" {
		t.Errorf("unavailable: %q", got)
	}
	if got := formatSize(1536, settings.UnitsBinary); got != "1.5 KiB" {
		t.Errorf("formatSize: %q", got)
	}
	if got := trayTooltip([]volumes.Volume{v}, settings.UnitsDecimal); got != "Moraina\n/data 5.0 GB free" {
		t.Errorf("tooltip %q", got)
	}
}

func TestAppleScriptString(t *testing.T) {
	if got := appleScriptString(`a "b" \c`); got != `"a \"b\" \\c"` {
		t.Errorf("got %s", got)
	}
}

// As administrator (or root) the entries would be made for the wrong
// account: refused on every OS. Runs where the tests run elevated (CI's
// Windows runners); elsewhere it would change the real entries.
func TestIntegrationRefusedElevated(t *testing.T) {
	if !elevate.IsElevated() {
		t.Skip("needs an elevated test run")
	}
	s := &IntegrationService{}
	if _, err := s.SetAutostart(true); !errors.Is(err, errElevatedIntegration) {
		t.Errorf("SetAutostart: %v", err)
	}
	if _, err := s.SetContextMenu(true); !errors.Is(err, errElevatedIntegration) {
		t.Errorf("SetContextMenu: %v", err)
	}
}
