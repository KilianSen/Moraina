package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"diskvis/internal/configdir"
)

// Updates are kept in the user's cache folder (%LOCALAPPDATA% on Windows),
// not in the roaming config folder; a config folder set for a test run
// keeps them too.
func TestUpdatesDir(t *testing.T) {
	cache := t.TempDir()
	switch runtime.GOOS {
	case "windows":
		t.Setenv("LocalAppData", cache)
	case "darwin":
		t.Setenv("HOME", cache)
		cache = filepath.Join(cache, "Library", "Caches")
	default:
		t.Setenv("XDG_CACHE_HOME", cache)
	}
	t.Setenv(configdir.EnvOverride, "")
	got, err := updatesDir()
	if err != nil || got != filepath.Join(cache, "DiskVis", "updates") {
		t.Errorf("updatesDir() = %q, %v; want it in %s", got, err, cache)
	}
	if oldUpdatesDir() == "" {
		t.Error("the old updates folder is not cleaned up")
	}

	cfg := t.TempDir()
	t.Setenv(configdir.EnvOverride, cfg)
	if got, err := updatesDir(); err != nil || got != filepath.Join(cfg, "updates") {
		t.Errorf("with %s set: updatesDir() = %q, %v", configdir.EnvOverride, got, err)
	}
	if old := oldUpdatesDir(); old != "" {
		t.Errorf("with %s set, %s would be removed", configdir.EnvOverride, old)
	}
}

func TestRemoveOldUpdates(t *testing.T) {
	base := t.TempDir()
	old := filepath.Join(base, "updates")
	if err := os.MkdirAll(filepath.Join(old, "2026.12.1"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "2026.12.1", "setup.exe"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	removeOldUpdates(old)
	if _, err := os.Lstat(old); !os.IsNotExist(err) {
		t.Errorf("the old updates folder is still there: %v", err)
	}

	// A link is not followed: what it points at stays.
	target := filepath.Join(base, "target")
	keep := filepath.Join(target, "keep")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keep, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, old); err != nil {
		t.Skipf("cannot make a symbolic link here: %v", err)
	}
	removeOldUpdates(old)
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("a file behind the link was removed: %v", err)
	}
}
