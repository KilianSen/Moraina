//go:build server

package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"moraina/internal/settings"
)

// TestServerModeOff checks that a server build updates nothing, takes no
// single instance lock and changes no system integration: each is refused
// before it does anything (go test -tags server).
func TestServerModeOff(t *testing.T) {
	cfgDir := t.TempDir()
	t.Setenv("MORAINA_CONFIG_DIR", cfgDir)
	prefs, _ := settings.Open("")
	s := newIntegrationService(prefs, launchArgs{active: -1})
	if updatesDisabled("o/r", "2026.11.0", nil) == "" {
		t.Error("a server build looks for updates")
	}
	if s.singleInstance() != nil {
		t.Error("a server build takes the single instance lock")
	}
	disk := &DiskService{prefs: prefs}
	_, exportErr := disk.ExportReport(1, 0, ExportOptions{Format: FormatText})
	_, saveErr := disk.SaveScan(1)
	var trashErr error
	if r := disk.Trash(1, []uint32{1}); len(r) != 1 || r[0].Error != errServerMode.Error() {
		trashErr = fmt.Errorf("Trash: %+v", r)
	} else {
		trashErr = errServerMode
	}
	_, selfTestErr := (&HealthService{}).StartSelfTest(`\\.\PhysicalDrive0`, "short", false)
	before := s.Status()
	st, autostartErr := s.SetAutostart(true)
	if st.Autostart.Installed != before.Autostart.Installed {
		t.Error("SetAutostart changed the autostart status in a server build")
	}
	st, menuErr := s.SetContextMenu(true)
	if st.ContextMenu.Installed != before.ContextMenu.Installed {
		t.Error("SetContextMenu changed the context menu status in a server build")
	}
	for name, err := range map[string]error{
		"SetAutostart":       autostartErr,
		"SetContextMenu":     menuErr,
		"relaunchElevated":   (&DiskService{prefs: prefs}).relaunchElevated(nil),
		"notify":             (&notifier{}).send("id", "title", "body", ""),
		"Open":               disk.Open(1, 0),
		"Reveal":             disk.Reveal(1, 0),
		"OpenRulesFile":      disk.OpenRulesFile(),
		"OpenFullDiskAccess": disk.OpenFullDiskAccess(),
		"ExportReport":       exportErr,
		"SaveScan":           saveErr,
		"Trash":              trashErr,
		"OpenReleasePage":    (&UpdateService{}).OpenReleasePage(),
		"RestartToUpdate":    (&UpdateService{}).RestartToUpdate(0),
		"StartSelfTest":      selfTestErr,
		"autosave":           autosaveErr(disk),
	} {
		if !errors.Is(err, errServerMode) {
			t.Errorf("%s in a server build: %v, want errServerMode", name, err)
		}
	}
}

func autosaveErr(disk *DiskService) error {
	_, err := disk.autosave(context.Background(), nil)
	return err
}

// A server build reads the settings file but writes nothing to the config
// folder: not the settings, the session nor autosaves, and it deletes no
// leftover temporary file there.
func TestServerModeConfigReadOnly(t *testing.T) {
	cfgDir := t.TempDir()
	t.Setenv("MORAINA_CONFIG_DIR", cfgDir)
	file := filepath.Join(cfgDir, settings.FileName)
	orig := []byte(`{"snapshots":{"autosave":false,"restoreTabs":true}}`)
	if err := os.WriteFile(file, orig, 0o600); err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(cfgDir, autosaveSubdir, ".moraina-1.tmp")
	if err := os.MkdirAll(filepath.Dir(tmp), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmp, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * staleTempAge)
	_ = os.Chtimes(tmp, old, old)

	prefs := openSettings()
	if prefs.Path() != "" {
		t.Errorf("settings kept in %q", prefs.Path())
	}
	if v := prefs.Get(); v.Snapshots.Autosave || !v.Snapshots.RestoreTabs {
		t.Errorf("the settings file was not read: %+v", v.Snapshots)
	}
	disk := &DiskService{prefs: prefs}
	v := prefs.Get()
	v.Display.ShowHidden = !v.Display.ShowHidden
	if _, err := disk.SetSettings(v); err != nil {
		t.Fatal(err)
	}
	if got := disk.GetSettings(); got.Display.ShowHidden != v.Display.ShowHidden {
		t.Error("the change was not kept in memory")
	}
	if _, err := disk.ResetSettings(); err != nil {
		t.Fatal(err)
	}
	_, _ = prefs.Update(func(v *settings.Settings) { v.Snapshots.RestoreTabs = true })
	disk.saveSession()
	sweepAutosaveTemps()

	if data, _ := os.ReadFile(file); !bytes.Equal(data, orig) {
		t.Errorf("the settings file was written: %s", data)
	}
	if _, err := os.Stat(filepath.Join(cfgDir, sessionName)); err == nil {
		t.Error("the session file was written")
	}
	if _, err := os.Stat(tmp); err != nil {
		t.Errorf("a temporary file in the autosave folder was deleted: %v", err)
	}
}

// MORAINA_FAKE_NOW stops the clock at its time; a bad value is refused.
func TestStoppedClock(t *testing.T) {
	clock, err := stoppedClock("2026-06-15T12:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	if got := clock(); !got.Equal(want) {
		t.Errorf("clock() = %v, want %v", got, want)
	}
	time.Sleep(10 * time.Millisecond)
	if got := clock(); !got.Equal(want) {
		t.Errorf("the clock moved: %v", got)
	}
	if _, err := stoppedClock("15 June"); err == nil {
		t.Error("a bad time was accepted")
	}
}

// A server build listens on this computer only.
func TestLoopbackHost(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost": true, "LOCALHOST": true, "127.0.0.1": true, "127.0.0.2": true,
		"::1": true, "[::1]": true,
		"0.0.0.0": false, "::": false, "192.168.1.10": false, "example.com": false,
		"localhost.": false, "": false,
	} {
		if got := loopbackHost(host); got != want {
			t.Errorf("loopbackHost(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestListenLocally(t *testing.T) {
	for v, want := range map[string]string{
		"0.0.0.0": "localhost", "192.168.1.10": "localhost",
		"127.0.0.1": "127.0.0.1", "localhost": "localhost", "": "",
	} {
		t.Setenv(serverHostEnv, v)
		listenLocally()
		if got := os.Getenv(serverHostEnv); got != want {
			t.Errorf("%s=%q: listens on %q, want %q", serverHostEnv, v, got, want)
		}
	}
}
