//go:build server

package app

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"moraina/internal/configdir"
	"moraina/internal/health"
	"moraina/internal/history"
	"moraina/internal/settings"
	"moraina/internal/snapshot"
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
	} {
		if !errors.Is(err, errServerMode) {
			t.Errorf("%s in a server build: %v, want errServerMode", name, err)
		}
	}
}

// A server build started without $MORAINA_CONFIG_DIR keeps its files in a
// temporary folder of its own, which starts with a copy of the runner's
// settings and is deleted when it quits: nothing is written to the
// runner's config folder (here a sentinel standing in for it).
func TestServerModeConfigFolder(t *testing.T) {
	sentinel := t.TempDir()
	t.Setenv("APPDATA", sentinel)         // Windows
	t.Setenv("XDG_CONFIG_HOME", sentinel) // Linux
	t.Setenv("HOME", sentinel)            // macOS
	t.Setenv(configdir.EnvOverride, "")   // unset: the runner's folder
	userDir, err := configdir.Dir()
	if err != nil || !strings.HasPrefix(userDir, sentinel) {
		t.Fatalf("the user's config folder is %q (%v), not in the sentinel", userDir, err)
	}
	orig := []byte(`{"snapshots":{"autosave":true,"restoreTabs":true}}`)
	if err := os.MkdirAll(userDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userDir, settings.FileName), orig, 0o600); err != nil {
		t.Fatal(err)
	}

	remove := useServerConfig()
	removed := false
	t.Cleanup(func() {
		if !removed {
			remove()
		}
	})
	dir, err := configdir.Dir()
	if err != nil || dir == userDir || strings.HasPrefix(dir, userDir) {
		t.Fatalf("server config folder %q (%v)", dir, err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, settings.FileName)); !bytes.Equal(data, orig) {
		t.Errorf("the settings were not copied: %s", data)
	}

	// What a run writes to the config folder.
	prefs := openSettings()
	if v := prefs.Get(); !v.Snapshots.Autosave || !v.Snapshots.RestoreTabs {
		t.Errorf("the runner's settings were not used: %+v", v.Snapshots)
	}
	disk := &DiskService{prefs: prefs}
	v := prefs.Get()
	v.Display.ShowHidden = !v.Display.ShowHidden
	if _, err := disk.SetSettings(v); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "f.bin"), 100)
	sc := disk.testScan(t, root)
	if _, err := disk.autosave(t.Context(), sc); err != nil { // and its seal key
		t.Fatal(err)
	}
	disk.saveSession()
	addRecent(filepath.Join(t.TempDir(), "saved"+snapshot.Ext))
	integration := newIntegrationService(prefs, launchArgs{active: -1})
	now := time.Now()
	if err := integration.hist.Append(now, []history.Reading{{Path: root, Total: 100, Free: 50}}); err != nil {
		t.Fatal(err)
	}
	healthSvc := newHealthService(prefs, nil)
	temp := 40
	if err := healthSvc.hist.Append(now, map[string]health.Sample{"disk": {Temperature: &temp}}); err != nil {
		t.Fatal(err)
	}
	sweepAutosaveTemps()

	for _, name := range []string{sessionName, autosaveSubdir, history.FileName, health.HistoryFileName} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("not kept in the server's folder: %v", err)
		}
	}
	entries, _ := os.ReadDir(userDir)
	if len(entries) != 1 || entries[0].Name() != settings.FileName {
		t.Errorf("written to the runner's config folder: %v", entries)
	}
	if data, _ := os.ReadFile(filepath.Join(userDir, settings.FileName)); !bytes.Equal(data, orig) {
		t.Errorf("the runner's settings file was written: %s", data)
	}

	remove()
	removed = true
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the server's folder was not deleted: %v", err)
	}
}

// With $MORAINA_CONFIG_DIR set (tools/screenshots), a server build uses
// that folder as it is, and leaves it when it quits.
func TestServerModeConfigOverride(t *testing.T) {
	cfg := t.TempDir()
	t.Setenv(configdir.EnvOverride, cfg)
	useServerConfig()()
	if got := os.Getenv(configdir.EnvOverride); got != cfg {
		t.Errorf("config folder %q, want %q", got, cfg)
	}
	if _, err := os.Stat(cfg); err != nil {
		t.Errorf("the given folder was deleted: %v", err)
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
